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
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

// testZone holds the ID of the zone the scenarios write records in at the real API, from the moment
// that zone was read and its marker checked.
var testZone atomic.Pointer[string] //nolint:gochecknoglobals // read by the guard for every request

func TestMain(m *testing.M) {
	if usesRealAPI() {
		fmt.Printf("target: the real API, in the zone %q\n", os.Getenv("SUPERSPACE_TEST_ZONE"))
	} else {
		fmt.Println("target: the fake")
	}

	// A sender without a transport of its own sends through Go's default one: the clients, and raw.
	http.DefaultTransport = guard{
		next: pingingTransport(),
		zoneID: func() string {
			if id := testZone.Load(); id != nil {
				return *id
			}

			return ""
		},
	}

	m.Run()
}

// pingingTransport returns a copy of Go's default transport that checks a silent HTTP/2 connection. The
// client gives its own copy that check, and takes a transport it is handed as it is.
func pingingTransport() http.RoundTripper {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}

	transport = transport.Clone()
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second}

	return transport
}

// refusedByTheGuard is in the error of every request the guard does not send.
const refusedByTheGuard = "outside this machine the tests only read the real API, and write records of its test zone"

// guard keeps the scenarios from changing anything outside this machine but the records of the test
// zone, and from sending the key anywhere but to the real API: that key reaches every zone of its
// account. A transport of one's own goes round it.
type guard struct {
	next http.RoundTripper
	// zoneID returns the ID of the test zone at the real API, and "" while there is none.
	zoneID func() string
}

func (g guard) RoundTrip(request *http.Request) (*http.Response, error) {
	if allowed(request, g.zoneID()) {
		return g.next.RoundTrip(request)
	}

	if request.Body != nil {
		_ = request.Body.Close()
	}

	// A dial error is how the client knows a request that never left.
	return nil, &net.OpError{Op: "dial", Err: errors.New(refusedByTheGuard)}
}

// allowed reports whether the scenarios may send request: any to an address of this machine, where the
// fake listens, and to the real API a read, or a write of the records of the zone with zoneID or of
// one of them. A name such as localhost is no address: it can point anywhere.
func allowed(request *http.Request, zoneID string) bool {
	address := request.URL
	if ip := net.ParseIP(address.Hostname()); ip != nil && ip.IsLoopback() {
		return true
	}

	// The path is taken as the server reads it, so an escaped slash counts as a slash. Go sends an
	// Opaque in the place of the path, so an address with one does not say what is asked.
	path, real := strings.CutPrefix(fmt.Sprintf("%s://%s%s", address.Scheme, address.Host, address.Path), realEndpoint+"/")
	if !real || address.Opaque != "" {
		return false
	}
	if slices.Contains([]string{"", http.MethodGet, http.MethodHead}, request.Method) {
		return true
	}

	// A record's ID is letters, digits and hyphens, so no dot, slash or backslash leads out of the records.
	records := fmt.Sprintf(`^dns_zones/%s/records(/[0-9A-Za-z-]+)?$`, regexp.QuoteMeta(zoneID))
	written, _ := regexp.MatchString(records, path)

	return zoneID != "" && written
}

// rawClient is the HTTP client of raw. It follows no redirect, and it has no transport of its own, so
// its requests pass the guard.
func rawClient() *http.Client {
	return &http.Client{
		Timeout: time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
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

	apiClient, err := client.New(os.Getenv("SUPERSPACE_API_KEY"))
	if err != nil {
		return target{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), zoneTimeout)
	defer cancel()
	zone, err := openTarget(ctx, apiClient, name)
	if err != nil {
		return target{}, err
	}
	testZone.Store(&zone.ID)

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
	apiClient, err := client.New(key, append([]client.Option{client.WithEndpoint(s.target.endpoint)}, opts...)...)
	s.require.NoError(err)

	return apiClient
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
	request, err := http.NewRequestWithContext(s.t.Context(), method, s.target.endpoint+path, strings.NewReader(body))
	s.require.NoError(err)
	request.Header.Set("Authorization", fmt.Sprintf("Bearer %s", s.target.key()))
	request.Header.Set("Content-Type", "application/json")
	// Without it the API's 404 for an unknown path carries no JSON.
	request.Header.Set("Accept", "application/json")

	response, err := rawClient().Do(request)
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
