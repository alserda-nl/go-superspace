package normalize_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/alserda-nl/go-superspace/normalize"
)

func TestValue(t *testing.T) {
	tests := []struct {
		name       string
		recordType models.RecordType
		value      string
		expected   string
	}{
		{
			name:       "CNAME loses its dot",
			recordType: models.TypeCNAME,
			value:      "target.example.org.",
			expected:   "target.example.org",
		},
		{
			name:       "MX loses its dot",
			recordType: models.TypeMX,
			value:      "mail.example.org.",
			expected:   "mail.example.org",
		},
		{
			name:       "NS loses its dot",
			recordType: models.TypeNS,
			value:      "ns1.example.org.",
			expected:   "ns1.example.org",
		},
		{
			name:       "SRV loses its dot",
			recordType: models.TypeSRV,
			value:      "sip.example.org.",
			expected:   "sip.example.org",
		},
		{
			name:       "value of only a dot stays",
			recordType: models.TypeMX,
			value:      ".",
			expected:   ".",
		},
		{
			name:       "SRV value of only a dot stays",
			recordType: models.TypeSRV,
			value:      ".",
			expected:   ".",
		},
		{
			name:       "host name keeps its capitals",
			recordType: models.TypeCNAME,
			value:      "Target.example.org.",
			expected:   "Target.example.org",
		},
		{
			name:       "value of two dots stays",
			recordType: models.TypeMX,
			value:      "..",
			expected:   "..",
		},
		{
			name:       "host name with two dots at the end stays",
			recordType: models.TypeCNAME,
			value:      "a.example.org..",
			expected:   "a.example.org..",
		},
		{
			name:       "TXT keeps its dot",
			recordType: models.TypeTXT,
			value:      "v=spf1 -all.",
			expected:   "v=spf1 -all.",
		},
		{
			name:       "A stays",
			recordType: models.TypeA,
			value:      "192.0.2.1",
			expected:   "192.0.2.1",
		},
		{
			name:       "SVCB stays",
			recordType: models.TypeSVCB,
			value:      `1 svc.example.org. alpn="h2"`,
			expected:   `1 svc.example.org. alpn="h2"`,
		},
		{
			name:       "SVCB target gets its dot",
			recordType: models.TypeSVCB,
			value:      `1 svc.example.org alpn="h2"`,
			expected:   `1 svc.example.org. alpn="h2"`,
		},
		{
			name:       "HTTPS target gets its dot",
			recordType: models.TypeHTTPS,
			value:      `1 svc.example.org`,
			expected:   `1 svc.example.org.`,
		},
		{
			name:       "target without a number gets its dot",
			recordType: models.TypeSVCB,
			value:      `svc.example.org alpn=h2`,
			expected:   `svc.example.org. alpn=h2`,
		},
		{
			name:       "the spaces of an SVCB value stay",
			recordType: models.TypeSVCB,
			value:      `1  Svc.Example.ORG  alpn=h2`,
			expected:   `1  Svc.Example.ORG.  alpn=h2`,
		},
		{
			name:       "the target of the record's own name stays",
			recordType: models.TypeHTTPS,
			value:      `1 . alpn="h2"`,
			expected:   `1 . alpn="h2"`,
		},
		{
			name:       "SVCB number without a target stays",
			recordType: models.TypeSVCB,
			value:      `1`,
			expected:   `1`,
		},
		{
			name:       "SVCB target before a tab and parameters",
			recordType: models.TypeSVCB,
			value:      "1 svc.example.org\talpn=h2",
			expected:   "1 svc.example.org.\talpn=h2",
		},
		{
			name:       "SVCB target of a dot before a tab",
			recordType: models.TypeSVCB,
			value:      "1 .\talpn=h2",
			expected:   "1 .\talpn=h2",
		},
		{
			name:       "SVCB target before a line break",
			recordType: models.TypeSVCB,
			value:      "1 svc.example.org\n",
			expected:   "1 svc.example.org.\n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := normalize.Value(test.recordType, test.value)

			assert.Equal(t, test.expected, actual)
		})
	}
}

