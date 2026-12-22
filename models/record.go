// Package models holds the data types of the Superspace DNS API.
package models

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// RecordType is the number the API uses for the type of a record.
type RecordType int

// The record types the API knows.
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

// ParseRecordType returns the type with this name, ignoring case.
func ParseRecordType(name string) (RecordType, bool) {
	for t := TypeA; t <= TypeTLSA; t++ {
		if strings.EqualFold(t.String(), name) {
			return t, true
		}
	}

	return 0, false
}

// Creatable reports whether a record of this type can be created.
func (t RecordType) Creatable() bool {
	switch t {
	case TypeA, TypeAAAA, TypeCNAME, TypeTXT, TypeMX, TypeSRV, TypeCAA, TypeNS, TypeSVCB, TypeHTTPS, TypeTLSA:
		return true
	default:
		return false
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
	Comment  string     `json:"comment"`
	// Site is the site object of the record, kept as raw JSON.
	Site      json.RawMessage `json:"site"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// HasSite reports whether the record has a site.
func (r Record) HasSite() bool {
	return len(r.Site) > 0 && string(r.Site) != "null"
}

// RecordCreate holds the fields of a new record; an unset optional field is not sent.
type RecordCreate struct {
	Type     RecordType `json:"record_type"`
	Name     string     `json:"name"`
	Value    string     `json:"value"`
	TTL      int        `json:"ttl,omitempty"`
	Priority *int       `json:"priority,omitempty"`
	Weight   *int       `json:"weight,omitempty"`
	Port     *int       `json:"port,omitempty"`
	Flags    *int       `json:"flags,omitempty"`
	Tag      *string    `json:"record_tag,omitempty"`
}

// RecordUpdate holds the fields of a record to change; a nil field is not sent.
type RecordUpdate struct {
	Value    *string `json:"value,omitempty"`
	TTL      *int    `json:"ttl,omitempty"`
	Priority *int    `json:"priority,omitempty"`
	Weight   *int    `json:"weight,omitempty"`
	Port     *int    `json:"port,omitempty"`
	Flags    *int    `json:"flags,omitempty"`
	Tag      *string `json:"record_tag,omitempty"`
}
