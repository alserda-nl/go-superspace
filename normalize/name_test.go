package normalize_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/normalize"
)

func TestName(t *testing.T) {
	for in, want := range map[string]string{
		"WWW.example.com.":      "www",
		"www.example.com":       "www",
		"www":                   "www",
		"@":                     "example.com",
		"":                      "example.com",
		"example.com.":          "example.com",
		"EXAMPLE.com":           "example.com",
		"*.app":                 "*.app",
		"_dmarc":                "_dmarc",
		"other.example.org":     "other.example.org",
		"notexample.com":        "notexample.com",
		strings.Repeat("a", 63): strings.Repeat("a", 63),
	} {
		got, err := normalize.Name("example.com", in)

		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
}

func TestName_Refuses(t *testing.T) {
	for _, in := range []string{"a b", "a..b", ".", ".example.com", strings.Repeat("a", 64), "other.example.org.", "notexample.com.", "www.", "a\tb", "a\nb", "example.com.example.com"} {
		_, err := normalize.Name("example.com", in)

		assert.Error(t, err, in)
	}
}

func TestName_TheZoneInAnySpelling(t *testing.T) {
	tests := []struct {
		name       string
		zone       string
		recordName string
		expected   string
	}{
		{
			name:       "capitals and a dot after the zone",
			zone:       "Example.COM.",
			recordName: "www.example.com",
			expected:   "www",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual, err := normalize.Name(test.zone, test.recordName)

			require.NoError(t, err)
			assert.Equal(t, test.expected, actual)
		})
	}
}

func TestSameName(t *testing.T) {
	tests := []struct {
		name     string
		a        string
		b        string
		expected bool
	}{
		{
			name:     "capitals",
			a:        "WWW",
			b:        "www",
			expected: true,
		},
		{
			name:     "full name with a dot and relative name",
			a:        "www.example.com.",
			b:        "www",
			expected: true,
		},
		{
			name:     "at sign and empty name",
			a:        "@",
			b:        "",
			expected: true,
		},
		{
			name:     "zone with and without a dot",
			a:        "example.com.",
			b:        "example.com",
			expected: true,
		},
		{
			name:     "relative name with a dot",
			a:        "www.",
			b:        "www",
			expected: true,
		},
		{
			name:     "another name",
			a:        "www",
			b:        "www2",
			expected: false,
		},
		{
			name:     "name in another zone",
			a:        "www.example.org",
			b:        "www",
			expected: false,
		},
		{
			name:     "name that ends in the zone's letters",
			a:        "notexample.com",
			b:        "not",
			expected: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := normalize.SameName("example.com", test.a, test.b)

			assert.Equal(t, test.expected, actual)
		})
	}
}

func TestFQDN(t *testing.T) {
	tests := []struct {
		name       string
		recordName string
		expected   string
	}{
		{
			name:       "relative name",
			recordName: "www",
			expected:   "www.example.com",
		},
		{
			name:       "root",
			recordName: "@",
			expected:   "example.com",
		},
		{
			name:       "full name with capitals and a dot",
			recordName: "WWW.example.com.",
			expected:   "www.example.com",
		},
		{
			name:       "relative name with a dot",
			recordName: "www.",
			expected:   "www.example.com",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := normalize.FQDN("example.com", test.recordName)

			assert.Equal(t, test.expected, actual)
		})
	}
}
