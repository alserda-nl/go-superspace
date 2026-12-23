package normalize

import (
	"net/netip"
	"slices"
	"strings"

	"github.com/alserda-nl/go-superspace/models"
)

// Value returns value in the form to send: a host name loses its final dot.
// A value of only a dot, and one that would still end in a dot, stay as written.
func Value(t models.RecordType, value string) string {
	trimmed, dotted := strings.CutSuffix(value, ".")
	if !holdsHost(t) || !dotted || trimmed == "" || strings.HasSuffix(trimmed, ".") {
		return value
	}

	return trimmed
}

// SameValue reports whether two values of a record of type t mean the same.
func SameValue(t models.RecordType, a, b string) bool {
	switch {
	case holdsHost(t):
		return strings.EqualFold(Value(t, a), Value(t, b))
	case t == models.TypeAAAA:
		return sameAddress(a, b)
	case t == models.TypeTLSA:
		return slices.EqualFunc(strings.Fields(a), strings.Fields(b), strings.EqualFold)
	default:
		return a == b
	}
}

func holdsHost(t models.RecordType) bool {
	switch t {
	case models.TypeCNAME, models.TypeMX, models.TypeNS, models.TypeSRV:
		return true
	default:
		return false
	}
}

// sameAddress compares the text when either side is not an address.
func sameAddress(a, b string) bool {
	first, firstErr := netip.ParseAddr(a)
	second, secondErr := netip.ParseAddr(b)
	if firstErr != nil || secondErr != nil {
		return a == b
	}

	return first == second
}
