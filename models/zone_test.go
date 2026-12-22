package models_test

import (
	"encoding/json"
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
