package fakesuperspace

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alserda-nl/go-superspace/models"
)

// zoneWrapper is the member a create and a change of a zone send their fields in.
const zoneWrapper = "dns_zone"

func (s *Server) listZones(w http.ResponseWriter, r *http.Request) {
	listed := make([]zone, 0, len(s.zones))
	for _, stored := range s.zones {
		entry := *stored
		entry.Records, entry.Nameservers = nil, nil
		listed = append(listed, entry)
	}

	// The API orders zones by name with hyphens and dots left out.
	plain := strings.NewReplacer("-", "", ".", "")
	slices.SortFunc(listed, func(a, b zone) int {
		return cmp.Or(cmp.Compare(plain.Replace(a.Name), plain.Replace(b.Name)), cmp.Compare(a.Name, b.Name))
	})

	// The API gives 50 zones a page when none is asked for, and 100 at most by its documentation.
	perPage := min(positive(r.URL.Query().Get("per_page"), 50), 100)
	page := positive(r.URL.Query().Get("page"), 1)
	// The page is capped first, so a huge number cannot overflow.
	start := min(min(page-1, len(listed))*perPage, len(listed))
	end := min(start+perPage, len(listed))

	writeJSON(w, http.StatusOK, map[string]any{"dns_zones": listed[start:end]})
}

func (s *Server) readZone(w http.ResponseWriter, r *http.Request) {
	found := s.zone(r.PathValue("zone"))
	if found == nil {
		unknownID(w)
		return
	}

	// The records come in the order they were made, which is the fake's own rule: the API returns them in no
	// order to rely on.
	writeJSON(w, http.StatusOK, map[string]any{"dns_zone": found})
}

// positive returns the number in text when it is above 0, else fallback.
// Falling back for a text that is no such number is the fake's own rule.
func positive(text string, fallback int) int {
	number, err := strconv.Atoi(text)
	if err != nil || number < 1 {
		return fallback
	}

	return number
}

// addZone adds a new zone called name, empty and not signed; the caller holds the lock.
// Filling its name servers at once is the fake's own rule.
func (s *Server) addZone(name string) *zone {
	now := time.Now().UTC()
	added := &zone{
		Zone: models.Zone{
			ID:   s.newID("0b000000"),
			Name: name,
			Account: models.Account{
				ID:   AccountID,
				Name: "Example",
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		Nameservers: []string{"ns1.example.net", "ns2.example.net"},
		Records:     []*storedRecord{},
	}
	s.zones = append(s.zones, added)

	return added
}

func (s *Server) createZone(w http.ResponseWriter, r *http.Request) {
	// Looking at the account before the body is the fake's own order.
	switch account := r.Header.Get("X-Auth-Account"); {
	case account == "":
		writeJSON(w, http.StatusBadRequest, map[string]any{"errors": []string{"Missing X-Auth-Account"}})
		return
	case account != AccountID:
		refuseKey(w)
		return
	}

	fields, ok := dnsZone(r)
	if !ok {
		badRequest(w)
		return
	}

	// A dnssec next to the name is not read, and a name that is no text counts as none: both the fake's own rules.
	name, _ := fields["name"].(string)
	if problem := s.zoneNameProblem(name); problem != "" {
		refuse(w, "invalid_zone", problem)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{zoneWrapper: s.addZone(strings.ToLower(name))})
}

// zoneNameProblem returns the API's text for a name it makes no zone for, or "" for a name it takes.
// The API knows which extensions exist; taking every name of two labels is the fake's own rule.
// So are the three extensions after example, and what a label may hold.
func (s *Server) zoneNameProblem(name string) string {
	labels := strings.Split(name, ".")

	switch {
	case name == "":
		return "Name is missing"
	case len(labels) != 2:
		return "Name is not a top level domain name"
	case slices.Contains([]string{"example", "invalid", "localhost", "test"}, strings.ToLower(labels[1])), slices.ContainsFunc(labels, badLabel):
		return "Name is an invalid domain name"
	case slices.ContainsFunc(s.zones, func(other *zone) bool { return strings.EqualFold(other.Name, name) }):
		return "Name is already in use"
	}

	return ""
}

// badLabel reports whether a label is empty, longer than 63, or holds something other than a letter, a digit or a hyphen.
func badLabel(label string) bool {
	return label == "" || len(label) > 63 || strings.ContainsFunc(label, func(r rune) bool {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'

		return !letter && (r < '0' || r > '9') && r != '-'
	})
}

func (s *Server) changeZone(w http.ResponseWriter, r *http.Request) {
	found := s.zone(r.PathValue("zone"))
	if found == nil {
		unknownID(w)
		return
	}

	fields, ok := dnsZone(r)
	if !ok {
		badRequest(w)
		return
	}

	// A change reads its dnssec alone. Not reading one that is neither true nor false is the fake's own rule.
	if sent, present := fields["dnssec"]; present {
		switch on := sent.(type) {
		case nil:
			writeJSON(w, http.StatusInternalServerError, map[string]any{"status": http.StatusInternalServerError, "error": "Internal Server Error"})
			return
		case bool:
			s.sign(found, on)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{zoneWrapper: found})
}

// sign switches the signing of a zone; a zone that already is as asked stays as it is, its key included.
// A new key each time a zone goes from off to on is the fake's own rule.
func (s *Server) sign(z *zone, on bool) {
	if z.DNSSEC == on {
		return
	}

	z.DNSSEC, z.DNSSECData, z.UpdatedAt = on, nil, time.Now().UTC()
	if !on {
		return
	}

	s.keys++
	tag := 10000 + s.keys
	digest := fmt.Sprintf("%064X", tag)
	// A map of these values always encodes.
	z.DNSSECData, _ = json.Marshal(map[string]any{
		"Enabled":      true,
		"DsRecord":     fmt.Sprintf("%s. 3600 IN DS %d 13 2 %s", z.Name, tag, digest),
		"Digest":       digest,
		"DigestType":   "SHA256 (2)",
		"Algorithm":    13,
		"PublicKey":    base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{byte(tag)}, 64)),
		"KeyTag":       tag,
		"Flags":        257,
		"DsConfigured": false,
	})
}

func (s *Server) deleteZone(w http.ResponseWriter, r *http.Request) {
	found := s.zone(r.PathValue("zone"))
	if found == nil {
		unknownID(w)
		return
	}

	// Both refusals are as Superspace's API documentation describes them.
	switch {
	case slices.ContainsFunc(found.Records, func(record *storedRecord) bool { return record.HasSite() }):
		refuse(w, "", "Unable to delete, has linked sites.")
		return
	case slices.ContainsFunc(found.Records, func(record *storedRecord) bool { return record.locked }):
		refuse(w, "", "Unable to delete, has redirects.")
		return
	}

	s.zones = slices.DeleteFunc(s.zones, func(other *zone) bool {
		return other == found
	})

	accepted(w)
}

// dnsZone returns the fields of the body's "dns_zone" object, or without one the body's own name and
// dnssec, and false when that leaves nothing. The API reads a name without the wrapper; reading a
// dnssec that way is the fake's own rule.
func dnsZone(r *http.Request) (map[string]any, bool) {
	var body map[string]any

	sent, err := io.ReadAll(r.Body)
	if err != nil || json.Unmarshal(sent, &body) != nil {
		return nil, false
	}

	fields, wrapped := body[zoneWrapper].(map[string]any)
	if !wrapped {
		fields = map[string]any{}
		for _, member := range []string{"name", "dnssec"} {
			if value, present := body[member]; present {
				fields[member] = value
			}
		}
	}

	return fields, len(fields) > 0
}
