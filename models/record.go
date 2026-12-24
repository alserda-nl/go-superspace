// Package models holds the data types of the Superspace DNS API.
package models

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"
)

// RecordType is the number the API uses for the type of a record.
type RecordType int

// The record types the API knows, in the order of their numbers. Redirect, Flatten, PullZone and Script
// are types of Superspace's own platform, not DNS types.
const (
	TypeA RecordType = iota
	TypeAAAA
	TypeCNAME
	TypeTXT
	TypeMX
	TypeRedirect
	TypeFlatten
	TypePullZone
	TypeSRV
	TypeCAA
	TypePTR
	TypeScript
	TypeNS
	TypeSVCB
	TypeHTTPS
	TypeTLSA
)

// String returns the name of the type, or its number when the type is unknown.
func (t RecordType) String() string {
	switch t {
	case TypeA:
		return "A"
	case TypeAAAA:
		return "AAAA"
	case TypeCNAME:
		return "CNAME"
	case TypeTXT:
		return "TXT"
	case TypeMX:
		return "MX"
	case TypeRedirect:
		return "Redirect"
	case TypeFlatten:
		return "Flatten"
	case TypePullZone:
		return "PullZone"
	case TypeSRV:
		return "SRV"
	case TypeCAA:
		return "CAA"
	case TypePTR:
		return "PTR"
	case TypeScript:
		return "Script"
	case TypeNS:
		return "NS"
	case TypeSVCB:
		return "SVCB"
	case TypeHTTPS:
		return "HTTPS"
	case TypeTLSA:
		return "TLSA"
	default:
		return strconv.Itoa(int(t))
	}
}

// Creatable reports whether the API lets a client create a record of this type.
func (t RecordType) Creatable() bool {
	return slices.Contains(CreatableTypes(), t)
}

// CreatableTypes returns the types the API lets a client create, in the order of their numbers.
func CreatableTypes() []RecordType {
	return []RecordType{
		TypeA, TypeAAAA, TypeCNAME, TypeTXT, TypeMX, TypeSRV, TypeCAA, TypeNS, TypeSVCB, TypeHTTPS, TypeTLSA,
	}
}

// Record is a DNS record as the API returns it.
type Record struct {
	ID       string     `json:"id"`
	Type     RecordType `json:"record_type"`
	Name     string     `json:"name"`
	Value    string     `json:"value"`
	TTL      int        `json:"ttl"`
	Priority *int       `json:"priority"`
	Weight   *int       `json:"weight"`
	Port     *int       `json:"port"`
	Flags    *int       `json:"flags"`
	Tag      *string    `json:"record_tag"`
	// Comment is a note on the record. The API takes one in a create and in a change; RecordCreate and
	// RecordUpdate do not send it.
	Comment string `json:"comment"`
	// Site is the site of the platform that the record belongs to, as raw JSON; null for a record of no site.
	Site      json.RawMessage `json:"site"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// HasSite reports whether the record belongs to a site of the platform, which by the API's
// documentation wrote it.
func (r Record) HasSite() bool {
	return len(r.Site) > 0 && string(r.Site) != "null"
}

// OwnFields returns the record without the fields its type does not have: an MX keeps its priority, an SRV its
// priority, weight and port, a CAA its flags and tag, and every other type none of these five.
// The API returns a priority next to an SVCB or HTTPS value, which carries it in the value.
func (r Record) OwnFields() Record {
	own := r
	own.Priority, own.Weight, own.Port, own.Flags, own.Tag = nil, nil, nil, nil, nil

	switch r.Type {
	case TypeMX:
		own.Priority = r.Priority
	case TypeSRV:
		own.Priority, own.Weight, own.Port = r.Priority, r.Weight, r.Port
	case TypeCAA:
		own.Flags, own.Tag = r.Flags, r.Tag
	}

	return own
}

// RecordCreate holds the fields of a new record; an unset optional field is not sent.
type RecordCreate struct {
	Type  RecordType `json:"record_type"`
	Name  string     `json:"name"`
	Value string     `json:"value"`
	// TTL in seconds; 0 leaves it to the API.
	TTL      int     `json:"ttl,omitempty"`
	Priority *int    `json:"priority,omitempty"`
	Weight   *int    `json:"weight,omitempty"`
	Port     *int    `json:"port,omitempty"`
	Flags    *int    `json:"flags,omitempty"`
	Tag      *string `json:"record_tag,omitempty"`
}

// RecordUpdate holds the fields of a record to change; a nil field is not sent. It has no name and no type:
// the API ignores a change of either.
type RecordUpdate struct {
	Value    *string `json:"value,omitempty"`
	TTL      *int    `json:"ttl,omitempty"`
	Priority *int    `json:"priority,omitempty"`
	Weight   *int    `json:"weight,omitempty"`
	Port     *int    `json:"port,omitempty"`
	Flags    *int    `json:"flags,omitempty"`
	Tag      *string `json:"record_tag,omitempty"`
}
