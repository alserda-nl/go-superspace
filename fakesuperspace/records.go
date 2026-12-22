package fakesuperspace

import (
	"encoding/json"
	"net/http"
	"slices"
	"time"
)

func (s *Server) newRoutes() *http.ServeMux {
	routes := http.NewServeMux()
	routes.HandleFunc("/", unknownPath)
	routes.HandleFunc("GET /api/dns_zones", s.listZones)
	routes.HandleFunc("GET /api/dns_zones/{zone}", s.readZone)
	routes.HandleFunc("POST /api/dns_zones/{zone}/records", s.createRecord)
	routes.HandleFunc("GET /api/dns_zones/{zone}/records/{record}", s.readRecord)
	routes.HandleFunc("PATCH /api/dns_zones/{zone}/records/{record}", s.changeRecord)
	routes.HandleFunc("DELETE /api/dns_zones/{zone}/records/{record}", s.deleteRecord)

	return routes
}

func (s *Server) createRecord(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	owner := s.zone(r.PathValue("zone"))
	if owner == nil {
		unknownID(w)
		return
	}

	fields, ok := dnsRecord(r)
	if !ok {
		badRequest(w)
		return
	}

	added, problems, code := newRecord(owner, fields)
	if len(problems) > 0 {
		refuse(w, code, problems...)
		return
	}

	now := time.Now().UTC()
	added.ID, added.CreatedAt, added.UpdatedAt = s.newID("0c000000"), now, now
	owner.Records = append(owner.Records, added)

	writeJSON(w, http.StatusOK, map[string]any{"dns_record": added})
}

func (s *Server) readRecord(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, found := s.record(r.PathValue("zone"), r.PathValue("record"))
	if found == nil {
		unknownID(w)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"dns_record": found})
}

func (s *Server) changeRecord(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, found := s.record(r.PathValue("zone"), r.PathValue("record"))
	if found == nil {
		unknownID(w)
		return
	}

	if found.locked {
		refuseLocked(w)
		return
	}

	fields, ok := dnsRecord(r)
	if !ok {
		badRequest(w)
		return
	}

	if problems := found.change(fields); len(problems) > 0 {
		refuse(w, "", problems...)
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) deleteRecord(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	owner, found := s.record(r.PathValue("zone"), r.PathValue("record"))
	if found == nil {
		unknownID(w)
		return
	}

	if found.locked {
		refuseLocked(w)
		return
	}

	owner.Records = slices.DeleteFunc(owner.Records, func(other *storedRecord) bool {
		return other == found
	})

	w.WriteHeader(http.StatusAccepted)
}

// dnsRecord returns the fields inside the dns_record wrapper of the body.
func dnsRecord(r *http.Request) (map[string]any, bool) {
	var body struct {
		Record map[string]any `json:"dns_record"`
	}
	err := json.NewDecoder(r.Body).Decode(&body)

	return body.Record, err == nil && body.Record != nil
}

// refuseLocked uses the code as Superspace's API documentation describes it; the text is the fake's own.
func refuseLocked(w http.ResponseWriter) {
	refuse(w, "record_managed_by_redirect", "This record is managed by a domain redirect.")
}

func refuse(w http.ResponseWriter, code string, problems ...string) {
	body := map[string]any{"errors": problems}
	if code != "" {
		body["code"] = code
	}

	writeJSON(w, http.StatusUnprocessableEntity, body)
}

func unknownPath(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusNotFound, map[string]any{"status": http.StatusNotFound, "error": "Not Found"})
}

func unknownID(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusNotFound)
}

func badRequest(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"status": http.StatusBadRequest, "error": "Bad Request"})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
