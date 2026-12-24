// Package cases holds the table of what the API answers to a create and to a change, for tests of
// this module and of modules built on it. Rows follow the API, so a release can add or change one.
//
// Every row has Label in its name or its value, so that a test against a real zone can find and
// remove what it made. The record of a row with a change is named "pair-" and what the change is.
package cases

// Kind says whether a row's request is one to send.
type Kind int

// The kinds of a row.
const (
	// Sent is a request a caller may send: the API refuses it, or stores what normalize counts as the same.
	Sent Kind = iota
	// Never is a request to keep from sending: normalize refuses its name, it sends no name, or the
	// API accepts its create or its change and stores something other than what was asked.
	Never
)

// Case is a create and what the API answers to it.
type Case struct {
	Name   string // unique, the subtest's name
	Kind   Kind
	Send   map[string]any // the dns_record object of the create: plain strings, ints and nil; record_type is the API's number of the type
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
	Stored map[string]any // for a 202: the record read after it, the same fields as Case.Stored
	Errors []string
}

// Label is the word in the name or the value of every row; a test against a real zone replaces it with a label of its own.
const Label = "label"

// Zone is the zone of every row.
const Zone = "example.com"

// All returns the rows of the table, in a new slice on every call.
func All() []Case {
	return rows()
}
