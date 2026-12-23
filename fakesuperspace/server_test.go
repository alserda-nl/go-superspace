package fakesuperspace_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// recorder stands in for the test a fake reports to: it keeps what the fake logs and fails with,
// and runs the fake's cleanup when asked, so a test can look at both.
type recorder struct {
	testing.TB

	mu       sync.Mutex
	logged   []string
	failed   []string
	cleanups []func()
	// ended is how the test the recorder stands in for ended: "", "failed" or "skipped".
	ended string
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()

	r := &recorder{TB: t}
	t.Cleanup(r.stop)

	return r
}

func (r *recorder) Log(args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.logged = append(r.logged, fmt.Sprint(args...))
}

func (r *recorder) Errorf(format string, args ...any) {
	r.failed = append(r.failed, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.failed = append(r.failed, fmt.Sprintf(format, args...))
}

func (r *recorder) Failed() bool {
	return r.ended == "failed"
}

func (r *recorder) Skipped() bool {
	return r.ended == "skipped"
}

func (r *recorder) Cleanup(cleanup func()) {
	r.cleanups = append(r.cleanups, cleanup)
}

// stop runs the fake's cleanup, after which the fake has logged every request.
func (r *recorder) stop() {
	for _, cleanup := range r.cleanups {
		cleanup()
	}
	r.cleanups = nil
}

func TestFake_TakesQueuedFailuresInTheirOrder(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	record := map[string]any{"name": "www", "value": "192.0.2.1"}
	fake.FailNext(http.StatusInternalServerError, 1)
	fake.FailNext(http.StatusBadGateway, 1)
	fake.FailNextAfterWrite(http.StatusServiceUnavailable, 1)
	fake.FailNextAfterWrite(http.StatusGatewayTimeout, 2)

	first, _ := call(t, fake, http.MethodGet, "/api/dns_zones", fakesuperspace.APIKey, "")
	second, _ := call(t, fake, http.MethodGet, "/api/dns_zones", "", "")
	withoutKey, _ := call(t, fake, http.MethodPost, recordsPath(zone.ID), "", "")
	aRead, _ := call(t, fake, http.MethodGet, zonePath(zone.ID), fakesuperspace.APIKey, "")
	aHead, _ := call(t, fake, http.MethodHead, zonePath(zone.ID), fakesuperspace.APIKey, "")
	aPut, _ := call(t, fake, http.MethodPut, zonePath(zone.ID), fakesuperspace.APIKey, "")
	created, _ := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)
	path := recordPath(zone.ID, idOf(t, readZoneRecords(t, fake, zone.ID)[0]))
	changed, _ := send(t, fake, http.MethodPatch, path, map[string]any{"ttl": 600})
	deleted, _ := call(t, fake, http.MethodDelete, path, fakesuperspace.APIKey, "")
	again, _ := send(t, fake, http.MethodPost, recordsPath(zone.ID), record)

	actual := []int{
		first.StatusCode, second.StatusCode, withoutKey.StatusCode, aRead.StatusCode, aHead.StatusCode, aPut.StatusCode,
		created, changed, deleted.StatusCode, again,
	}
	assert.Equal(t, []int{500, 502, 401, 200, 200, 404, 503, 504, 504, 200}, actual)
	assert.Len(t, readZoneRecords(t, fake, zone.ID), 1)
}

func TestFake_FailsTheTestForAFailureNoRequestTook(t *testing.T) {
	tests := []struct {
		name     string
		queue    func(fake *fakesuperspace.Server)
		expected string
	}{
		{
			name: "one of two before the key check",
			queue: func(fake *fakesuperspace.Server) {
				fake.FailNext(http.StatusServiceUnavailable, 2)
			},
			expected: "queued failures that no request took: FailNext [503], FailNextAfterWrite []",
		},
		{
			name: "one after a write",
			queue: func(fake *fakesuperspace.Server) {
				fake.FailNextAfterWrite(http.StatusBadGateway, 1)
			},
			expected: "queued failures that no request took: FailNext [], FailNextAfterWrite [502]",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reported := newRecorder(t)
			fake := fakesuperspace.New(reported)
			test.queue(fake)

			call(t, fake, http.MethodGet, "/api/dns_zones", fakesuperspace.APIKey, "")
			reported.stop()

			require.Len(t, reported.failed, 1)
			assert.Contains(t, reported.failed[0], test.expected)
			_, err := net.Dial("tcp", fake.Listener.Addr().String())
			assert.Error(t, err)
		})
	}
}

