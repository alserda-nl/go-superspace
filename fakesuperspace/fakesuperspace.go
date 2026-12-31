// Package fakesuperspace is an in-memory Superspace DNS API for tests.
// It serves the calls that package client makes; every other path or method gets the answer of an unknown path.
// It answers /api/dns_zones, /api/dns_zones/{zone} and the records under it. Where the API's answer
// is not known the fake follows a rule of its own, marked as such in the code.
package fakesuperspace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alserda-nl/go-superspace/models"
)

// APIKey is the only key the fake accepts, sent as "Authorization: Bearer <key>".
const APIKey = "fake-api-key" //nolint:gosec // the fake's own key, not a secret

// AccountID is the ID of the fake's one account: every zone is in it, and a create takes no other.
const AccountID = "0a000000-0000-4000-8000-000000000001"

// Request is a request the fake received.
type Request struct {
	Method string
	Path   string // as sent, so it starts with /api; without the query
	Query  url.Values
	Body   []byte // nil for none
}

// Server is a running fake of the API.
type Server struct {
	*httptest.Server

	t      testing.TB
	routes *http.ServeMux

	mu    sync.Mutex
	zones []*zone
	ids   int
	// keys counts the keys given out, so that each differs from the one before.
	keys               int
	requests           []Request
	failures           []int
	failuresAfterWrite []int
}

// New starts a fake that logs every request to t and stops when the test ends.
// It fails t for a queued failure that no request took. A subtest that seeds, locks or queues
// needs a fake of its own, since a misuse stops the test that called New.
func New(t testing.TB) *Server {
	t.Helper()

	s := &Server{t: t}
	s.routes = s.newRoutes()
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.stop)

	return s
}

// Endpoint returns the address of the fake's API, to give to client.WithEndpoint.
func (s *Server) Endpoint() string {
	s.t.Helper()

	endpoint, err := url.JoinPath(s.URL, "api")
	if err != nil {
		s.t.Fatalf("fakesuperspace: %v", err)
	}

	return endpoint
}

func (s *Server) stop() {
	s.Close()

	s.mu.Lock()
	defer s.mu.Unlock()

	// A test that failed or was skipped may not have sent every request, so what is left says nothing.
	if len(s.failures)+len(s.failuresAfterWrite) > 0 && !s.t.Failed() && !s.t.Skipped() {
		s.t.Errorf("fakesuperspace: queued failures that no request took: FailNext %v, FailNextAfterWrite %v; queue fewer, or send the requests they are for",
			s.failures, s.failuresAfterWrite)
	}
}

// SeedZone adds a new, empty zone without checking its name, so it takes a name that a create refuses,
// such as one of three labels. A name seeded twice gives two zones with that name.
func (s *Server) SeedZone(name string) models.Zone {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()

	added := s.addZone(name)

	var seeded models.Zone
	s.copyAs(fmt.Sprintf("zone %q", name), added, &seeded)

	return seeded
}

// SeedRecord stores record as given, filling only an empty ID and zero times: write names and values
// as the API returns them. Its name, value and type are not checked, so it also takes what no client can
// create: a record with a site or a models.TypePullZone, as Superspace's API documentation describes them.
func (s *Server) SeedRecord(zoneID string, record models.Record) models.Record {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()

	owner := s.zone(zoneID)
	if owner == nil {
		s.t.Fatalf("fakesuperspace: no zone with ID %q; pass the ID that SeedZone returned or a create answered", zoneID)
		return models.Record{}
	}

	now := time.Now().UTC()
	if record.ID == "" {
		record.ID = s.newID("0c000000")
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = now
	}
	if record.UpdatedAt.IsZero() {
		record.UpdatedAt = now
	}
	what := fmt.Sprintf("record %q", record.Name)
	added := &storedRecord{}
	s.copyAs(what, record, added)
	// The API answers null for a record without a comment.
	if record.Comment == "" {
		added.Comment = nil
	}
	owner.Records = append(owner.Records, added)

	var seeded models.Record
	s.copyAs(what, added, &seeded)

	return seeded
}

// LockForRedirect makes the record refuse a change and a delete, and its zone a delete, as
// Superspace's API documentation says of a domain redirect's record.
func (s *Server) LockForRedirect(zoneID, recordID string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.zone(zoneID) == nil {
		s.t.Fatalf("fakesuperspace: no zone with ID %q; pass the ID that SeedZone returned or a create answered", zoneID)
		return
	}

	_, found := s.record(zoneID, recordID)
	if found == nil {
		s.t.Fatalf("fakesuperspace: no record with ID %q in zone %q; pass the ID that SeedRecord returned or a create answered", recordID, zoneID)
		return
	}

	found.locked = true
}

