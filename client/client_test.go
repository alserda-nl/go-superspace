package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/fakesuperspace"
	"github.com/alserda-nl/go-superspace/models"
)

// newServerClient makes a client whose endpoint is a server that answers with handler.
func newServerClient(t *testing.T, handler http.HandlerFunc, opts ...Option) *Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	client, err := New(testKey, append([]Option{WithEndpoint(server.URL + "/api")}, opts...)...)
	require.NoError(t, err)

	return client
}

func TestNew_RefusesAnEmptyKey(t *testing.T) {
	client, err := New("")

	assert.ErrorIs(t, err, ErrInvalidConfig)
	assert.Nil(t, client)
}

func TestNew_RefusesAnUnencryptedEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		expected error
	}{
		{
			name:     "http to another machine",
			endpoint: "http://example.com/api",
			expected: ErrInvalidConfig,
		},
		{
			name:     "http to this machine",
			endpoint: "http://127.0.0.1:1/api",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := New(testKey, WithEndpoint(testCase.endpoint))

			assert.ErrorIs(t, err, testCase.expected)
		})
	}
}

func TestNew_TheKeyDoesNotPrint(t *testing.T) {
	var output bytes.Buffer
	client, err := New(testKey)
	require.NoError(t, err)

	slog.New(slog.NewTextHandler(&output, nil)).Info("client", "client", client, "key", apiKey(testKey))
	slog.New(slog.NewJSONHandler(&output, nil)).Info("client", "client", client, "key", apiKey(testKey))
	encoded, err := json.Marshal(apiKey(testKey))
	require.NoError(t, err)
	printed := fmt.Sprintf("%+v %#v %v %s %d %x", client, client, apiKey(testKey), apiKey(testKey), apiKey(testKey), apiKey(testKey))

	assert.NotContains(t, printed+output.String()+string(encoded), testKey)
	assert.Contains(t, output.String(), hidden)
}

func TestCall_AKeyThatCannotBeSentIsNotInTheError(t *testing.T) {
	fake := fakesuperspace.New(t)
	client, err := New(testKey+"\n", WithEndpoint(fake.URL+"/api"))
	require.NoError(t, err)

	_, err = client.Zones.List(t.Context())

	require.Error(t, err)
	assert.NotContains(t, err.Error(), testKey)
}

func TestCall_SendsTheKeyAsABearerToken(t *testing.T) {
	var sent string
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"dns_zones":[]}`)
	})

	_, err := client.Zones.List(t.Context())

	require.NoError(t, err)
	assert.Equal(t, "Bearer "+testKey, sent)
}

func TestCall_ARedirectElsewhereDoesNotCarryTheKey(t *testing.T) {
	t.Run("to another host", func(t *testing.T) {
		var sent []string
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sent = append(sent, r.Header.Get("Authorization"))
			_, _ = io.WriteString(w, `{"dns_zones":[]}`)
		}))
		t.Cleanup(other.Close)
		client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+"/api/dns_zones", http.StatusFound)
		})

		_, err := client.Zones.List(t.Context())

		require.NoError(t, err)
		assert.Equal(t, []string{""}, sent)
	})

	t.Run("from https to http", func(t *testing.T) {
		next := &recordingTransport{responses: []*http.Response{
			stubResponse(http.StatusFound, http.Header{"Location": {"http://api.example.com/api/dns_zones"}}, ""),
			stubResponse(http.StatusOK, nil, `{"dns_zones":[]}`),
		}}
		client, err := New(testKey, WithEndpoint("https://api.example.com/api"), WithHTTPClient(&http.Client{Transport: next}))
		require.NoError(t, err)

		_, err = client.Zones.List(t.Context())

		require.NoError(t, err)
		require.Len(t, next.requests, 2)
		assert.Equal(t, "Bearer "+testKey, next.requests[0].Header.Get("Authorization"))
		assert.Empty(t, next.requests[1].Header.Get("Authorization"))
	})
}

func TestCall_AnAnswerThatIsNotJSON(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html>maintenance</html>")
	})

	_, err := client.Zones.Get(t.Context(), "z")

	assert.ErrorContains(t, err, "<html>maintenance</html>")
}

func TestCall_A200WithoutItsObject(t *testing.T) {
	cases := []struct {
		name     string
		answer   string
		call     func(t *testing.T, client *Client) error
		expected string
	}{
		{
			name:   "a zone read",
			answer: `{"zone":{}}`,
			call: func(t *testing.T, client *Client) error {
				_, err := client.Zones.Get(t.Context(), "z")
				return err
			},
			expected: "superspace: GET /api/dns_zones/z: the answer holds no dns_zone",
		},
		{
			name:   "the list of zones",
			answer: `{}`,
			call: func(t *testing.T, client *Client) error {
				_, err := client.Zones.List(t.Context())
				return err
			},
			expected: "superspace: GET /api/dns_zones: the answer holds no dns_zones",
		},
		{
			name:   "a create",
			answer: `{}`,
			call: func(t *testing.T, client *Client) error {
				_, err := client.Records.Create(t.Context(), "z", models.RecordCreate{})
				return err
			},
			expected: "superspace: POST /api/dns_zones/z/records: the answer holds no dns_record",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, testCase.answer)
			})

			err := testCase.call(t, client)

			assert.EqualError(t, err, testCase.expected)
		})
	}
}

func TestCall_AnEmptyIDSendsNothing(t *testing.T) {
	requests := 0
	client := newServerClient(t, func(http.ResponseWriter, *http.Request) {
		requests++
	})

	err := client.Records.Delete(t.Context(), "z", "")

	assert.ErrorIs(t, err, ErrInvalidArgument)
	assert.Zero(t, requests)
}

func TestRecordsUpdate_SendsOnlyWhatIsSet(t *testing.T) {
	var body []byte
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	})
	ttl := 600

	err := client.Records.Update(t.Context(), "z", "r", models.RecordUpdate{TTL: &ttl})

	require.NoError(t, err)
	assert.JSONEq(t, `{"dns_record":{"ttl":600}}`, string(body))
}
