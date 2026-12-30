package models

import (
	"encoding/json"
	"time"
)

// Zone is a DNS zone. The list leaves Nameservers and Records empty; every other call fills them as
// the API gives them.
type Zone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// DNSSEC says whether the zone is signed.
	DNSSEC bool `json:"dnssec"`
	// DNSSECData is the key of a signed zone as the API sent it, and the JSON null, not nil, for a zone
	// that is not signed: DNSSEC says whether it is, and DNSSECKey reads the key.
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

// DNSSECKey returns the key of a signed zone, and nil for a zone without one. It is nil too when a
// field of the API's key is missing, empty or in another form, so that half a key is never passed on:
// for a zone with DNSSEC true that is a key that could not be read, and DNSSECData holds what was sent.
func (z Zone) DNSSECKey() *DNSSECKey {
	// The numbers have the sizes of a DS record's fields, so one that does not fit fails to decode.
	var read struct {
		DSRecord   *string `json:"DsRecord"`
		KeyTag     *uint16 `json:"KeyTag"`
		Algorithm  *uint8  `json:"Algorithm"`
		DigestType *string `json:"DigestType"`
		Digest     *string `json:"Digest"`
		PublicKey  *string `json:"PublicKey"`
		Flags      *uint16 `json:"Flags"`
	}
	if err := json.Unmarshal(z.DNSSECData, &read); err != nil {
		return nil
	}

	for _, text := range []*string{read.DSRecord, read.DigestType, read.Digest, read.PublicKey} {
		if text == nil || *text == "" {
			return nil
		}
	}
	if read.KeyTag == nil || read.Algorithm == nil || read.Flags == nil {
		return nil
	}

	return &DNSSECKey{
		DSRecord:   *read.DSRecord,
		KeyTag:     int(*read.KeyTag),
		Algorithm:  int(*read.Algorithm),
		DigestType: *read.DigestType,
		Digest:     *read.Digest,
		PublicKey:  *read.PublicKey,
		Flags:      int(*read.Flags),
	}
}