// FailNext answers the next times requests with status and no body, before the key is checked and
// before anything is done. A second call adds to the first.
func (s *Server) FailNext(status, times int) {
	s.t.Helper()
	s.queue(&s.failures, "FailNext", status, times)
}

// FailNextAfterWrite lets the next times POST, PATCH and DELETE requests that have the key go through
// as usual, stored or refused, then answers each with status and no body. A second call adds to the
// first. A request whose path the fake has no route for because of a "//", "." or ".." takes none.
func (s *Server) FailNextAfterWrite(status, times int) {
	s.t.Helper()
	s.queue(&s.failuresAfterWrite, "FailNextAfterWrite", status, times)
}

// queue adds status to failures, times times; a status that is no error or a count below 1 fails the test.
func (s *Server) queue(failures *[]int, method string, status, times int) {
	s.t.Helper()

	if status < 400 || status > 599 || times < 1 {
		s.t.Fatalf("fakesuperspace: %s(%d, %d): want a status from 400 to 599 and a count of 1 or more", method, status, times)
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	*failures = append(*failures, slices.Repeat([]int{status}, times)...)
}

// Requests returns a copy of every request received, the failed and refused ones too, in the
// order the fake answered them.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	copied := make([]Request, 0, len(s.requests))
	for _, request := range s.requests {
		query := make(url.Values, len(request.Query))
		for name, values := range request.Query {
			query[name] = slices.Clone(values)
		}
		request.Query, request.Body = query, bytes.Clone(request.Body)
		copied = append(copied, request)
	}

	return copied
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, readErr := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))

	// The answer is made under the lock and written after it, so a slow reader does not hold up the fake.
	answer := httptest.NewRecorder()
	note := s.answer(answer, r, body, readErr)

	maps.Copy(w.Header(), answer.Header())
	w.WriteHeader(answer.Code)
	_, _ = w.Write(answer.Body.Bytes())

	line := []string{"fakesuperspace:", r.Method, r.URL.RequestURI(), string(body), "->", strconv.Itoa(answer.Code), strings.TrimSpace(answer.Body.String()), note}
	s.t.Log(strings.Join(slices.DeleteFunc(line, func(part string) bool {
		return part == ""
	}), " "))
}

// answer makes the answer to one request, and returns a note for the log when the routes did not make it.
func (s *Server) answer(w http.ResponseWriter, r *http.Request, body []byte, readErr error) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.keep(r, body)

	sent := r.URL.EscapedPath()

	switch {
	case readErr != nil:
		badRequest(w)
		return fmt.Sprintf("(the body could not be read: %v)", readErr)
	case take(&s.failures, w):
		return "(FailNext)"
	case r.Header.Get("Authorization") == "":
		refuseKey(w)
		return "(no key)"
	case r.Header.Get("Authorization") != "Bearer "+APIKey:
		refuseKey(w)
		return "(not the fake's key, or not sent as Bearer)"
	// The fake has no route for a path with "//", "." or "..", or with a slash at the end; that is its own rule.
	case path.Clean(sent) != sent:
		unknownPath(w, r)
		return `(a path with "//", "." or "..", or with a slash at the end, has no route)`
	}

	writes := slices.Contains([]string{http.MethodPost, http.MethodPatch, http.MethodDelete}, r.Method)
	if writes && len(s.failuresAfterWrite) > 0 {
		carried := httptest.NewRecorder()
		s.routes.ServeHTTP(carried, r)
		take(&s.failuresAfterWrite, w)

		return strings.TrimSpace(fmt.Sprintf("(FailNextAfterWrite, carried out with %d %s", carried.Code, strings.TrimSpace(carried.Body.String()))) + ")"
	}

	s.routes.ServeHTTP(w, r)

	return ""
}

// keep adds the request to what Requests returns; the caller holds the lock.
func (s *Server) keep(r *http.Request, body []byte) {
	if len(body) == 0 {
		body = nil
	}
	s.requests = append(s.requests, Request{
		Method: r.Method,
		Path:   r.URL.EscapedPath(),
		Query:  r.URL.Query(),
		Body:   body,
	})
}

// take answers with the first status of queue and removes it, or reports false for an empty queue.
func take(queue *[]int, w http.ResponseWriter) bool {
	if len(*queue) == 0 {
		return false
	}

	w.WriteHeader((*queue)[0])
	*queue = (*queue)[1:]

	return true
}

// copyAs fills to with the JSON of from, so the two share no memory; what names it in a failure.
func (s *Server) copyAs(what string, from, to any) {
	s.t.Helper()

	encoded, err := json.Marshal(from)
	if err == nil {
		err = json.Unmarshal(encoded, to)
	}
	if err != nil {
		s.t.Fatalf("fakesuperspace: %s: %v", what, err)
	}
}

func refuseKey(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("WWW-Authenticate", `Token realm="Application"`)
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, "HTTP Token: Access denied.")
}
