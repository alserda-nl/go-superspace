package normalize_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/alserda-nl/go-superspace/normalize"
)

func TestSameRecord(t *testing.T) {
	a := func(name string, ttl int) models.Record {
		return models.Record{
			Type:  models.TypeA,
			Name:  name,
			Value: "192.0.2.1",
			TTL:   ttl,
		}
	}
	aaaa := models.Record{
		Type:  models.TypeAAAA,
		Name:  "www",
		Value: "192.0.2.1",
		TTL:   300,
	}
	https := func(priority *int) models.Record {
		return models.Record{
			Type:     models.TypeHTTPS,
			Name:     "www",
			Value:    `1 . alpn="h2"`,
			Priority: priority,
		}
	}
	mx := func(priority *int) models.Record {
		return models.Record{
			Type:     models.TypeMX,
			Name:     "www",
			Value:    "mail.example.org",
			Priority: priority,
		}
	}
	srv := func(priority, weight, port int) models.Record {
		return models.Record{
			Type:     models.TypeSRV,
			Name:     "_sip._tcp",
			Value:    "sip.example.org",
			Priority: new(priority),
			Weight:   new(weight),
			Port:     new(port),
		}
	}
	caa := func(flags int, tag string) models.Record {
		return models.Record{
			Type:  models.TypeCAA,
			Name:  "www",
			Value: "letsencrypt.org",
			Flags: new(flags),
			Tag:   new(tag),
		}
	}

	tests := []struct {
		name     string
		a        models.Record
		b        models.Record
		expected bool
	}{
		{
			name:     "name in another spelling",
			a:        a("WWW", 300),
			b:        a("www", 300),
			expected: true,
		},
		{
			name:     "another TTL",
			a:        a("www", 300),
			b:        a("www", 600),
			expected: true,
		},
		{
			name:     "HTTPS priority unset and 1",
			a:        https(nil),
			b:        https(new(1)),
			expected: true,
		},
		{
			name:     "another name",
			a:        a("www", 300),
			b:        a("www2", 300),
			expected: false,
		},
		{
			name:     "CAA issue and issuewild",
			a:        caa(0, "issue"),
			b:        caa(0, "issuewild"),
			expected: false,
		},
		{
			name:     "CAA flags",
			a:        caa(0, "issue"),
			b:        caa(128, "issue"),
			expected: false,
		},
		{
			name:     "SRV port",
			a:        srv(10, 5, 5060),
			b:        srv(10, 5, 5061),
			expected: false,
		},
		{
			name:     "SRV weight",
			a:        srv(10, 5, 5060),
			b:        srv(10, 10, 5060),
			expected: false,
		},
		{
			name:     "SRV priority",
			a:        srv(10, 5, 5060),
			b:        srv(20, 5, 5060),
			expected: false,
		},
		{
			name:     "MX priority",
			a:        mx(new(10)),
			b:        mx(new(20)),
			expected: false,
		},
		{
			name:     "MX priority unset and 0",
			a:        mx(nil),
			b:        mx(new(0)),
			expected: false,
		},
		{
			name:     "A and AAAA",
			a:        a("www", 300),
			b:        aaaa,
			expected: false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := normalize.SameRecord("example.com", test.a, test.b)

			assert.Equal(t, test.expected, actual)
		})
	}
}
