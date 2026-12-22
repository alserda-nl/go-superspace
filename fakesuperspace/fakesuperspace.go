// Package fakesuperspace is an in-memory Superspace DNS API for tests.
package fakesuperspace

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/alserda-nl/go-superspace/models"
)

// APIKey is the only key the fake accepts.
const APIKey = "fake-api-key" //nolint:gosec // the fake's own key, not a secret

// Request is a request the fake received.
type Request struct {
	Method string
	Path   string // as sent, so it starts with /api; without the query
	Query  url.Values
	Body   []byte // nil for none
}

// Server is a running fake; its URL followed by /api is the API's address.
type Server struct {
	*httptest.Server

	t      testing.TB
	routes *http.ServeMux

	mu                 sync.Mutex
	zones              []*zone
	ids                int
	requests           []Request
	failures           []int
	failuresAfterWrite []int
}

// New starts a fake that stops when the test ends.
func New(t testing.TB) *Server {
	t.Helper()

	s := &Server{t: t}
	s.routes = s.newRoutes()
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)

	return s
}

// SeedZone adds a new, empty zone.
func (s *Server) SeedZone(name string) models.Zone {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	added := &zone{
		ID:          s.newID("0b000000"),
		Name:        name,
		Nameservers: []string{"ns1.example.net", "ns2.example.net"},
		Account: models.Account{
			ID:   "0a000000-0000-4000-8000-000000000001",
			Name: "Example",
		},
		Records:   []*storedRecord{},
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.zones = append(s.zones, added)

	var seeded models.Zone
	s.copyAs(added, &seeded)

	return seeded
}

// SeedRecord stores record as given, without a check, filling an empty ID and zero times.
func (s *Server) SeedRecord(zoneID string, record models.Record) models.Record {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()

	owner := s.zone(zoneID)
	if owner == nil {
		s.t.Fatalf("fakesuperspace: no zone %q", zoneID)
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
	added := &storedRecord{}
	s.copyAs(record, added)
	owner.Records = append(owner.Records, added)

	var seeded models.Record
	s.copyAs(added, &seeded)

	return seeded
}

// LockForRedirect makes the record refuse a change and a delete, as a domain redirect's record does.
func (s *Server) LockForRedirect(zoneID, recordID string) {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()

	_, found := s.record(zoneID, recordID)
	if found == nil {
		s.t.Fatalf("fakesuperspace: no record %q in zone %q", recordID, zoneID)
		return
	}

	found.locked = true
}

// FailNext answers the next requests with status, before the key is checked and before anything is done.
func (s *Server) FailNext(status, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.failures = append(s.failures, slices.Repeat([]int{status}, times)...)
}

// FailNextAfterWrite carries out the next requests that have the key, then answers them with status.
func (s *Server) FailNextAfterWrite(status, times int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.failuresAfterWrite = append(s.failuresAfterWrite, slices.Repeat([]int{status}, times)...)
}

// Requests returns every request received, the failed and refused ones too.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return slices.Clone(s.requests)
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		badRequest(w)
		return
	}

	r.Body = io.NopCloser(bytes.NewReader(body))
	s.keep(r, body)

	if status := s.nextFailure(&s.failures); status != 0 {
		w.WriteHeader(status)
		return
	}

	if r.Header.Get("Authorization") != "Bearer "+APIKey {
		refuseKey(w)
		return
	}

	if status := s.nextFailure(&s.failuresAfterWrite); status != 0 {
		s.routes.ServeHTTP(httptest.NewRecorder(), r)
		w.WriteHeader(status)

		return
	}

	s.routes.ServeHTTP(w, r)
}

func (s *Server) keep(r *http.Request, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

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

// nextFailure takes the first status off queue, or returns 0 when it is empty.
func (s *Server) nextFailure(queue *[]int) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(*queue) == 0 {
		return 0
	}

	status := (*queue)[0]
	*queue = (*queue)[1:]

	return status
}

// copyAs fills to with the JSON of from, so the two share no memory.
func (s *Server) copyAs(from, to any) {
	s.t.Helper()

	encoded, err := json.Marshal(from)
	if err == nil {
		err = json.Unmarshal(encoded, to)
	}
	if err != nil {
		s.t.Fatalf("fakesuperspace: %v", err)
	}
}

func refuseKey(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("WWW-Authenticate", `Token realm="Application"`)
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, "HTTP Token: Access denied.")
}
