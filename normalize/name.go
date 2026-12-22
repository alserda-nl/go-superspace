// Package normalize holds the form in which record names and values are sent and compared.
package normalize

import (
	"fmt"
	"strings"
	"unicode"
)

// maxLabel is the longest a label of a name can be.
const maxLabel = 63

// Name returns name in the form to send: lower case and relative to zone, or the zone's name for its root.
func Name(zone, name string) (string, error) {
	zone = zoneName(zone)
	relative := relativeName(zone, name)

	// The API reads the zone's own name as the root, so a label under the zone cannot spell it.
	if relative == zone && !isRoot(zone, strings.ToLower(name)) {
		return "", fmt.Errorf("name %q repeats the zone's name, which reads as its root", name)
	}

	if strings.ContainsFunc(relative, unicode.IsSpace) {
		return "", fmt.Errorf("name %q holds white space", name)
	}

	for label := range strings.SplitSeq(relative, ".") {
		if label == "" {
			return "", fmt.Errorf("name %q holds an empty label", name)
		}

		if len(label) > maxLabel {
			return "", fmt.Errorf("name %q holds a label over %d characters", name, maxLabel)
		}
	}

	return relative, nil
}

// SameName reports whether two names in zone are the same record name, ignoring case.
// It counts the empty name, the zone's name with a dot and a relative name with a dot as their
// plain forms, on the assumption that a nameserver serves them alike.
func SameName(zone, a, b string) bool {
	zone = zoneName(zone)

	return comparedName(zone, a) == comparedName(zone, b)
}

// FQDN returns the full name of a record in zone, without a dot at the end.
func FQDN(zone, name string) string {
	zone = zoneName(zone)

	relative := comparedName(zone, name)
	if relative == zone {
		return zone
	}

	return relative + "." + zone
}

func zoneName(zone string) string {
	return strings.TrimSuffix(strings.ToLower(zone), ".")
}

// relativeName expects zone as zoneName returns it.
func relativeName(zone, name string) string {
	name = strings.ToLower(name)

	if isRoot(zone, name) {
		return zone
	}

	for _, suffix := range []string{"." + zone, "." + zone + "."} {
		if relative, ok := strings.CutSuffix(name, suffix); ok {
			return relative
		}
	}

	return name
}

// isRoot expects zone as zoneName returns it, and name in lower case.
func isRoot(zone, name string) bool {
	return name == "" || name == "@" || name == zone || name == zone+"."
}

func comparedName(zone, name string) string {
	return strings.TrimSuffix(relativeName(zone, name), ".")
}
