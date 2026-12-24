package normalize

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/alserda-nl/go-superspace/models"
)

// Value returns value in the form the API stores: the host name of a CNAME, MX, NS or SRV value
// loses its final dot, and the target of an SVCB or HTTPS value gets one. A value of only a dot,
// and one that would still end in a dot, stay as written.
// The API drops quotes around a TXT value and white space at its ends, and puts the priority in
// front of an SVCB or HTTPS value sent without its number; Value leaves these as they are, and
// SameValue counts them as different.
func Value(t models.RecordType, value string) string {
	if isService(t) {
		before, target, after := cutTarget(value)
		if target == "" || strings.HasSuffix(target, ".") {
			return value
		}

		return fmt.Sprintf("%s%s.%s", before, target, after)
	}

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
	case isService(t):
		return sameService(Value(t, a), Value(t, b))
	case t == models.TypeAAAA:
		return sameAddress(a, b)
	case t == models.TypeTLSA:
		return slices.EqualFunc(strings.Fields(a), strings.Fields(b), strings.EqualFold)
	default:
		return a == b
	}
}

func isService(t models.RecordType) bool {
	return t == models.TypeSVCB || t == models.TypeHTTPS
}

// cutTarget cuts an SVCB or HTTPS value around its target, which follows the number when there is one.
func cutTarget(value string) (before, target, after string) {
	rest := strings.TrimLeft(value, " ")
	if first, tail, _ := strings.Cut(rest, " "); isNumber(first) {
		rest = strings.TrimLeft(tail, " ")
	}
	before = value[:len(value)-len(rest)]

	end := strings.IndexByte(rest, ' ')
	if end < 0 {
		return before, rest, ""
	}

	return before, rest[:end], rest[end:]
}

func isNumber(text string) bool {
	_, err := strconv.Atoi(text)

	return err == nil
}

// sameService compares the targets without regard to capitals, and everything else exactly.
func sameService(a, b string) bool {
	beforeA, targetA, afterA := cutTarget(a)
	beforeB, targetB, afterB := cutTarget(b)

	return beforeA == beforeB && strings.EqualFold(targetA, targetB) && afterA == afterB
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
