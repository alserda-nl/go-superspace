package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/client"
	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// The real API.
const (
	realEndpoint = "https://control.superspace.nl/api"
	// zoneTimeout bounds looking up the test zone and tidying it, and outlasts the client's wait after a 429.
	zoneTimeout = 15 * time.Minute
)

// The test zone.
const (
	// markerName is the name of the TXT record whose value is the name of a zone the tests may write in.
	markerName = "_superspace-test-zone"
	fakeZone   = "example.com"
)

// leftover matches the label of a run of these tests, where it is not part of a longer word.
var leftover = regexp.MustCompile(`(?i)(^|[^a-z0-9])t-[0-9a-f]{6}([^0-9a-f]|$)`)

// runLabel is in the name or the value of every record a run makes.
var runLabel = sync.OnceValue(func() string { //nolint:gochecknoglobals // one label per run
	random := make([]byte, 3)
	_, _ = rand.Read(random)

	return fmt.Sprintf("t-%x", random)
})

// realTarget looks the test zone up once for the whole run.
var realTarget = sync.OnceValues(openRealTarget) //nolint:gochecknoglobals // shared by every scenario

func TestMain(m *testing.M) {
	if usesRealAPI() {
		fmt.Printf("target: the real API, in the zone %q\n", os.Getenv("SUPERSPACE_TEST_ZONE"))
	} else {
		fmt.Println("target: the fake")
	}

	m.Run()
}

func usesRealAPI() bool {
	return os.Getenv("SUPERSPACE_REAL_API") == "1"
}

func skipUnlessFake(t *testing.T) {
	t.Helper()

	if usesRealAPI() {
		t.Skip("needs the fake")
	}
}

// target is the API the scenarios run against: the fake, or the real API in the zone
// SUPERSPACE_TEST_ZONE names when SUPERSPACE_REAL_API is 1.
type target struct {
	endpoint string
	zone     models.Zone            // the zone as it was read first, with its records
	label    string                 // "t-" and six hex digits, new for every run of the tests
	fake     *fakesuperspace.Server // nil against the real API
}

// key returns the API key, which no struct holds.
func (g target) key() string {
	if g.fake != nil {
		return fakesuperspace.APIKey
	}

	return os.Getenv("SUPERSPACE_API_KEY")
}

// labelled reports whether the name or the value holds the run's label.
func (g target) labelled(name, value string) bool {
	return strings.Contains(strings.ToLower(name), g.label) || strings.Contains(strings.ToLower(value), g.label)
}

// writable refuses a record that was in the zone as first read.
func (g target) writable(recordID string) error {
	if slices.ContainsFunc(g.zone.Records, func(record models.Record) bool { return record.ID == recordID }) {
		return fmt.Errorf("the record %s was in the zone before the tests", recordID)
	}

	return nil
}

// checkTestZone refuses a zone that is not marked as a test zone, and one an earlier run left records in.
func checkTestZone(zone models.Zone, name string) error {
	if name == "" || zone.Name != name {
		return fmt.Errorf("the zone read is %q, not %q", zone.Name, name)
	}

	marked := false
	for _, record := range zone.Records {
		if leftover.MatchString(record.Name) || leftover.MatchString(record.Value) {
			return fmt.Errorf("the zone holds the record %s (%q), left by an earlier run", record.ID, record.Name)
		}
		marked = marked || (record.Type == models.TypeTXT && record.Name == markerName && record.Value == name)
	}
	if !marked {
		return fmt.Errorf("the zone %q has no TXT record %s with its name as the value", name, markerName)
	}

	return nil
}

// openTarget reads the zone called name and checks that the scenarios may write in it.
func openTarget(ctx context.Context, apiClient *client.Client, name string) (models.Zone, error) {
	entry, err := apiClient.Zones.ByName(ctx, name)
	if err != nil {
		return models.Zone{}, err
	}

	zone, err := apiClient.Zones.Get(ctx, entry.ID)
	if err != nil {
		return models.Zone{}, err
	}

	if err := checkTestZone(*zone, name); err != nil {
		return models.Zone{}, err
	}

	return *zone, nil
}

