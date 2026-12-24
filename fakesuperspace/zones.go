package fakesuperspace

import (
	"cmp"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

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
