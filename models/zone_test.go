package models_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZone_DecodesAListEntryAndARead(t *testing.T) {
	const listEntry = `{"id":"7f0c9d1e-0000-4000-8000-000000000001","name":"example.com","dnssec":true,
		"account":{"id":"3b2a1c0d-0000-4000-8000-000000000002","name":"Example account"},
		"created_at":"2026-01-02T03:04:05.678Z","updated_at":"2026-01-02T03:04:05.678Z"}`
	const read = `{"id":"7f0c9d1e-0000-4000-8000-000000000001","name":"example.com","dnssec":true,
		"nameservers":["ns1.example.org","ns2.example.org"],
		"account":{"id":"3b2a1c0d-0000-4000-8000-000000000002","name":"Example account"},
		"records":[{"id":"9d8c7b6a-0000-4000-8000-000000000003","record_type":0,"name":"www","value":"192.0.2.1"}],
		"created_at":"2026-01-02T03:04:05.678Z","updated_at":"2026-01-02T03:04:05.678Z"}`

	stamp := time.Date(2026, time.January, 2, 3, 4, 5, 678_000_000, time.UTC)
	entry := models.Zone{
		ID:     "7f0c9d1e-0000-4000-8000-000000000001",
		Name:   "example.com",
		DNSSEC: true,
		Account: models.Account{
			ID:   "3b2a1c0d-0000-4000-8000-000000000002",
			Name: "Example account",
		},
		CreatedAt: stamp,
		UpdatedAt: stamp,
	}

	full := entry
	full.Nameservers = []string{"ns1.example.org", "ns2.example.org"}
	full.Records = []models.Record{
		{
			ID:    "9d8c7b6a-0000-4000-8000-000000000003",
			Type:  models.TypeA,
			Name:  "www",
			Value: "192.0.2.1",
		},
	}

	tests := []struct {
		name     string
		answer   string
		expected models.Zone
	}{
		{
			name:     "a list entry has no name servers and no records",
			answer:   listEntry,
			expected: entry,
		},
		{
			name:     "a read has name servers and records",
			answer:   read,
			expected: full,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var zone models.Zone
			err := json.Unmarshal([]byte(tt.answer), &zone)

			require.NoError(t, err)
			assert.Equal(t, tt.expected, zone)
		})
	}
}

// wholeKey is a zone's key as the API gives it. DNSSECKey leaves Enabled and DsConfigured out: neither says
// whether the registry holds the DS record.
const wholeKey = `{"Enabled":true,"DsRecord":"example.com. 3600 IN DS 12345 13 2 0123ABCD","Digest":"0123ABCD",
	"DigestType":"SHA256 (2)","Algorithm":13,"PublicKey":"AAAA","KeyTag":12345,"Flags":257,"DsConfigured":false}`

func TestZone_DNSSECKeyIsNilUnlessTheKeyIsWhole(t *testing.T) {
	tests := []struct {
		name     string
		data     string
		expected *models.DNSSECKey
	}{
		{
			name: "a whole key",
			data: wholeKey,
			expected: &models.DNSSECKey{
				DSRecord:   "example.com. 3600 IN DS 12345 13 2 0123ABCD",
				KeyTag:     12345,
				Algorithm:  13,
				DigestType: "SHA256 (2)",
				Digest:     "0123ABCD",
				PublicKey:  "AAAA",
				Flags:      257,
			},
		},
		{
			name: "null, as for a zone that is not signed",
			data: `null`,
		},
		{
			name: "a key tag that is a text",
			data: strings.Replace(wholeKey, `"KeyTag":12345`, `"KeyTag":"12345"`, 1),
		},
		{
			name: "a key tag with a fraction",
			data: strings.Replace(wholeKey, `"KeyTag":12345`, `"KeyTag":12345.5`, 1),
		},
		{
			name: "a key tag below 0",
			data: strings.Replace(wholeKey, `"KeyTag":12345`, `"KeyTag":-1`, 1),
		},
		{
			name: "a key tag over 16 bits",
			data: strings.Replace(wholeKey, `"KeyTag":12345`, `"KeyTag":65536`, 1),
		},
		{
			name: "an algorithm over 8 bits",
			data: strings.Replace(wholeKey, `"Algorithm":13`, `"Algorithm":256`, 1),
		},
		{
			name: "flags over 16 bits",
			data: strings.Replace(wholeKey, `"Flags":257`, `"Flags":65536`, 1),
		},
		{
			name: "a digest that is a number",
			data: strings.Replace(wholeKey, `"Digest":"0123ABCD"`, `"Digest":123`, 1),
		},
		{
			name: "a text in place of the key",
			data: `"on"`,
		},
		{
			name: "a list in place of the key",
			data: `[]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var zone models.Zone
			err := json.Unmarshal(fmt.Appendf(nil, `{"id":"z","name":"example.com","dnssec":true,"dnssec_data":%s}`, tt.data), &zone)

			require.NoError(t, err)
			assert.Equal(t, tt.expected, zone.DNSSECKey())
		})
	}

	t.Run("a whole key in a zone that is not signed", func(t *testing.T) {
		zone := models.Zone{DNSSECData: json.RawMessage(wholeKey)}

		assert.Nil(t, zone.DNSSECKey())
	})

	t.Run("an answer without the member", func(t *testing.T) {
		var zone models.Zone
		err := json.Unmarshal([]byte(`{"id":"z","name":"example.com","dnssec":true}`), &zone)

		require.NoError(t, err)
		assert.Nil(t, zone.DNSSECKey())
	})
}

func TestZone_DNSSECKeyNeedsEachOfItsSevenMembers(t *testing.T) {
	members := []string{"DsRecord", "KeyTag", "Algorithm", "DigestType", "Digest", "PublicKey", "Flags"}
	faults := []struct {
		name  string
		apply func(key map[string]any, member string)
	}{
		{
			name: "missing",
			apply: func(key map[string]any, member string) {
				delete(key, member)
			},
		},
		{
			name: "null",
			apply: func(key map[string]any, member string) {
				key[member] = nil
			},
		},
		{
			name: "an empty text",
			apply: func(key map[string]any, member string) {
				key[member] = ""
			},
		},
	}

	for _, member := range members {
		for _, fault := range faults {
			t.Run(fmt.Sprintf("%s %s", member, fault.name), func(t *testing.T) {
				var key map[string]any
				require.NoError(t, json.Unmarshal([]byte(wholeKey), &key))
				fault.apply(key, member)

				data, err := json.Marshal(key)
				require.NoError(t, err)

				zone := models.Zone{DNSSEC: true, DNSSECData: data}

				assert.Nil(t, zone.DNSSECKey())
			})
		}
	}
}