// openRealTarget looks the test zone up and checks it.
func openRealTarget() (target, error) {
	name := os.Getenv("SUPERSPACE_TEST_ZONE")
	if os.Getenv("SUPERSPACE_API_KEY") == "" || name == "" {
		return target{}, errors.New("the real API needs SUPERSPACE_API_KEY and SUPERSPACE_TEST_ZONE")
	}

	apiClient, err := client.New(os.Getenv("SUPERSPACE_API_KEY"), withoutZoneWrites())
	if err != nil {
		return target{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), zoneTimeout)
	defer cancel()
	zone, err := openTarget(ctx, apiClient, name)
	if err != nil {
		return target{}, err
	}

	return target{
		endpoint: realEndpoint,
		zone:     zone,
		label:    runLabel(),
	}, nil
}

// seedMarked seeds a zone with its marker in the fake.
func seedMarked(fake *fakesuperspace.Server, name string) models.Zone {
	zone := fake.SeedZone(name)
	fake.SeedRecord(zone.ID, models.Record{
		Type:  models.TypeTXT,
		Name:  markerName,
		Value: name,
		TTL:   300,
	})

	return zone
}

// stage is what every stage shares. A stage embeds it, and its steps return their own stage, so a
// scenario chains them with and().
type stage struct {
	t       *testing.T
	assert  *assert.Assertions
	require *require.Assertions

	target target
	client *client.Client
	// log holds the lines the client's logger wrote.
	log bytes.Buffer
	// mark is how many requests the fake got before the scenario's own steps.
	mark int
	// err is the error of the last WHEN step.
	err error
	// limited says the API answered one of the raw requests with 429.
	limited bool
	// keepsZone says the scenario locked a record of its fake, which then cannot be cleaned up.
	keepsZone bool

	mu sync.Mutex
	// made holds the IDs of the records the scenario made.
	made []string
}

// newStage opens the target and, when the scenario ends, removes what it made there.
func newStage(t *testing.T) *stage {
	t.Helper()

	s := &stage{
		t:       t,
		assert:  assert.New(t),
		require: require.New(t),
	}
	logger := slog.New(slog.NewTextHandler(&s.log, &slog.HandlerOptions{Level: slog.LevelDebug}))

	if usesRealAPI() {
		opened, err := realTarget()
		s.require.NoError(err)
		s.target = opened
		s.client = s.newClient(s.target.key(), client.WithLogger(logger))
	} else {
		fake := fakesuperspace.New(t)
		seedMarked(fake, fakeZone)
		s.target = target{
			endpoint: fake.Endpoint(),
			label:    runLabel(),
			fake:     fake,
		}
		s.client = s.newClient(s.target.key(), client.WithLogger(logger))

		zone, err := openTarget(t.Context(), s.client, fakeZone)
		s.require.NoError(err)
		s.target.zone = zone
		s.mark = len(fake.Requests())
	}

	t.Cleanup(s.tidy)

	return s
}

func (s *stage) newClient(key string, opts ...client.Option) *client.Client {
	options := append([]client.Option{client.WithEndpoint(s.target.endpoint)}, opts...)
	// Last, so that no option of a scenario takes its place.
	if s.target.fake == nil {
		options = append(options, withoutZoneWrites())
	}

	apiClient, err := client.New(key, options...)
	s.require.NoError(err)

	return apiClient
}

// writesZone reports whether a request makes, changes or deletes a zone: anything but a read of the
// zones or of one zone. A request for the records of a zone is none of these.
func writesZone(method, path string) bool {
	path, _, _ = strings.Cut(path, "?")
	segments := strings.Split(strings.Trim(path, "/"), "/")
	// The zones are one segment from "dns_zones" on, one zone is two, and its records are more.
	at := slices.Index(segments, "dns_zones")
	reads := method == http.MethodGet || method == http.MethodHead

	return at >= 0 && len(segments)-at <= 2 && !reads
}

// noZoneWrites refuses a request that would make, change or delete a zone. Every client of the
// scenarios sends through it at the real API, whose key reaches every zone of its account.
type noZoneWrites struct {
	next http.RoundTripper
}

func (n noZoneWrites) RoundTrip(request *http.Request) (*http.Response, error) {
	if writesZone(request.Method, request.URL.Path) {
		return nil, fmt.Errorf("%s %s would change a zone at the real API, where the scenarios only read zones", request.Method, request.URL.Path)
	}

	return n.next.RoundTrip(request)
}

