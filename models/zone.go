package models

import (
	"encoding/json"
	"time"
)

// Zone is a DNS zone. Reading one zone fills Nameservers and Records; the list leaves them empty.
type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// DNSSEC says whether the zone is signed.
	DNSSEC bool `json:"dnssec"`
	// DNSSECData is the key of a signed zone as raw JSON, null for a zone that is not signed; DNSSECKey reads it.
	DNSSECData  json.RawMessage `json:"dnssec_data"`
	Nameservers []string        `json:"nameservers"`
	Account     Account         `json:"account"`
	Records     []Record        `json:"records"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

// Account is the account a zone belongs to.
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DNSSECKey is the key a zone is signed with, and the DS record a registry needs for it.
type DNSSECKey struct {
	// DSRecord is the whole DS record as text, such as "example.com. 3600 IN DS 12345 13 2 0123ABCD".
	DSRecord  string
	KeyTag    int
	Algorithm int
	// DigestType is the API's text for the digest type, such as "SHA256 (2)".
	DigestType string
	Digest     string
	PublicKey  string
	Flags      int
}

// DNSSECKey returns the key of a signed zone, and nil for a zone without one. It is nil too when
// the API's key lacks a field or holds one in another form, so that half a key is never passed on:
// a zone with DNSSEC true and no key is signed with a key that could not be read.
func (z Zone) DNSSECKey() *DNSSECKey {
	var read struct {
		DSRecord   *string `json:"DsRecord"`
		KeyTag     *int    `json:"KeyTag"`
		Algorithm  *int    `json:"Algorithm"`
		DigestType *string `json:"DigestType"`
		Digest     *string `json:"Digest"`
		PublicKey  *string `json:"PublicKey"`
		Flags      *int    `json:"Flags"`
	}
	if err := json.Unmarshal(z.DNSSECData, &read); err != nil {
		return nil
	}

	for _, text := range []*string{read.DSRecord, read.DigestType, read.Digest, read.PublicKey} {
		if text == nil || *text == "" {
			return nil
		}
	}
	for _, number := range []*int{read.KeyTag, read.Algorithm, read.Flags} {
		if number == nil {
			return nil
		}
	}

	return &DNSSECKey{
		DSRecord:   *read.DSRecord,
		KeyTag:     *read.KeyTag,
		Algorithm:  *read.Algorithm,
		DigestType: *read.DigestType,
		Digest:     *read.Digest,
		PublicKey:  *read.PublicKey,
		Flags:      *read.Flags,
	}
}