func TestFake_ReportsNoQueuedFailureForATestThatDidNotRunThrough(t *testing.T) {
	for _, ended := range []string{"failed", "skipped"} {
		t.Run(ended, func(t *testing.T) {
			reported := newRecorder(t)
			fake := fakesuperspace.New(reported)
			fake.FailNext(http.StatusServiceUnavailable, 1)
			reported.ended = ended

			reported.stop()

			assert.Empty(t, reported.failed)
		})
	}
}

func TestFake_TakesAnyErrorStatusAsAFailure(t *testing.T) {
	fake := fakesuperspace.New(t)
	fake.FailNext(http.StatusBadRequest, 1)
	fake.FailNext(599, 1)

	first, _ := call(t, fake, http.MethodGet, "/api/dns_zones", fakesuperspace.APIKey, "")
	second, _ := call(t, fake, http.MethodGet, "/api/dns_zones", fakesuperspace.APIKey, "")

	assert.Equal(t, http.StatusBadRequest, first.StatusCode)
	assert.Equal(t, 599, second.StatusCode)
}

func TestFake_ChecksTheKeyAndAFailureBeforeThePath(t *testing.T) {
	fake := fakesuperspace.New(t)

	withoutKey, _ := call(t, fake, http.MethodGet, "/api//dns_zones", "", "")
	fake.FailNext(http.StatusServiceUnavailable, 1)
	failed, _ := call(t, fake, http.MethodGet, "/api//dns_zones", fakesuperspace.APIKey, "")

	assert.Equal(t, http.StatusUnauthorized, withoutKey.StatusCode)
	assert.Equal(t, http.StatusServiceUnavailable, failed.StatusCode)
}

func TestFake_KeepsARequestWhoseBodyBreaksOff(t *testing.T) {
	fake := fakesuperspace.New(t)
	connection, err := net.Dial("tcp", fake.Listener.Addr().String())
	require.NoError(t, err)
	defer func() { assert.NoError(t, connection.Close()) }()

	_, err = io.WriteString(connection, "POST /api/dns_zones HTTP/1.1\r\nHost: fake\r\nContent-Length: 10\r\n\r\nabc")
	require.NoError(t, err)
	sender, ok := connection.(*net.TCPConn)
	require.True(t, ok)
	require.NoError(t, sender.CloseWrite())
	answer, err := io.ReadAll(connection)

	require.NoError(t, err)
	assert.Contains(t, string(answer), "400 Bad Request")
	assert.Len(t, fake.Requests(), 1)
}

func TestFake_FailsTheTestForAMisuse(t *testing.T) {
	tests := []struct {
		name     string
		misuse   func(fake *fakesuperspace.Server, zone models.Zone)
		expected string
	}{
		{
			name: "a record seeded in an unknown zone",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.SeedRecord("nowhere", models.Record{Name: "www"})
			},
			expected: `fakesuperspace: no zone with ID "nowhere"; pass the ID that SeedZone returned`,
		},
		{
			name: "a lock in an unknown zone",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.LockForRedirect("nowhere", "none")
			},
			expected: `fakesuperspace: no zone with ID "nowhere"; pass the ID that SeedZone returned`,
		},
		{
			name: "a lock on an unknown record",
			misuse: func(fake *fakesuperspace.Server, zone models.Zone) {
				fake.LockForRedirect(zone.ID, "none")
			},
			expected: `fakesuperspace: no record with ID "none" in zone`,
		},
		{
			name: "a record whose site is no JSON",
			misuse: func(fake *fakesuperspace.Server, zone models.Zone) {
				fake.SeedRecord(zone.ID, models.Record{
					Name: "www",
					Site: []byte("no JSON"),
				})
			},
			expected: `fakesuperspace: record "www": `,
		},
		{
			name: "a failure with a status that is no error",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.FailNext(http.StatusOK, 1)
			},
			expected: "fakesuperspace: FailNext(200, 1): want a status from 400 to 599 and a count of 1 or more",
		},
		{
			name: "a failure with the last status below an error",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.FailNext(399, 1)
			},
			expected: "fakesuperspace: FailNext(399, 1): ",
		},
		{
			name: "a failure with the first status above an error",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.FailNext(600, 1)
			},
			expected: "fakesuperspace: FailNext(600, 1): ",
		},
		{
			name: "a failure for no request",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.FailNext(http.StatusServiceUnavailable, 0)
			},
			expected: "fakesuperspace: FailNext(503, 0): ",
		},
		{
			name: "a failure after a write with the count and the status swapped",
			misuse: func(fake *fakesuperspace.Server, _ models.Zone) {
				fake.FailNextAfterWrite(1, http.StatusServiceUnavailable)
			},
			expected: "fakesuperspace: FailNextAfterWrite(1, 503): ",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			reported := newRecorder(t)
			fake := fakesuperspace.New(reported)
			zone := fake.SeedZone("example.com")

			test.misuse(fake, zone)
			reported.stop()

			require.Len(t, reported.failed, 1)
			assert.Contains(t, reported.failed[0], test.expected)
		})
	}
}

