package normalize

import "github.com/alserda-nl/go-superspace/models"

// SameRecord reports whether two records in zone mean the same, whatever their TTLs.
// An SVCB or HTTPS value has to have its number in front: the priority field of such a record is not compared.
func SameRecord(zone string, a, b models.Record) bool {
	return a.Type == b.Type &&
		SameName(zone, a.Name, b.Name) &&
		SameValue(a.Type, a.Value, b.Value) &&
		sameTypeFields(a, b)
}

// sameTypeFields compares the fields that only some types have; a and b are of one type.
func sameTypeFields(a, b models.Record) bool {
	switch a.Type {
	case models.TypeMX:
		return sameField(a.Priority, b.Priority)
	case models.TypeSRV:
		return sameField(a.Priority, b.Priority) && sameField(a.Weight, b.Weight) && sameField(a.Port, b.Port)
	case models.TypeCAA:
		return sameField(a.Flags, b.Flags) && sameField(a.Tag, b.Tag)
	default:
		// SVCB and HTTPS carry their priority in the value, which SameValue compares.
		return true
	}
}

// sameField holds for two unset fields; an unset one differs from a zero value.
func sameField[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}
