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
	for _, in := range []string{"a b", "a..b", ".", ".example.com", strings.Repeat("a", 64), "other.example.org.", "notexample.com.", "www.", "a\tb", "a\nb", "a\rb", "a\u00a0b", "m\u00fcnchen", "\u212Aube", "www..example.com", "example.com.example.com", "www.example.com.example.com", "www.example.com.example.com.", "@.example.com"} {
		_, err := normalize.Name("example.com", in)

		assert.Error(t, err, in)
	}

	_, err := normalize.Name("", "www")

	assert.ErrorContains(t, err, `name "www" has no zone to go in: the zone's name is empty`)
}

func TestName_SaysWhatIsWrong(t *testing.T) {
	tests := []struct {
		name       string
		recordName string
		expected   string
	}{
		{
			name:       "a dot at the end outside the zone",
			recordName: "other.example.org.",
			expected:   `reads as a full name outside zone "example.com"`,
		},
		{
			name:       "the zone's name twice",
			recordName: "www.example.com.example.com",
			expected:   "holds the zone's name twice",
		},
		{
			name:       "an at sign before the zone's name",
			recordName: "@.example.com",
			expected:   `puts "@" before the zone's name`,
		},
		{
			name:       "a letter outside ASCII",
			recordName: "m\u00fcnchen",
			expected:   "xn--",
		},
		{
			name:       "white space",
			recordName: "a b",
			expected:   "holds white space",
		},
		{
			name:       "a no-break space",
			recordName: "a\u00a0b",
			expected:   "holds white space",
		},
		{
			name:       "an empty label",
			recordName: "a..b",
			expected:   "holds an empty label",
		},
		{
			name:       "an empty label before the zone's name",
			recordName: "www..example.com",
			expected:   "holds an empty label",
		},
		{
			name:       "only a dot",
			recordName: ".",
			expected:   "holds an empty label",
		},
		{
			name:       "a label of 64 characters",
			recordName: strings.Repeat("a", 64),
			expected:   "holds a label over 63 characters",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := normalize.Name("example.com", test.recordName)

			assert.ErrorContains(t, err, test.expected)
		})
	}
}

func TestName_RefusesALetterThatLowersToTheZone(t *testing.T) {
	_, err := normalize.Name("kube.example", "\u212Aube.example")

	assert.Error(t, err)
}

func TestZone_InAnySpelling(t *testing.T) {
	const zone = "Example.COM."

	name, err := normalize.Name(zone, "www.example.com")

	require.NoError(t, err)
	assert.Equal(t, "www", name)
	assert.True(t, normalize.SameName(zone, "www.example.com", "www"))
	assert.Equal(t, "www.example.com", normalize.FQDN(zone, "www"))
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
			name:     "two dots at the end",
			a:        "www..",
			b:        "www",
			expected: false,
		},
		{
			name:     "the zone's name under the zone and the root",
			a:        "example.com.example.com",
			b:        "@",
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
