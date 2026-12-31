package fakesuperspace

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"
)

// newRoutes returns the routes; answer holds the lock while one of them runs.
func (s *Server) newRoutes() *http.ServeMux {
	routes := http.NewServeMux()
	routes.HandleFunc("/", unknownPath)
	routes.HandleFunc("GET /api/dns_zones", s.listZones)
	routes.HandleFunc("POST /api/dns_zones", s.createZone)
	routes.HandleFunc("GET /api/dns_zones/{zone}", s.readZone)
	routes.HandleFunc("PATCH /api/dns_zones/{zone}", s.changeZone)
	routes.HandleFunc("DELETE /api/dns_zones/{zone}", s.deleteZone)
	routes.HandleFunc("POST /api/dns_zones/{zone}/records", s.createRecord)
	routes.HandleFunc("GET /api/dns_zones/{zone}/records/{record}", s.readRecord)
	routes.HandleFunc("PATCH /api/dns_zones/{zone}/records/{record}", s.changeRecord)
	routes.HandleFunc("DELETE /api/dns_zones/{zone}/records/{record}", s.deleteRecord)

	return routes
}

func (s *Server) createRecord(w http.ResponseWriter, r *http.Request) {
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
	_, found := s.record(r.PathValue("zone"), r.PathValue("record"))
	if found == nil {
		unknownID(w)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"dns_record": found})
}

func (s *Server) changeRecord(w http.ResponseWriter, r *http.Request) {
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
	if !ok || len(fields) == 0 {
		badRequest(w)
		return
	}

	if problems := found.change(fields); len(problems) > 0 {
		refuse(w, "", problems...)
		return
	}

	accepted(w)
}

func (s *Server) deleteRecord(w http.ResponseWriter, r *http.Request) {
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

	accepted(w)
}

// accepted answers a change or a delete as the API does, with an empty body that it calls JSON.
func accepted(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
}

// dnsRecord returns the fields inside the wrapper of the body, a JSON object under "dns_record".
func dnsRecord(r *http.Request) (map[string]any, bool) {
	fields, ok := jsonObject(r)["dns_record"].(map[string]any)

	return fields, ok
}

// jsonObject returns the body as a JSON object, and nil when it is none.
func jsonObject(r *http.Request) map[string]any {
	var body map[string]any

	sent, err := io.ReadAll(r.Body)
	if err != nil || json.Unmarshal(sent, &body) != nil {
		return nil
	}

	return body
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

// unknownPath answers as the API does to a request that accepts JSON; doing so for every request is the fake's own rule.
func unknownPath(w http.ResponseWriter, _ *http.Request) {
	writeStatus(w, http.StatusNotFound)
}

func unknownID(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(http.StatusNotFound)
}

func badRequest(w http.ResponseWriter) {
	writeStatus(w, http.StatusBadRequest)
}

// writeStatus answers with a status and its name alone, as the API does where it says no more.
func writeStatus(w http.ResponseWriter, status int) {
	writeJSON(w, status, map[string]any{"status": status, "error": http.StatusText(status)})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
