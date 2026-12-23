// Package normalize holds the form in which record names and values are sent and compared.
package normalize

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// maxLabel is the longest a label of a name can be.
const maxLabel = 63

// Name returns name in the form to send: lower case and relative to zone, or the zone's name for its root.
// It refuses a name that is no DNS name, and one the API would store under another name.
func Name(zone, name string) (string, error) {
	if strings.ContainsFunc(name, func(r rune) bool { return r > unicode.MaxASCII }) {
		return "", fmt.Errorf("name %q holds a character outside ASCII; write such a name in its xn-- form", name)
	}

	zone = zoneName(zone)
	relative, root := relativeName(zone, name)
	if root {
		return zone, nil
	}

	if err := checkLabels(zone, relative); err != nil {
		return "", fmt.Errorf("name %q %w", name, err)
	}

	// The API cuts the zone's name off a name and reads "@" as the root, so it would not keep such a result.
	if again, rootAgain := relativeName(zone, relative); rootAgain || again != relative {
		return "", fmt.Errorf("name %q repeats the zone's name or names its root, so it would be stored as another name", name)
	}

	return relative, nil
}

// SameName reports whether two names in zone are the same record name, ignoring case.
// It counts the empty name, the zone's name with a dot and a relative name with a dot as their
// plain forms, on the assumption that a nameserver serves them alike.
func SameName(zone, a, b string) bool {
	return FQDN(zone, a) == FQDN(zone, b)
}

// FQDN returns the full name of a record in zone, in lower case and without a dot at the end.
func FQDN(zone, name string) string {
	zone = zoneName(zone)

	relative, root := relativeName(zone, name)
	if root {
		return zone
	}

	return strings.TrimSuffix(relative, ".") + "." + zone
}

func zoneName(zone string) string {
	return strings.TrimSuffix(strings.ToLower(zone), ".")
}

// relativeName returns name in lower case without the zone's name, and whether it names the zone's
// root. It expects zone as zoneName returns it.
func relativeName(zone, name string) (string, bool) {
	name = strings.ToLower(name)

	switch name {
	case "", "@", zone, zone + ".":
		return "", true
	}

	for _, suffix := range []string{"." + zone, "." + zone + "."} {
		if relative, ok := strings.CutSuffix(name, suffix); ok {
			return relative, false
		}
	}

	return name, false
}

// checkLabels returns what keeps relative from being a name in zone.
func checkLabels(zone, relative string) error {
	if strings.ContainsFunc(relative, unicode.IsSpace) {
		return errors.New("holds white space")
	}

	// The API stores a dot left at the end as part of the name.
	if strings.HasSuffix(relative, ".") && relative != "." {
		return fmt.Errorf("ends in a dot but is not in zone %q", zone)
	}

	for label := range strings.SplitSeq(relative, ".") {
		if label == "" {
			return errors.New("holds an empty label")
		}

		if len(label) > maxLabel {
			return fmt.Errorf("holds a label over %d characters", maxLabel)
		}
	}

	return nil
}
