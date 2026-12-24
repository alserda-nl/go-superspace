package normalize

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/alserda-nl/go-superspace/models"
)

// Value returns value in the form to send: the host name of a CNAME, MX, NS or SRV value loses its final dot and
// the target of an SVCB or HTTPS value gets one, as the API stores them. A value of only a dot stays as written.
// Other differences the API makes stay: see SameValue for which of them count as the same.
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
// It does not forgive quotes around a TXT value, white space at its ends, or an SVCB or HTTPS value without its number in front.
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
	rest := strings.TrimLeftFunc(value, unicode.IsSpace)
	if words := strings.Fields(rest); len(words) > 0 && isNumber(words[0]) {
		rest = strings.TrimLeftFunc(rest[len(words[0]):], unicode.IsSpace)
	}
	before = value[:len(value)-len(rest)]

	end := strings.IndexFunc(rest, unicode.IsSpace)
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
