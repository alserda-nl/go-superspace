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
// It refuses white space, a character outside ASCII, an empty or too long label, and a name the
// API would store under another name.
func Name(zone, name string) (string, error) {
	if zoneName(zone) == "" {
		return "", fmt.Errorf("name %q has no zone to go in: the zone's name is empty", name)
	}

	if strings.ContainsFunc(name, unicode.IsSpace) {
		return "", fmt.Errorf("name %q holds white space", name)
	}

	if strings.ContainsFunc(name, func(r rune) bool { return r > unicode.MaxASCII }) {
		return "", fmt.Errorf("name %q holds a character outside ASCII; an internationalized name goes in its xn-- form", name)
	}

	zone = zoneName(zone)
	relative, root := relativeName(zone, name)
	if root {
		return zone, nil
	}

	if err := checkLabels(zone, name, relative); err != nil {
		return "", fmt.Errorf("name %q %w", name, err)
	}

	// The API cuts the zone's name off the end of a name and reads "@" as the root.
	switch {
	case relative == "@":
		return "", fmt.Errorf(`name %q puts "@" before the zone's name; write "@" alone for the zone's root`, name)
	case relative == zone, strings.HasSuffix(relative, "."+zone):
		return "", fmt.Errorf("name %q holds the zone's name twice; write it once or leave it out", name)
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

// checkLabels returns what is wrong with relative, worded to follow the name in Name's error.
func checkLabels(zone, name, relative string) error {
	// The API stores a single dot left at the end as part of the name.
	if strings.HasSuffix(relative, ".") && relative != "." && !strings.Contains(name, "..") {
		return fmt.Errorf("ends in a dot, so it reads as a full name outside zone %q; leave the dot off a name in the zone", zone)
	}

	for label := range strings.SplitSeq(relative, ".") {
		if label == "" {
			return errors.New("holds an empty label: a dot at the start, or two dots in a row")
		}

		if len(label) > maxLabel {
			return fmt.Errorf("holds a label over %d characters", maxLabel)
		}
	}

	return nil
}