// withoutZoneWrites makes a client send through noZoneWrites.
func withoutZoneWrites() client.Option {
	return client.WithHTTPClient(&http.Client{Transport: noZoneWrites{next: http.DefaultTransport}})
}

// name returns a name in the zone that holds the run's label.
func (s *stage) name(prefix string) string {
	return fmt.Sprintf("%s.%s", prefix, s.target.label)
}

func (s *stage) track(recordID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.made = append(s.made, recordID)
}

// create adds a record that holds the run's label.
func (s *stage) create(ctx context.Context, record models.RecordCreate) (*models.Record, error) {
	if !s.target.labelled(record.Name, record.Value) {
		return nil, fmt.Errorf("the record %q lacks the run's label", record.Name)
	}

	created, err := s.client.Records.Create(ctx, s.target.zone.ID, record)
	if err == nil {
		s.track(created.ID)
	}

	return created, err
}

// change changes a record the tests may write.
func (s *stage) change(ctx context.Context, recordID string, update models.RecordUpdate) error {
	if err := s.target.writable(recordID); err != nil {
		return err
	}

	return s.client.Records.Update(ctx, s.target.zone.ID, recordID, update)
}

// delete removes a record the tests may write.
func (s *stage) delete(ctx context.Context, recordID string) error {
	if err := s.target.writable(recordID); err != nil {
		return err
	}

	return s.client.Records.Delete(ctx, s.target.zone.ID, recordID)
}

func (s *stage) readZone(ctx context.Context) models.Zone {
	zone, err := s.client.Zones.Get(ctx, s.target.zone.ID)
	s.require.NoError(err)

	return *zone
}

// ownRecords returns the records of the zone that the scenario made or that hold the run's label.
func (s *stage) ownRecords(ctx context.Context) []models.Record {
	zone := s.readZone(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.DeleteFunc(zone.Records, func(record models.Record) bool {
		return !slices.Contains(s.made, record.ID) && !s.target.labelled(record.Name, record.Value)
	})
}

// tidy deletes what the scenario made and checks that the zone holds what it held before.
func (s *stage) tidy() {
	if s.keepsZone {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), zoneTimeout)
	defer cancel()

	for _, record := range s.ownRecords(ctx) {
		s.assert.NoError(s.delete(ctx, record.ID), "cleaning up %q", record.Name)
	}

	s.assert.ElementsMatch(s.target.zone.Records, s.readZone(ctx).Records, "the zone after the scenario")
}

// raw sends body as it is, with the key, to a path under the endpoint. It ends the test on a 429.
func (s *stage) raw(method, path, body string) (int, map[string]any) {
	s.require.False(s.target.fake == nil && writesZone(method, path), "%s %s would change a zone at the real API", method, path)

	request, err := http.NewRequestWithContext(s.t.Context(), method, s.target.endpoint+path, strings.NewReader(body))
	s.require.NoError(err)
	request.Header.Set("Authorization", fmt.Sprintf("Bearer %s", s.target.key()))
	request.Header.Set("Content-Type", "application/json")
	// Without it the API's 404 for an unknown path carries no JSON.
	request.Header.Set("Accept", "application/json")

	sender := &http.Client{
		Timeout: time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := sender.Do(request)
	s.require.NoError(err)
	defer func() { s.assert.NoError(response.Body.Close()) }()

	content, err := io.ReadAll(response.Body)
	s.require.NoError(err)
	s.limited = response.StatusCode == http.StatusTooManyRequests
	s.require.False(s.limited, "the API answered 429: the run stops here, start it again later")

	var answered map[string]any
	// An answer without JSON leaves the map nil.
	_ = json.Unmarshal(content, &answered)

	return response.StatusCode, answered
}

// sent returns the requests with method that the fake got from the scenario's steps.
func (s *stage) sent(method string) []fakesuperspace.Request {
	return slices.DeleteFunc(s.target.fake.Requests()[s.mark:], func(request fakesuperspace.Request) bool {
		return request.Method != method
	})
}

func (s *stage) nothingWasWritten() {
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		s.assert.Empty(s.sent(method), "the %s requests", method)
	}
}

// checkRefusal checks that the last step's error is the API's refusal with status.
func (s *stage) checkRefusal(status int) *client.APIError {
	var apiErr *client.APIError
	s.require.ErrorAs(s.err, &apiErr)
	s.assert.Equal(status, apiErr.StatusCode)

	return apiErr
}
