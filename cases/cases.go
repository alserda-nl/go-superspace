// Package cases holds the table of what the API answers to a create and to a change.
package cases

// Kind says whether our code sends the request of a row.
type Kind int

// The kinds of a row.
const (
	// Sent is a request our code may send.
	Sent Kind = iota
	// Never is a request our code never sends: normalize refuses it, the client's types
	// cannot write it, or the API changes what it means without an error.
	Never
)

// Case is a create and what the API answers to it.
type Case struct {
	Name   string // unique, the subtest's name
	Kind   Kind
	Send   map[string]any // the dns_record object of the create: plain strings, ints and nil
	Status int            // 200 or 422
	Stored map[string]any // for a 200: record_type, name, value and ttl, and each other field that is set
	Errors []string       // the refusal's texts, as the API sends them
	Code   string         // the refusal's code, when it has one
	Change *Change        // nil, or one change sent to the record the create made
}

// Change is a change to a record and what the API answers to it.
type Change struct {
	Send   map[string]any // the dns_record object of the change
	Status int            // 202 or 422
	Stored map[string]any // the record read after it, the same fields as Case.Stored
	Errors []string
}

// Zone is the zone of every row.
const Zone = "example.com"

// All returns the rows of the table, in a new slice on every call.
func All() []Case {
	return rows()
}
