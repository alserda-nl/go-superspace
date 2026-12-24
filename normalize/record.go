package normalize

import "github.com/alserda-nl/go-superspace/models"

// SameRecord reports whether two records in zone mean the same, whatever their TTLs.
// An SVCB or HTTPS value has to have its number in front: the priority field of such a record is not compared.
func SameRecord(zone string, a, b models.Record) bool {
	ownA, ownB := a.OwnFields(), b.OwnFields()

	return a.Type == b.Type &&
		SameName(zone, a.Name, b.Name) &&
		SameValue(a.Type, a.Value, b.Value) &&
		sameField(ownA.Priority, ownB.Priority) &&
		sameField(ownA.Weight, ownB.Weight) &&
		sameField(ownA.Port, ownB.Port) &&
		sameField(ownA.Flags, ownB.Flags) &&
		sameField(ownA.Tag, ownB.Tag)
}

// sameField holds for two unset fields; an unset one differs from a zero value.
func sameField[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}

	return *a == *b
}
