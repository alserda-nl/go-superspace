package models_test

import (
	"encoding/json"
	"testing"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T {
	return &v
}

func TestRecord_DecodesWhatItDoesNotKnow(t *testing.T) {
	const answer = `{"id":"7f0c9d1e-0000-4000-8000-000000000001","record_type":99,"ttl":300,"name":null,
		"value":"x","priority":null,"weight":null,"port":null,"flags":null,"record_tag":null,"comment":null,
		"site":null,"created_at":"2026-01-02T03:04:05.678Z","updated_at":"2026-01-02T03:04:05.678Z","new_field":1}`

	var record models.Record
	require.NoError(t, json.Unmarshal([]byte(answer), &record))

	assert.Equal(t, models.RecordType(99), record.Type)
	assert.Equal(t, "99", record.Type.String())
	assert.Empty(t, record.Name)
	assert.Empty(t, record.Comment)
	assert.Nil(t, record.Priority)
	assert.False(t, record.HasSite())
	assert.Equal(t, 678_000_000, record.CreatedAt.Nanosecond())
}

func TestRecord_HasSite(t *testing.T) {
	tests := []struct {
		name     string
		answer   string
		expected bool
	}{
		{
			name:     "a site object",
			answer:   `{"site":{"id":"x"}}`,
			expected: true,
		},
		{
			name:     "a null site",
			answer:   `{"site":null}`,
			expected: false,
		},
		{
			name:     "an answer without a site",
			answer:   `{}`,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var record models.Record
			require.NoError(t, json.Unmarshal([]byte(tt.answer), &record))

			actual := record.HasSite()

			assert.Equal(t, tt.expected, actual)
		})
	}
}

func TestRecordType_NamesAndNumbers(t *testing.T) {
	assert.Equal(t, models.RecordType(8), models.TypeSRV)
	assert.Equal(t, models.RecordType(15), models.TypeTLSA)
	assert.Equal(t, "MX", models.TypeMX.String())

	parsed, ok := models.ParseRecordType("cname")
	assert.Equal(t, models.TypeCNAME, parsed)
	assert.True(t, ok)

	unknown, ok := models.ParseRecordType("nope")
	assert.Equal(t, models.RecordType(0), unknown)
	assert.False(t, ok)
}

func TestRecordType_Creatable(t *testing.T) {
	tests := []struct {
		name     string
		types    []models.RecordType
		expected bool
	}{
		{
			name: "the types a client can create",
			types: []models.RecordType{
				models.TypeA, models.TypeAAAA, models.TypeCNAME, models.TypeTXT, models.TypeMX, models.TypeSRV,
				models.TypeCAA, models.TypeNS, models.TypeSVCB, models.TypeHTTPS, models.TypeTLSA,
			},
			expected: true,
		},
		{
			name: "the other types and an unknown one",
			types: []models.RecordType{
				models.TypeRedirect, models.TypeFlatten, models.TypePullZone, models.TypePTR, models.TypeScript, 99,
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, recordType := range tt.types {
				actual := recordType.Creatable()

				assert.Equal(t, tt.expected, actual, recordType.String())
			}
		})
	}
}

func TestRecordCreate_SendsAZeroPriorityAndNoUnsetField(t *testing.T) {
	create := models.RecordCreate{
		Type:     models.TypeMX,
		Name:     "example.com",
		Value:    ".",
		Priority: ptr(0),
	}

	body, err := json.Marshal(create)

	require.NoError(t, err)
	assert.JSONEq(t, `{"record_type":4,"name":"example.com","value":".","priority":0}`, string(body))
}

func TestRecordUpdate_SendsOnlyWhatIsSet(t *testing.T) {
	tests := []struct {
		name     string
		update   models.RecordUpdate
		expected string
	}{
		{
			name:     "a new TTL",
			update:   models.RecordUpdate{TTL: ptr(600)},
			expected: `{"ttl":600}`,
		},
		{
			name:     "nothing set",
			update:   models.RecordUpdate{},
			expected: `{}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body, err := json.Marshal(tt.update)

			require.NoError(t, err)
			assert.JSONEq(t, tt.expected, string(body))
		})
	}
}
