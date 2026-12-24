package models_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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

func TestRecordType_EveryNumberHasItsName(t *testing.T) {
	names := []string{
		"A", "AAAA", "CNAME", "TXT", "MX", "Redirect", "Flatten", "PullZone",
		"SRV", "CAA", "PTR", "Script", "NS", "SVCB", "HTTPS", "TLSA",
	}

	for i, name := range names {
		assert.Equal(t, name, models.RecordType(i).String())
	}

	assert.Equal(t, "16", models.RecordType(16).String())
}

func TestCreatableTypes(t *testing.T) {
	expected := []models.RecordType{
		models.TypeA, models.TypeAAAA, models.TypeCNAME, models.TypeTXT, models.TypeMX, models.TypeSRV,
		models.TypeCAA, models.TypeNS, models.TypeSVCB, models.TypeHTTPS, models.TypeTLSA,
	}
	changed := models.CreatableTypes()
	require.NotEmpty(t, changed)
	changed[0] = models.TypePTR

	actual := models.CreatableTypes()

	assert.Equal(t, expected, actual)

	for number := range models.RecordType(17) {
		assert.Equal(t, slices.Contains(expected, number), number.Creatable(), number.String())
	}
}

func TestRecord_OwnFields(t *testing.T) {
	everyField := func(recordType models.RecordType) models.Record {
		return models.Record{
			Type:     recordType,
			Name:     "www",
			Value:    "192.0.2.1",
			Priority: new(1),
			Weight:   new(2),
			Port:     new(3),
			Flags:    new(4),
			Tag:      new("issue"),
		}
	}
	bare := func(recordType models.RecordType) models.Record {
		return models.Record{
			Type:  recordType,
			Name:  "www",
			Value: "192.0.2.1",
		}
	}
	mx := bare(models.TypeMX)
	mx.Priority = new(1)
	srv := bare(models.TypeSRV)
	srv.Priority, srv.Weight, srv.Port = new(1), new(2), new(3)
	caa := bare(models.TypeCAA)
	caa.Flags, caa.Tag = new(4), new("issue")

	tests := []struct {
		name     string
		record   models.Record
		expected models.Record
	}{
		{
			name:     "an MX keeps its priority",
			record:   everyField(models.TypeMX),
			expected: mx,
		},
		{
			name:     "an SRV keeps its priority, weight and port",
			record:   everyField(models.TypeSRV),
			expected: srv,
		},
		{
			name:     "a CAA keeps its flags and tag",
			record:   everyField(models.TypeCAA),
			expected: caa,
		},
		{
			name:     "an SVCB with a priority",
			record:   everyField(models.TypeSVCB),
			expected: bare(models.TypeSVCB),
		},
		{
			name:     "an A with every field set",
			record:   everyField(models.TypeA),
			expected: bare(models.TypeA),
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			actual := testCase.record.OwnFields()

			assert.Equal(t, testCase.expected, actual)
		})
	}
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
		Priority: new(0),
	}

	body, err := json.Marshal(create)

	require.NoError(t, err)
	assert.JSONEq(t, `{"record_type":4,"name":"example.com","value":".","priority":0}`, string(body))
}

func TestRecordCreate_SendsEachFieldUnderItsName(t *testing.T) {
	create := models.RecordCreate{
		Type:     models.TypeSRV,
		Name:     "_sip._tcp",
		Value:    "sip.example.org",
		TTL:      300,
		Priority: new(1),
		Weight:   new(2),
		Port:     new(3),
		Flags:    new(4),
		Tag:      new("issue"),
	}

	body, err := json.Marshal(create)

	require.NoError(t, err)
	assert.JSONEq(t, `{"record_type":8,"name":"_sip._tcp","value":"sip.example.org","ttl":300,
		"priority":1,"weight":2,"port":3,"flags":4,"record_tag":"issue"}`, string(body))
}

func TestRecordUpdate_SendsEachFieldUnderItsName(t *testing.T) {
	tests := []struct {
		name     string
		update   models.RecordUpdate
		expected string
	}{
		{
			name: "every field set",
			update: models.RecordUpdate{
				Value:    new("sip.example.org"),
				TTL:      new(600),
				Priority: new(1),
				Weight:   new(2),
				Port:     new(3),
				Flags:    new(4),
				Tag:      new("issue"),
			},
			expected: `{"value":"sip.example.org","ttl":600,"priority":1,"weight":2,"port":3,"flags":4,"record_tag":"issue"}`,
		},
		{
			name:     "no field set",
			update:   models.RecordUpdate{},
			expected: `{}`,
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			body, err := json.Marshal(testCase.update)

			require.NoError(t, err)
			assert.JSONEq(t, testCase.expected, string(body))
		})
	}
}