func TestFake_LogsEveryRequestWithoutItsKey(t *testing.T) {
	test := newRecorder(t)
	fake := fakesuperspace.New(test)
	zone := fake.SeedZone("example.com")
	fake.FailNextAfterWrite(http.StatusServiceUnavailable, 1)
	fake.FailNext(http.StatusTooManyRequests, 1)

	call(t, fake, http.MethodGet, "/api/dns_zones", fakesuperspace.APIKey, "")
	send(t, fake, http.MethodPost, recordsPath(zone.ID), map[string]any{"name": "www", "value": "192.0.2.1", "ttl": 1})
	call(t, fake, http.MethodGet, "/api/dns_zones?page=2", "", "")
	callAs(t, fake, http.MethodGet, "/api/nope", fakesuperspace.APIKey, "")
	call(t, fake, http.MethodGet, "/api/nope", fakesuperspace.APIKey, "")
	call(t, fake, http.MethodGet, "/api//dns_zones", fakesuperspace.APIKey, "")
	test.stop()

	assert.ElementsMatch(t, []string{
		"fakesuperspace: GET /api/dns_zones -> 429 (FailNext)",
		"fakesuperspace: POST " + recordsPath(zone.ID) + ` {"dns_record":{"name":"www","ttl":1,"value":"192.0.2.1"}} -> 503` +
			` (FailNextAfterWrite, carried out with 422 {"errors":["Ttl must be greater than 29"]})`,
		"fakesuperspace: GET /api/dns_zones?page=2 -> 401 HTTP Token: Access denied. (no key)",
		"fakesuperspace: GET /api/nope -> 401 HTTP Token: Access denied. (not the fake's key, or not sent as Bearer)",
		`fakesuperspace: GET /api/nope -> 404 {"error":"Not Found","status":404}`,
		`fakesuperspace: GET /api//dns_zones -> 404 {"error":"Not Found","status":404} (a path with "//", "." or "..", or with a slash at the end, has no route)`,
	}, test.logged)
	assert.NotContains(t, strings.Join(test.logged, "\n"), fakesuperspace.APIKey)
}

func TestFake_GivesOutCopiesOfTheRequestsItGot(t *testing.T) {
	fake := fakesuperspace.New(t)
	call(t, fake, http.MethodPost, "/api/dns_zones?page=2", fakesuperspace.APIKey, `{}`)
	first := fake.Requests()

	first[0].Body[0] = 'x'
	first[0].Query["page"][0] = "3"

	actual := fake.Requests()
	assert.Equal(t, []byte(`{}`), actual[0].Body)
	assert.Equal(t, "2", actual[0].Query.Get("page"))
}

func TestFake_AnswersRequestsSentAtTheSameTime(t *testing.T) {
	fake := fakesuperspace.New(t)
	zone := fake.SeedZone("example.com")
	statuses := make(chan int, 40)
	status := func(method, path, body string) int {
		request, err := http.NewRequestWithContext(t.Context(), method, fake.URL+path, strings.NewReader(body))
		if err != nil {
			return 0
		}
		request.Header.Set("Authorization", "Bearer "+fakesuperspace.APIKey)

		response, err := fake.Client().Do(request)
		if err != nil {
			return 0
		}
		defer func() { _ = response.Body.Close() }()

		return response.StatusCode
	}

	var senders sync.WaitGroup
	for range 20 {
		senders.Go(func() {
			statuses <- status(http.MethodPost, recordsPath(zone.ID), `{"dns_record": {"name": "www", "value": "192.0.2.1"}}`)
			statuses <- status(http.MethodGet, zonePath(zone.ID), "")
		})
	}
	for range 200 {
		fake.SeedZone("example.org")
		fake.Requests()
	}
	senders.Wait()
	close(statuses)

	for actual := range statuses {
		assert.Equal(t, http.StatusOK, actual)
	}
	assert.Len(t, readZoneRecords(t, fake, zone.ID), 20)
	assert.Len(t, fake.Requests(), 41)
}