func TestSameValue(t *testing.T) {
	tests := []struct {
		name       string
		recordType models.RecordType
		a          string
		b          string
		expected   bool
	}{
		{
			name:       "AAAA in long and short form",
			recordType: models.TypeAAAA,
			a:          "2001:db8::1",
			b:          "2001:0DB8:0000:0000:0000:0000:0000:0001",
			expected:   true,
		},
		{
			name:       "two AAAA addresses",
			recordType: models.TypeAAAA,
			a:          "2001:db8::1",
			b:          "2001:db8::2",
			expected:   false,
		},
		{
			name:       "AAAA that is no address on both sides",
			recordType: models.TypeAAAA,
			a:          "not-an-address",
			b:          "not-an-address",
			expected:   true,
		},
		{
			name:       "two host names",
			recordType: models.TypeCNAME,
			a:          "a.example.org",
			b:          "b.example.org",
			expected:   false,
		},
		{
			name:       "MX of two dots and of one",
			recordType: models.TypeMX,
			a:          "..",
			b:          ".",
			expected:   false,
		},
		{
			name:       "TLSA with a field less",
			recordType: models.TypeTLSA,
			a:          "3 1 1 abcdef",
			b:          "3 1 1",
			expected:   false,
		},
		{
			name:       "TLSA with two fields joined",
			recordType: models.TypeTLSA,
			a:          "3 1 1 abcdef",
			b:          "31 1 abcdef",
			expected:   false,
		},
		{
			name:       "HTTPS parameter in other capitals",
			recordType: models.TypeHTTPS,
			a:          `1 . alpn="h2"`,
			b:          `1 . alpn="H2"`,
			expected:   false,
		},
		{
			name:       "SVCB parameter in other capitals",
			recordType: models.TypeSVCB,
			a:          `1 svc.example.org. alpn="h2"`,
			b:          `1 svc.example.org. alpn="H2"`,
			expected:   false,
		},
		{
			name:       "TXT with and without a dot at the end",
			recordType: models.TypeTXT,
			a:          "a.",
			b:          "a",
			expected:   false,
		},
		{
			name:       "CNAME with capitals and a dot",
			recordType: models.TypeCNAME,
			a:          "Target.example.org.",
			b:          "target.example.org",
			expected:   true,
		},
		{
			name:       "null MX",
			recordType: models.TypeMX,
			a:          ".",
			b:          ".",
			expected:   true,
		},
		{
			name:       "TLSA with other spaces and capitals",
			recordType: models.TypeTLSA,
			a:          "3 1 1 ABCDEF",
			b:          "3  1 1 abcdef",
			expected:   true,
		},
		{
			name:       "A with a leading zero",
			recordType: models.TypeA,
			a:          "192.0.2.1",
			b:          "192.0.2.01",
			expected:   false,
		},
		{
			name:       "TXT with capitals",
			recordType: models.TypeTXT,
			a:          "a",
			b:          "A",
			expected:   false,
		},
		{
			name:       "null MX and empty value",
			recordType: models.TypeMX,
			a:          ".",
			b:          "",
			expected:   false,
		},
		{
			name:       "TLSA with another field",
			recordType: models.TypeTLSA,
			a:          "3 1 1 abcdef",
			b:          "3 1 2 abcdef",
			expected:   false,
		},
		{
			name:       "CAA with capitals",
			recordType: models.TypeCAA,
			a:          "letsencrypt.org",
			b:          "LetsEncrypt.org",
			expected:   false,
		},
		{
			name:       "SVCB with another parameter",
			recordType: models.TypeSVCB,
			a:          `1 . alpn="h2"`,
			b:          `1 . alpn="h3"`,
			expected:   false,
		},
		{
			name:       "HTTPS with another parameter",
			recordType: models.TypeHTTPS,
			a:          `1 . alpn="h2"`,
			b:          `1 . alpn="h3"`,
			expected:   false,
		},
		{
			name:       "AAAA that does not parse",
			recordType: models.TypeAAAA,
			a:          "not-an-address",
			b:          "2001:db8::1",
			expected:   false,
		},
		{
			name:       "SVCB target with and without its dot",
			recordType: models.TypeSVCB,
			a:          `1 svc.example.org alpn="h2"`,
			b:          `1 svc.example.org. alpn="h2"`,
			expected:   true,
		},
		{
			name:       "HTTPS target in other capitals",
			recordType: models.TypeHTTPS,
			a:          `1 Svc.Example.ORG alpn="h2"`,
			b:          `1 svc.example.org. alpn="h2"`,
			expected:   true,
		},
		{
			name:       "the record's own name as target",
			recordType: models.TypeSVCB,
			a:          `1 . alpn="h2"`,
			b:          `1 . alpn="h2"`,
			expected:   true,
		},
		{
			name:       "another SVCB target",
			recordType: models.TypeSVCB,
			a:          `1 svc.example.org.`,
			b:          `1 other.example.org.`,
			expected:   false,
		},
		{
			name:       "another number in front",
			recordType: models.TypeHTTPS,
			a:          `1 . alpn="h2"`,
			b:          `2 . alpn="h2"`,
			expected:   false,
		},
		{
			name:       "a value without its number",
			recordType: models.TypeHTTPS,
			a:          `. alpn="h2"`,
			b:          `1 . alpn="h2"`,
			expected:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := normalize.SameValue(test.recordType, test.a, test.b)

			assert.Equal(t, test.expected, actual)
		})
	}
}
