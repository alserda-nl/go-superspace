package client

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newServerClient makes a client whose endpoint is a server that answers with handler.
func newServerClient(t *testing.T, handler http.HandlerFunc, opts ...Option) *Client {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	endpoint, err := url.JoinPath(server.URL, "api")
	require.NoError(t, err)
	client, err := New(testKey, append([]Option{WithEndpoint(endpoint)}, opts...)...)
	require.NoError(t, err)

	return client
}

// newStubbedClient makes a client for https://api.example.com/api whose requests go to next.
func newStubbedClient(t *testing.T, next http.RoundTripper, opts ...Option) *Client {
	t.Helper()

	opts = append([]Option{WithEndpoint("https://api.example.com/api"), WithHTTPClient(&http.Client{Transport: next})}, opts...)
	client, err := New(testKey, opts...)
	require.NoError(t, err)

	return client
}

func TestNew_RefusesWhatItCannotUse(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		opts     []Option
		expected string
	}{
		{
			name:     "an empty key",
			key:      "",
			expected: "the API key is empty",
		},
		{
			name:     "a key with a line break at its end",
			key:      fmt.Sprintf("%s\n", testKey),
			expected: "the API key holds white space or a control character",
		},
		{
			name:     "a key with a control character that is no white space",
			key:      fmt.Sprintf("%s\x00", testKey),
			expected: "the API key holds white space or a control character",
		},
		{
			name:     "a key with a space in it",
			key:      fmt.Sprintf("%s %s", testKey, testKey),
			expected: "the API key holds white space or a control character",
		},
		{
			name:     "a nil HTTP client",
			key:      testKey,
			opts:     []Option{WithHTTPClient(nil)},
			expected: "the HTTP client cannot be nil",
		},
		{
			name:     "a negative number of retries",
			key:      testKey,
			opts:     []Option{WithMaxRetries(-1)},
			expected: "the number of retries is -1, it cannot be negative",
		},
		{
			name:     "a negative retry wait",
			key:      testKey,
			opts:     []Option{WithRetryWait(-time.Second)},
			expected: "the retry wait is -1s, it cannot be negative",
		},
		{
			name:     "a negative rate limit timeout",
			key:      testKey,
			opts:     []Option{WithRateLimitTimeout(-time.Minute)},
			expected: "the rate limit timeout is -1m0s, it cannot be negative",
		},
		{
			name:     "http to another machine",
			key:      testKey,
			opts:     []Option{WithEndpoint("http://example.com/api")},
			expected: `the endpoint "http://example.com/api" would send the key unencrypted`,
		},
		{
			name:     "an endpoint with a user and a password",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://user:hunter2@example.com/api")},
			expected: `the endpoint "https://example.com/api" holds a user or password`,
		},
		{
			name:     "an endpoint with a user alone",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://hunter2@example.com/api")},
			expected: `the endpoint "https://example.com/api" holds a user or password`,
		},
		{
			name:     "an endpoint with a question mark at its end",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://example.com/api/?")},
			expected: `the endpoint "https://example.com/api/" was given with a query or a fragment; leave it out`,
		},
		{
			name:     "an endpoint with a fragment",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://example.com/api#hunter2")},
			expected: `the endpoint "https://example.com/api" was given with a query or a fragment; leave it out`,
		},
		{
			name:     "an endpoint with a port and no host",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://:443/api")},
			expected: `the endpoint "https://:443/api" needs https:// and a host`,
		},
		{
			name:     "an endpoint with a query",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://example.com/api?token=hunter2")},
			expected: `the endpoint "https://example.com/api" was given with a query or a fragment; leave it out`,
		},
		{
			name:     "an endpoint of another scheme",
			key:      testKey,
			opts:     []Option{WithEndpoint("ftp://example.com/api")},
			expected: `the endpoint "ftp://example.com/api" needs https:// and a host, as in https://control.superspace.nl/api`,
		},
		{
			name:     "an endpoint without a scheme",
			key:      testKey,
			opts:     []Option{WithEndpoint("example.com/api")},
			expected: `the endpoint "example.com/api" needs https:// and a host, as in https://control.superspace.nl/api`,
		},
		{
			name:     "an endpoint without a host",
			key:      testKey,
			opts:     []Option{WithEndpoint("https:///api")},
			expected: `the endpoint "https:///api" needs https:// and a host, as in https://control.superspace.nl/api`,
		},
		{
			name:     "an endpoint with an empty port, which Go would send to without the key",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://example.com:/api")},
			expected: `the endpoint "https://example.com:/api" has a colon without a port`,
		},
		{
			name:     "an endpoint that is no address",
			key:      testKey,
			opts:     []Option{WithEndpoint("https://user:hunter2/x@example.com/api")},
			expected: "the endpoint is not an address",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client, err := New(testCase.key, testCase.opts...)

			assert.Nil(t, client)
			require.ErrorIs(t, err, ErrInvalidConfig)
			assert.ErrorContains(t, err, testCase.expected)
			assert.NotContains(t, err.Error(), testKey)
			assert.NotContains(t, err.Error(), "hunter2")
		})
	}
}

func TestNew_TakesAnEndpoint(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		expected string
	}{
		{
			name:     "http to a loopback address",
			endpoint: "http://127.0.0.1:1/api",
			expected: "http://127.0.0.1:1/api",
		},
		{
			name:     "http to localhost",
			endpoint: "http://localhost:1/api",
			expected: "http://localhost:1/api",
		},
		{
			name:     "http to localhost in capitals",
			endpoint: "http://LOCALHOST:1/api",
			expected: "http://LOCALHOST:1/api",
		},
		{
			name:     "with slashes at its end",
			endpoint: "https://example.com/api//",
			expected: "https://example.com/api",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client, err := New(testKey, WithEndpoint(testCase.endpoint))

			require.NoError(t, err)
			assert.Equal(t, testCase.expected, client.endpoint.String())
		})
	}
}

func TestWithHTTPClient_SendsThroughACopy(t *testing.T) {
	next := &recordingTransport{}
	given := &http.Client{
		Transport: next,
		Timeout:   time.Minute,
	}

	client, err := New(testKey, WithHTTPClient(given))

	require.NoError(t, err)
	assert.Same(t, next, given.Transport, "the caller's client keeps its transport")
	assert.Nil(t, given.CheckRedirect, "the caller's client gets no redirect check")
	assert.Equal(t, time.Minute, client.httpClient.Timeout)
}

func TestNew_ChecksASilentHTTP2ConnectionOnItsOwnTransport(t *testing.T) {
	client, err := New(testKey)
	require.NoError(t, err)

	actual, ok := retriesOf(t, client).next.(*http.Transport)

	require.True(t, ok)
	assert.NotSame(t, http.DefaultTransport, actual, "Go's own transport stays as it is")
	assert.NotNil(t, actual.Proxy, "the proxy of the environment still counts")
	require.NotNil(t, actual.HTTP2)
	assert.Equal(t, 15*time.Second, actual.HTTP2.SendPingTimeout)
}

func TestPinging_KeepsWhatATransportHasSet(t *testing.T) {
	given := &http.Transport{HTTP2: &http.HTTP2Config{
		SendPingTimeout: 5 * time.Second,
		PingTimeout:     3 * time.Second,
	}}

	actual, ok := pinging(given).(*http.Transport)

	require.True(t, ok)
	assert.Equal(t, 5*time.Second, actual.HTTP2.SendPingTimeout)
	assert.Equal(t, 3*time.Second, actual.HTTP2.PingTimeout)
	assert.NotSame(t, given.HTTP2, actual.HTTP2, "the given transport's settings stay its own")
}

func TestPinging_LeavesATransportOfAnotherKindAsItIs(t *testing.T) {
	given := &recordingTransport{}

	assert.Same(t, given, pinging(given))
}

func TestNew_TheKeyDoesNotPrint(t *testing.T) {
	var output bytes.Buffer
	client, err := New(testKey)
	require.NoError(t, err)
	// The key transport is where the key is kept.
	transport := client.httpClient.Transport

	slog.New(slog.NewTextHandler(&output, nil)).Info("client", "client", client, "transport", transport, "key", keyOf(testKey))
	slog.New(slog.NewJSONHandler(&output, nil)).Info("client", "client", client, "transport", transport, "key", keyOf(testKey))
	encoded, err := json.Marshal(keyOf(testKey))
	require.NoError(t, err)
	printed := fmt.Sprintf("%+v %#v %v %+v %#v %#v", client, client, transport, transport, transport, client.httpClient) +
		fmt.Sprintf("%v %s %d %x %#v", keyOf(testKey), keyOf(testKey), keyOf(testKey), keyOf(testKey), keyOf(testKey))

	assert.NotContains(t, printed+output.String()+string(encoded), testKey)
	assert.Equal(t, 2, strings.Count(output.String(), hidden), "slog shows the stand-in, as text and as JSON")
	assert.Equal(t, hidden, fmt.Sprint(keyOf(testKey)))
	assert.JSONEq(t, fmt.Sprintf("%q", hidden), string(encoded))
}

func TestKeyTransport_SendsACopyWithTheKeyToTheEndpointOnly(t *testing.T) {
	cases := []struct {
		name     string
		address  string
		expected string
	}{
		{
			name:     "the endpoint, its host in other capitals",
			address:  "https://API.example.com/api/dns_zones",
			expected: fmt.Sprintf("Bearer %s", testKey),
		},
		{
			name:    "another host",
			address: "https://other.example.com/api/dns_zones",
		},
		{
			name:    "another scheme",
			address: "http://api.example.com/api/dns_zones",
		},
		{
			name:    "another port",
			address: "https://api.example.com:8443/api/dns_zones",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			next := &recordingTransport{responses: []*http.Response{stubResponse(http.StatusOK, nil, "")}}
			endpoint, err := url.Parse("https://api.example.com/api")
			require.NoError(t, err)
			transport := &keyTransport{
				next:     next,
				endpoint: endpoint,
				key:      keyOf(testKey),
			}
			request, err := http.NewRequest(http.MethodGet, testCase.address, nil)
			require.NoError(t, err)

			_, err = transport.RoundTrip(request)

			require.NoError(t, err)
			assert.Empty(t, request.Header.Get("Authorization"), "the caller's own request")
			assert.Equal(t, testCase.expected, next.requests[0].Header.Get("Authorization"))
		})
	}
}

func TestCall_SendsTheKeyAsABearerToken(t *testing.T) {
	var sent string
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"dns_zones":[]}`)
	})

	_, err := client.Zones.List(t.Context())

	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("Bearer %s", testKey), sent)
}

func TestCall_SendsTheHeadersOfJSON(t *testing.T) {
	var headers []http.Header
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		headers = append(headers, r.Header.Clone())
		_, _ = io.WriteString(w, `{"dns_record":{"id":"r","record_type":0,"name":"www","value":"192.0.2.1","ttl":300,"site":null}}`)
	})

	_, createErr := client.Records.Create(t.Context(), "z", models.RecordCreate{})
	_, readErr := client.Records.Get(t.Context(), "z", "r")

	require.NoError(t, createErr)
	require.NoError(t, readErr)
	require.Len(t, headers, 2)
	assert.Equal(t, "application/json", headers[0].Get("Accept"), "a create")
	assert.Equal(t, "application/json", headers[0].Get("Content-Type"), "a create")
	assert.Equal(t, "application/json", headers[1].Get("Accept"), "a read")
	assert.Empty(t, headers[1].Get("Content-Type"), "a read has no body")
}

func TestCall_FollowsARedirectOnlyToTheEndpointsHostAndWithItsMethod(t *testing.T) {
	cases := []struct {
		name             string
		method           string
		status           int
		location         string
		expected         string
		expectedRequests int
	}{
		{
			name:             "a DELETE answered 302, which Go sends on as a GET",
			method:           http.MethodDelete,
			status:           http.StatusFound,
			location:         "/api/elsewhere",
			expected:         "superspace: DELETE /api/dns_zones/z: 302 Found: the redirect to /api/elsewhere would turn the DELETE into a GET; the API may have carried this out",
			expectedRequests: 1,
		},
		{
			name:             "a PATCH answered 303",
			method:           http.MethodPatch,
			status:           http.StatusSeeOther,
			location:         "/api/elsewhere",
			expected:         "superspace: PATCH /api/dns_zones/z: 303 See Other: the redirect to /api/elsewhere would turn the PATCH into a GET; the API may have carried this out",
			expectedRequests: 1,
		},
		{
			name:             "a POST answered 301",
			method:           http.MethodPost,
			status:           http.StatusMovedPermanently,
			location:         "/login",
			expected:         "superspace: POST /api/dns_zones/z: 301 Moved Permanently: the redirect to /login would turn the POST into a GET; the request was sent, so the API may have stored it: look for it before creating it again",
			expectedRequests: 1,
		},
		{
			name:             "a GET answered 302 to another host",
			method:           http.MethodGet,
			status:           http.StatusFound,
			location:         "https://other.example.com/api/dns_zones/z",
			expected:         "superspace: GET /api/dns_zones/z: 302 Found: the redirect would send the request to https://other.example.com, not to the endpoint's scheme and host",
			expectedRequests: 1,
		},
		{
			name:             "a GET answered 302 from https to http",
			method:           http.MethodGet,
			status:           http.StatusFound,
			location:         "http://api.example.com/api/dns_zones/z",
			expected:         "superspace: GET /api/dns_zones/z: 302 Found: the redirect would send the request to http://api.example.com, not to the endpoint's scheme and host",
			expectedRequests: 1,
		},
		{
			name:             "a DELETE answered 307 to another host, where the key does not go",
			method:           http.MethodDelete,
			status:           http.StatusTemporaryRedirect,
			location:         "https://other.example.com/api/dns_zones/z",
			expected:         "superspace: DELETE /api/dns_zones/z: 307 Temporary Redirect: the redirect would send the request to https://other.example.com, not to the endpoint's scheme and host; the API may have carried this out",
			expectedRequests: 1,
		},
		{
			name:             "a PATCH answered 308 within the endpoint",
			method:           http.MethodPatch,
			status:           http.StatusPermanentRedirect,
			location:         "/api/v2/dns_zones/z",
			expectedRequests: 2,
		},
		{
			name:             "a GET answered 302 within the endpoint",
			method:           http.MethodGet,
			status:           http.StatusFound,
			location:         "/api/v2/dns_zones/z",
			expectedRequests: 2,
		},
		{
			name:             "a GET answered 302 to another path on the endpoint's host",
			method:           http.MethodGet,
			status:           http.StatusFound,
			location:         "/login",
			expectedRequests: 2,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			next := &recordingTransport{responses: []*http.Response{
				stubResponse(testCase.status, http.Header{"Location": {testCase.location}}, ""),
				stubResponse(http.StatusOK, nil, "{}"),
			}}
			client := newStubbedClient(t, next)
			var body any
			if testCase.method == http.MethodPatch || testCase.method == http.MethodPost {
				body = map[string]int{"ttl": 600}
			}

			err := client.callWithoutResult(t.Context(), testCase.method, []string{"dns_zones", "z"}, body)

			if testCase.expected == "" {
				require.NoError(t, err)
			} else {
				require.EqualError(t, err, testCase.expected)
				assert.Equal(t, strings.Contains(testCase.expected, ErrMaybeStored.Error()), errors.Is(err, ErrMaybeStored), "errors.Is(err, ErrMaybeStored)")

				var apiErr *APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, testCase.status, apiErr.StatusCode)
				assert.Equal(t, 1, apiErr.Attempts)
			}

			require.Len(t, next.requests, testCase.expectedRequests)
			for i, request := range next.requests {
				assert.Equal(t, testCase.method, request.Method, "request %d", i+1)
				assert.Equal(t, fmt.Sprintf("Bearer %s", testKey), request.Header.Get("Authorization"), "request %d", i+1)
			}

			if body != nil {
				assert.Equal(t, slices.Repeat([]string{`{"ttl":600}`}, testCase.expectedRequests), next.bodies)
			}
		})
	}
}

func TestCall_StopsAfterTenRedirects(t *testing.T) {
	next := &recordingTransport{responses: []*http.Response{
		stubResponse(http.StatusFound, http.Header{"Location": {"/api/dns_zones/z"}}, ""),
	}}
	client := newStubbedClient(t, next)

	_, err := client.Zones.Get(t.Context(), "z")

	assert.EqualError(t, err, "superspace: GET /api/dns_zones/z: 302 Found: stopped after 10 redirects")
	assert.Len(t, next.requests, 10)
}

func TestCall_FollowsARedirectToTheEndpointsHostInOtherCapitals(t *testing.T) {
	next := &recordingTransport{responses: []*http.Response{
		stubResponse(http.StatusFound, http.Header{"Location": {"https://API.Example.com/api/dns_zones/z"}}, ""),
		stubResponse(http.StatusNotFound, nil, ""),
	}}
	client := newStubbedClient(t, next)

	_, err := client.Zones.Get(t.Context(), "z")

	require.ErrorIs(t, err, ErrNotFound)
	require.Len(t, next.requests, 2)
	assert.Equal(t, fmt.Sprintf("Bearer %s", testKey), next.requests[1].Header.Get("Authorization"))
}

func TestWithHTTPClient_KeepsTheCallersRedirectCheck(t *testing.T) {
	refused := errors.New("this caller follows no redirect")
	next := &recordingTransport{responses: []*http.Response{
		stubResponse(http.StatusFound, http.Header{"Location": {"/api/v2/dns_zones/z"}}, ""),
	}}
	given := &http.Client{
		Transport: next,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return refused
		},
	}
	client, err := New(testKey, WithEndpoint("https://api.example.com/api"), WithHTTPClient(given))
	require.NoError(t, err)

	_, err = client.Zones.Get(t.Context(), "z")

	require.ErrorIs(t, err, refused)
	assert.Len(t, next.requests, 1)
}

func TestWithHTTPClient_ARedirectCheckThatAllowsDoesNotReplaceTheClients(t *testing.T) {
	cases := []struct {
		name             string
		method           string
		location         string
		expected         string
		expectedRequests int
		expectedAsked    int
	}{
		{
			name:             "a DELETE that would become a GET",
			method:           http.MethodDelete,
			location:         "/api/elsewhere",
			expected:         "the redirect to /api/elsewhere would turn the DELETE into a GET",
			expectedRequests: 1,
		},
		{
			name:             "a GET to another host",
			method:           http.MethodGet,
			location:         "https://other.example.com/api/dns_zones/z",
			expected:         "the redirect would send the request to https://other.example.com",
			expectedRequests: 1,
		},
		{
			name:             "a GET within the endpoint, which is the caller's to allow",
			method:           http.MethodGet,
			location:         "/api/v2/dns_zones/z",
			expectedRequests: 2,
			expectedAsked:    1,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var asked [][]*http.Request
			next := &recordingTransport{responses: []*http.Response{
				stubResponse(http.StatusFound, http.Header{"Location": {testCase.location}}, ""),
				stubResponse(http.StatusOK, nil, "{}"),
			}}
			given := &http.Client{
				Transport: next,
				CheckRedirect: func(_ *http.Request, via []*http.Request) error {
					asked = append(asked, via)
					return nil
				},
			}
			client, err := New(testKey, WithEndpoint("https://api.example.com/api"), WithHTTPClient(given))
			require.NoError(t, err)

			err = client.callWithoutResult(t.Context(), testCase.method, []string{"dns_zones", "z"}, nil)

			if testCase.expected == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, testCase.expected)
			}

			assert.Len(t, next.requests, testCase.expectedRequests)
			require.Len(t, asked, testCase.expectedAsked)
			for _, via := range asked {
				require.Len(t, via, 1, "the requests before the redirect")
				assert.Equal(t, testCase.method, via[0].Method)
			}
		})
	}
}

func TestCall_AnAnswerThatIsNoSuccessIsAnError(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		call        func(t *testing.T, client *Client) error
		expected    string
	}{
		{
			name:   "a 301 without a Location to a delete",
			status: http.StatusMovedPermanently,
			call: func(t *testing.T, client *Client) error {
				return client.Records.Delete(t.Context(), "z", "r")
			},
			expected: "superspace: DELETE /api/dns_zones/z/records/r: 301 Moved Permanently; the API may have carried this out",
		},
		{
			name:   "a 300 to a change",
			status: http.StatusMultipleChoices,
			call: func(t *testing.T, client *Client) error {
				return client.Records.Update(t.Context(), "z", "r", models.RecordUpdate{})
			},
			expected: "superspace: PATCH /api/dns_zones/z/records/r: 300 Multiple Choices; the API may have carried this out",
		},
		{
			name:        "a 200 with a page to a delete",
			status:      http.StatusOK,
			contentType: "text/html",
			body:        "<html>\n<h1>maintenance</h1>\n</html>",
			call: func(t *testing.T, client *Client) error {
				return client.Records.Delete(t.Context(), "z", "r")
			},
			expected: "superspace: DELETE /api/dns_zones/z/records/r: the 200 answer (text/html) is not JSON: <html> <h1>maintenance</h1> </html>; the API may have carried this out",
		},
		{
			name:        "a 202 with a plain text to a delete",
			status:      http.StatusAccepted,
			contentType: "text/plain",
			body:        "maintenance",
			call: func(t *testing.T, client *Client) error {
				return client.Records.Delete(t.Context(), "z", "r")
			},
			expected: "superspace: DELETE /api/dns_zones/z/records/r: the 202 answer (text/plain) is not JSON: maintenance; the API may have carried this out",
		},
		{
			name:        "a 200 with a page to a zone read",
			status:      http.StatusOK,
			contentType: "text/html",
			body:        "<html>maintenance</html>",
			call: func(t *testing.T, client *Client) error {
				_, err := client.Zones.Get(t.Context(), "z")
				return err
			},
			expected: "superspace: GET /api/dns_zones/z: decoding the 200 answer (text/html): invalid character '<' looking for beginning of value: <html>maintenance</html>",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", testCase.contentType)
				w.WriteHeader(testCase.status)
				_, _ = io.WriteString(w, testCase.body)
			})

			err := testCase.call(t, client)

			require.EqualError(t, err, testCase.expected)

			var apiErr *APIError
			assert.Equal(t, testCase.status >= http.StatusMultipleChoices, errors.As(err, &apiErr), "errors.As(err, *APIError)")
		})
	}
}

func TestCall_A200WithoutWhatItMustHold(t *testing.T) {
	zoneRead := func(t *testing.T, client *Client) error {
		_, err := client.Zones.Get(t.Context(), "z")
		return err
	}
	zoneList := func(t *testing.T, client *Client) error {
		_, err := client.Zones.List(t.Context())
		return err
	}
	zoneCreate := func(t *testing.T, client *Client) error {
		_, err := client.Zones.Create(t.Context(), "account-1", "example.org")
		return err
	}
	zoneSwitch := func(t *testing.T, client *Client) error {
		_, err := client.Zones.SetDNSSEC(t.Context(), "z", true)
		return err
	}
	create := func(t *testing.T, client *Client) error {
		_, err := client.Records.Create(t.Context(), "z", models.RecordCreate{})
		return err
	}

	cases := []struct {
		name     string
		answer   string
		call     func(t *testing.T, client *Client) error
		expected string
	}{
		{
			name:     "a zone read without its object",
			answer:   `{"zone":{}}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the 200 answer (application/json) holds no dns_zone: {"zone":{}}`,
		},
		{
			name:     "a zone read with null for its object",
			answer:   `{"dns_zone":null}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the 200 answer (application/json) holds no dns_zone: {"dns_zone":null}`,
		},
		{
			name:     "a zone read without an ID",
			answer:   `{"dns_zone":{"name":"example.com","records":[]}}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no id: {"name":"example.com","records":[]}`,
		},
		{
			name:     "a zone read without records, which would read as a zone that holds none",
			answer:   `{"dns_zone":{"id":"z","name":"example.com"}}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no records: {"id":"z","name":"example.com"}`,
		},
		{
			name:     "a zone read with null for its records",
			answer:   `{"dns_zone":{"id":"z","records":null}}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no records: {"id":"z","records":null}`,
		},
		{
			name:     "a zone read without dnssec, which would read as a zone that is not signed",
			answer:   `{"dns_zone":{"id":"z","records":[]}}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no dnssec: {"id":"z","records":[]}`,
		},
		{
			name:     "a zone read with null for its dnssec",
			answer:   `{"dns_zone":{"id":"z","records":[],"dnssec":null}}`,
			call:     zoneRead,
			expected: `superspace: GET /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no dnssec: {"id":"z","records":[],"dnssec":null}`,
		},
		{
			name:     "a zone read with nothing at all",
			answer:   "",
			call:     zoneRead,
			expected: "superspace: GET /api/dns_zones/z: the 200 answer (application/json) is empty",
		},
		{
			name:     "a zone read with white space alone",
			answer:   " \n",
			call:     zoneRead,
			expected: "superspace: GET /api/dns_zones/z: the 200 answer (application/json) is empty",
		},
		{
			name:     "the list of zones with an entry that has no ID",
			answer:   `{"dns_zones":[{"id":"a","dnssec":false},{"name":"example.com"}]}`,
			call:     zoneList,
			expected: `reading page 1 of the zones: superspace: GET /api/dns_zones: entry 2 of the dns_zones of the 200 answer (application/json) holds no id: {"name":"example.com"}`,
		},
		{
			name:     "the list of zones with an entry that has no dnssec, which would read as a zone that is not signed",
			answer:   `{"dns_zones":[{"id":"a","dnssec":false},{"id":"b"}]}`,
			call:     zoneList,
			expected: `reading page 1 of the zones: superspace: GET /api/dns_zones: entry 2 of the dns_zones of the 200 answer (application/json) holds no dnssec: {"id":"b"}`,
		},
		{
			name:     "the list of zones without its member",
			answer:   `{}`,
			call:     zoneList,
			expected: "reading page 1 of the zones: superspace: GET /api/dns_zones: the 200 answer (application/json) holds no dns_zones: {}",
		},
		{
			name:     "a create without its object",
			answer:   `{}`,
			call:     create,
			expected: "superspace: POST /api/dns_zones/z/records: the 200 answer (application/json) holds no dns_record: {}; the request was sent, so the API may have stored it: look for it before creating it again",
		},
		{
			name:     "a create whose record has no ID",
			answer:   `{"dns_record":{}}`,
			call:     create,
			expected: "superspace: POST /api/dns_zones/z/records: the dns_record of the 200 answer (application/json) holds no id: {}; the request was sent, so the API may have stored it: look for it before creating it again",
		},
		{
			name:     "a zone create whose zone has no ID",
			answer:   `{"dns_zone":{}}`,
			call:     zoneCreate,
			expected: `creating the zone "example.org" in the account "account-1": superspace: POST /api/dns_zones: the dns_zone of the 200 answer (application/json) holds no id: {}; the request was sent, so the API may have stored it: look for it before creating it again`,
		},
		{
			name:     "a zone create whose zone has no records",
			answer:   `{"dns_zone":{"id":"z"}}`,
			call:     zoneCreate,
			expected: `creating the zone "example.org" in the account "account-1": superspace: POST /api/dns_zones: the dns_zone of the 200 answer (application/json) holds no records: {"id":"z"}; the request was sent, so the API may have stored it: look for it before creating it again`,
		},
		{
			name:     "a zone create whose zone has no dnssec",
			answer:   `{"dns_zone":{"id":"z","records":[]}}`,
			call:     zoneCreate,
			expected: `creating the zone "example.org" in the account "account-1": superspace: POST /api/dns_zones: the dns_zone of the 200 answer (application/json) holds no dnssec: {"id":"z","records":[]}; the request was sent, so the API may have stored it: look for it before creating it again`,
		},
		{
			name:     "a switch whose zone has no ID",
			answer:   `{"dns_zone":{}}`,
			call:     zoneSwitch,
			expected: "switching DNSSEC on: superspace: PATCH /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no id: {}; the API may have carried this out",
		},
		{
			name:     "a switch whose zone has no records",
			answer:   `{"dns_zone":{"id":"z","dnssec":true}}`,
			call:     zoneSwitch,
			expected: `switching DNSSEC on: superspace: PATCH /api/dns_zones/z: the dns_zone of the 200 answer (application/json) holds no records: {"id":"z","dnssec":true}; the API may have carried this out`,
		},
		{
			name:   "a record read without an ID",
			answer: `{"dns_record":{"name":"www"}}`,
			call: func(t *testing.T, client *Client) error {
				_, err := client.Records.Get(t.Context(), "z", "r")
				return err
			},
			expected: `superspace: GET /api/dns_zones/z/records/r: the dns_record of the 200 answer (application/json) holds no id: {"name":"www"}`,
		},
		{
			name:     "a create whose record has an empty ID",
			answer:   `{"dns_record":{"id":""}}`,
			call:     create,
			expected: `superspace: POST /api/dns_zones/z/records: the dns_record of the 200 answer (application/json) holds no id: {"id":""}; the request was sent, so the API may have stored it: look for it before creating it again`,
		},
		{
			name:     "a create whose record is a list",
			answer:   `{"dns_record":[{"id":"r","record_type":0,"name":"www","value":"192.0.2.1","ttl":300,"site":null}]}`,
			call:     create,
			expected: `superspace: POST /api/dns_zones/z/records: decoding dns_record: json: cannot unmarshal array into Go value of type models.Record: [{"id":"r","record_type":0,"name":"www","value":"192.0.2.1","ttl":300,"site":null}]; the request was sent, so the API may have stored it: look for it before creating it again`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, testCase.answer)
			})

			err := testCase.call(t, client)

			assert.EqualError(t, err, testCase.expected)
			assert.Equal(t, strings.Contains(testCase.expected, ErrMaybeStored.Error()), errors.Is(err, ErrMaybeStored), "errors.Is(err, ErrMaybeStored)")
		})
	}
}

func TestCall_ARecordThatLacksAMemberIsAnError(t *testing.T) {
	whole := map[string]any{
		"id":          "r",
		"record_type": 99,
		"name":        "www",
		"value":       "192.0.2.1",
		"ttl":         300,
		"site":        nil,
	}
	without := func(member string) map[string]any {
		record := maps.Clone(whole)
		delete(record, member)
		return record
	}
	with := func(member string, value any) map[string]any {
		record := maps.Clone(whole)
		record[member] = value
		return record
	}

	cases := []struct {
		name   string
		record map[string]any
		// expected is the member the error names, empty for a record that passes.
		expected string
	}{
		{name: "every member, with a type the client does not know", record: whole},
		{name: "a null name", record: with("name", nil)},
		{name: "an empty value", record: with("value", "")},
		{
			name:     "no id",
			record:   without("id"),
			expected: "id",
		},
		{
			name:     "an empty id",
			record:   with("id", ""),
			expected: "id",
		},
		{
			name:     "no record_type",
			record:   without("record_type"),
			expected: "record_type",
		},
		{
			name:     "a null record_type",
			record:   with("record_type", nil),
			expected: "record_type",
		},
		{
			name:     "no value",
			record:   without("value"),
			expected: "value",
		},
		{
			name:     "a null value",
			record:   with("value", nil),
			expected: "value",
		},
		{
			name:     "no ttl",
			record:   without("ttl"),
			expected: "ttl",
		},
		{
			name:     "a null ttl",
			record:   with("ttl", nil),
			expected: "ttl",
		},
		{
			name:     "no name",
			record:   without("name"),
			expected: "name",
		},
		{
			name:     "no site",
			record:   without("site"),
			expected: "site",
		},
		{
			name:     "an id of white space",
			record:   with("id", " \t"),
			expected: "id",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			record, err := json.Marshal(testCase.record)
			require.NoError(t, err)
			client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/records/r") {
					_, _ = fmt.Fprintf(w, `{"dns_record":%s}`, record)
					return
				}

				wholeRecord, _ := json.Marshal(whole)
				_, _ = fmt.Fprintf(w, `{"dns_zone":{"id":"z","dnssec":false,"records":[%s,%s]}}`, wholeRecord, record)
			})

			_, recordErr := client.Records.Get(t.Context(), "z", "r")
			_, zoneErr := client.Zones.Get(t.Context(), "z")

			if testCase.expected == "" {
				require.NoError(t, recordErr)
				require.NoError(t, zoneErr)
				return
			}

			assert.EqualError(t, recordErr, fmt.Sprintf("superspace: GET /api/dns_zones/z/records/r: the dns_record of the 200 answer (text/plain; charset=utf-8) holds no %s: %s", testCase.expected, record))
			assert.EqualError(t, zoneErr, fmt.Sprintf("superspace: GET /api/dns_zones/z: entry 2 of the records of the dns_zone of the 200 answer (text/plain; charset=utf-8) holds no %s: %s", testCase.expected, record))
		})
	}
}

func TestCall_AnAnswerWithNothingToReadMayHoldWhiteSpaceOrJSON(t *testing.T) {
	for _, body := range []string{"", " \n", "null", `"ok"`, "{}"} {
		t.Run(fmt.Sprintf("%q", body), func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, body)
			})

			err := client.Records.Delete(t.Context(), "z", "r")

			assert.NoError(t, err)
		})
	}
}

func TestCall_ATransportsAnswerWithoutABodyIsAnEmptyOne(t *testing.T) {
	client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusNoContent, Header: http.Header{}}, nil
	}))

	err := client.Records.Delete(t.Context(), "z", "r")

	assert.NoError(t, err)
}

func TestCall_ShowsALongAnswerOnOneLineAndCut(t *testing.T) {
	padding := strings.Repeat("0123456789\n", 40)
	// The same on one line, for inside a JSON string; the answers that hold it break their line early.
	padded := strings.ReplaceAll(padding, "\n", " ")

	cases := []struct {
		name     string
		answer   string
		call     func(t *testing.T, client *Client) error
		expected string
	}{
		{
			name:   "an answer that is not JSON",
			answer: padding,
			call: func(t *testing.T, client *Client) error {
				_, err := client.Zones.Get(t.Context(), "z")
				return err
			},
			expected: "decoding the 200 answer",
		},
		{
			name:   "an answer without its member",
			answer: fmt.Sprintf("{\n\"padding\":%q}", padded),
			call: func(t *testing.T, client *Client) error {
				_, err := client.Zones.Get(t.Context(), "z")
				return err
			},
			expected: "holds no dns_zone",
		},
		{
			name:   "a member without a field it must hold",
			answer: fmt.Sprintf("{\"dns_zone\":{\n\"padding\":%q}}", padded),
			call: func(t *testing.T, client *Client) error {
				_, err := client.Zones.Get(t.Context(), "z")
				return err
			},
			expected: "holds no id",
		},
		{
			name:   "a member with a field of another kind",
			answer: fmt.Sprintf("{\"dns_record\":{\n\"id\":\"r\",\"record_type\":0,\"name\":null,\"value\":\"v\",\"ttl\":\"300\",\"site\":null,\"padding\":%q}}", padded),
			call: func(t *testing.T, client *Client) error {
				_, err := client.Records.Get(t.Context(), "z", "r")
				return err
			},
			expected: "decoding dns_record",
		},
		{
			name:   "a page to a delete",
			answer: padding,
			call: func(t *testing.T, client *Client) error {
				return client.Records.Delete(t.Context(), "z", "r")
			},
			expected: "is not JSON",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, testCase.answer)
			})

			err := testCase.call(t, client)

			require.ErrorContains(t, err, testCase.expected)
			assert.NotContains(t, err.Error(), "\n")
			answered := strings.TrimSuffix(err.Error(), fmt.Sprintf("; %s", maybeCarriedOut))
			assert.True(t, strings.HasSuffix(answered, "..."), "the answer should end where it is cut: %s", err)
			assert.Less(t, len(err.Error()), 500)
		})
	}
}

func TestCall_AFieldOfAnotherKindReturnsNoRecord(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"dns_record":{"id":"r","record_type":0,"name":null,"value":"v","ttl":"300","site":null}}`)
	})

	actual, err := client.Records.Create(t.Context(), "z", models.RecordCreate{})

	assert.Nil(t, actual)
	assert.ErrorContains(t, err, `superspace: POST /api/dns_zones/z/records: decoding dns_record: json: cannot unmarshal string into Go struct field`)
	assert.ErrorContains(t, err, `: {"id":"r","record_type":0,"name":null,"value":"v","ttl":"300","site":null}`)
}

func TestZonesGet_TakesAZoneThatHoldsNoRecords(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"dns_zone":{"id":"z","name":"example.com","dnssec":false,"records":[],"from_a_later_version":1}}`)
	})

	actual, err := client.Zones.Get(t.Context(), "z")

	require.NoError(t, err)
	assert.Equal(t, "example.com", actual.Name)
	assert.Empty(t, actual.Records)
}

func TestCall_AnAnswerThatBreaksOff(t *testing.T) {
	cases := []struct {
		name string
		// method is the call's, a GET when empty.
		method   string
		status   int
		read     string
		expected string
		// apiError says the error holds an *APIError.
		apiError bool
	}{
		{
			name:     "a change's 202, which the API may have carried out",
			method:   http.MethodPatch,
			status:   http.StatusAccepted,
			expected: "superspace: PATCH /api/dns_zones/z: reading the 202 answer: unexpected EOF; the API may have carried this out",
		},
		{
			name:     "a 200",
			status:   http.StatusOK,
			read:     `{"dns_zone":{"id":"z","rec`,
			expected: "superspace: GET /api/dns_zones/z: reading the 200 answer: unexpected EOF",
		},
		{
			name:     "a 404 whose JSON breaks off, which gets no hint about the path",
			status:   http.StatusNotFound,
			read:     `{"status":404,"error":"Not`,
			expected: `superspace: GET /api/dns_zones/z: 404 Not Found: {"status":404,"error":"Not: reading the 404 answer: unexpected EOF`,
			apiError: true,
		},
		{
			name:     "a 422, with the part that came",
			status:   http.StatusUnprocessableEntity,
			read:     `{"errors":["Ttl must be`,
			expected: `superspace: GET /api/dns_zones/z: 422 Unprocessable Entity: {"errors":["Ttl must be: reading the 422 answer: unexpected EOF`,
			apiError: true,
		},
		{
			name:     "a create's 201, which the API may have stored",
			method:   http.MethodPost,
			status:   http.StatusCreated,
			read:     `{"dns_record":{"id":"r","na`,
			expected: "superspace: POST /api/dns_zones/z: reading the 201 answer: unexpected EOF; the request was sent, so the API may have stored it: look for it before creating it again",
		},
		{
			name:     "a create's 503, with the advice last",
			method:   http.MethodPost,
			status:   http.StatusServiceUnavailable,
			read:     "busy",
			expected: "superspace: POST /api/dns_zones/z: 503 Service Unavailable: busy: reading the 503 answer: unexpected EOF; the request was sent, so the API may have stored it: look for it before creating it again",
			apiError: true,
		},
		{
			name:     "a 404 before its first byte, which does not show that the ID is unknown",
			status:   http.StatusNotFound,
			expected: "superspace: GET /api/dns_zones/z: 404 Not Found: reading the 404 answer: unexpected EOF",
			apiError: true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var output bytes.Buffer
			client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				response := stubResponse(testCase.status, nil, "")
				response.Body = io.NopCloser(io.MultiReader(strings.NewReader(testCase.read), iotest.ErrReader(io.ErrUnexpectedEOF)))

				return response, nil
			}), WithMaxRetries(0), WithLogger(slog.New(slog.NewTextHandler(&output, nil))))

			_, err := callFor[models.Zone](t.Context(), client, cmp.Or(testCase.method, http.MethodGet), []string{"dns_zones", "z"}, nil, nil, "dns_zone")

			require.EqualError(t, err, testCase.expected)
			assert.Equal(t, strings.Contains(testCase.expected, ErrMaybeStored.Error()), errors.Is(err, ErrMaybeStored), "errors.Is(err, ErrMaybeStored)")
			assert.NotContains(t, output.String(), "cut off", "the time limit did not end this answer")
			assert.Regexp(t, `level=WARN msg="superspace answer not read whole" call=1 method=\w+ path=/api/dns_zones/z error="unexpected EOF"`, output.String())
			require.ErrorIs(t, err, io.ErrUnexpectedEOF)

			var apiErr *APIError
			assert.Equal(t, testCase.apiError, errors.As(err, &apiErr), "errors.As(err, *APIError)")
			assert.NotErrorIs(t, err, ErrNotFound)
		})
	}
}

func TestCall_ClosesTheAnswerItReadAndEndsTheAttemptsTimeLimit(t *testing.T) {
	body := &closableBody{Reader: strings.NewReader(`{"dns_zone":{"id":"z","dnssec":false,"records":[]}}`)}
	var attempt context.Context
	client := newStubbedClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		attempt = req.Context()
		response := stubResponse(http.StatusOK, nil, "")
		response.Body = body

		return response, nil
	}))

	_, err := client.Zones.Get(t.Context(), "z")

	require.NoError(t, err)
	assert.True(t, body.closed.Load())
	assert.ErrorIs(t, attempt.Err(), context.Canceled, "a time limit that stays would keep its timer for a minute")
}

func TestCall_EndsTheTimeLimitOfAnAttemptThatFailed(t *testing.T) {
	var attempt context.Context
	client := newStubbedClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		attempt = req.Context()

		return nil, io.ErrUnexpectedEOF
	}))

	_, err := client.Zones.Get(t.Context(), "z")

	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.ErrorIs(t, attempt.Err(), context.Canceled)
}

func TestCall_AnAnswerLongerThanTheClientReads(t *testing.T) {
	var output bytes.Buffer
	client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		response := stubResponse(http.StatusOK, nil, "")
		response.Body = io.NopCloser(io.LimitReader(strings.NewReader(strings.Repeat(" ", answerLimit+1)), answerLimit+1))

		return response, nil
	}), WithLogger(slog.New(slog.NewTextHandler(&output, nil))))

	_, err := client.Zones.Get(t.Context(), "z")

	assert.EqualError(t, err, "superspace: GET /api/dns_zones/z: reading the 200 answer: it is longer than 32 MiB, the most the client reads")
	assert.Contains(t, output.String(), `level=WARN msg="superspace answer not read whole" call=1 method=GET path=/api/dns_zones/z error="it is longer than 32 MiB, the most the client reads"`)
}

func TestCall_AnAnswerCutOffByItsContextNamesTheCause(t *testing.T) {
	stopped := errors.New("the run was stopped")

	cases := []struct {
		name     string
		failure  error
		expected string
	}{
		{
			name:     "a read that fails with the context's error",
			failure:  context.Canceled,
			expected: "superspace: GET /api/dns_zones/z: reading the 200 answer: context canceled: the run was stopped",
		},
		{
			name:     "a read that fails with the cause alone, as over HTTP/1",
			failure:  stopped,
			expected: "superspace: GET /api/dns_zones/z: reading the 200 answer: context canceled: the run was stopped",
		},
		{
			name:     "a read that fails with an error of its own",
			failure:  io.ErrUnexpectedEOF,
			expected: "superspace: GET /api/dns_zones/z: reading the 200 answer: unexpected EOF: context canceled: the run was stopped",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				cancel(stopped)
				response := stubResponse(http.StatusOK, nil, "")
				response.Body = io.NopCloser(iotest.ErrReader(testCase.failure))

				return response, nil
			}))

			_, err := client.Zones.Get(ctx, "z")

			require.EqualError(t, err, testCase.expected)
			require.ErrorIs(t, err, stopped)
			require.ErrorIs(t, err, context.Canceled)
		})
	}
}

func TestCall_AWholeAnswerIsTakenThoughItsContextEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel()

		return stubResponse(http.StatusOK, nil, `{"dns_zone":{"id":"z","dnssec":false,"records":[]}}`), nil
	}))

	actual, err := client.Zones.Get(ctx, "z")

	require.NoError(t, err)
	assert.Equal(t, "z", actual.ID)
}

func TestCall_AContextThatEndedBeforeSendsNothing(t *testing.T) {
	// A free turn and an ended context are both ready, so one try does not show which is taken.
	for range 50 {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		next := &recordingTransport{responses: []*http.Response{stubResponse(http.StatusOK, nil, `{"dns_record":{"id":"r","record_type":0,"name":"www","value":"192.0.2.1","ttl":300,"site":null}}`)}}
		client := newStubbedClient(t, next)

		_, err := client.Records.Create(ctx, "z", models.RecordCreate{})

		require.EqualError(t, err, "superspace: POST /api/dns_zones/z/records: waiting for its turn: context canceled")
		require.Empty(t, next.requests)
	}
}

func TestEndOf_ACauseThatHoldsTheContextsErrorIsSaidOnce(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(fmt.Errorf("the run was stopped: %w", context.Canceled))

	assert.EqualError(t, endOf(ctx), "the run was stopped: context canceled")
}

func TestCall_ADeadlineDuringAnAttemptIsSaidOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		client := newStubbedClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()

			return nil, req.Context().Err()
		}))

		_, err := client.Zones.Get(ctx, "z")

		assert.EqualError(t, err, "superspace: GET /api/dns_zones/z: context deadline exceeded")
	})
}

// stalled is a body that gives nothing until its context ends, and then fails as failure says.
type stalled struct {
	ctx     context.Context
	failure func(ctx context.Context) error
}

func (s stalled) Read([]byte) (int, error) {
	<-s.ctx.Done()

	return 0, s.failure(s.ctx)
}

func (stalled) Close() error {
	return nil
}

func TestCall_AnAttemptThatTakesLongerThanAMinuteFails(t *testing.T) {
	// Go fails a request whose context ended with the context's error over HTTP/2, and with the
	// cause over HTTP/1.
	failures := []struct {
		name    string
		failure func(ctx context.Context) error
	}{
		{
			name: "as over HTTP/2",
			failure: func(ctx context.Context) error {
				return ctx.Err()
			},
		},
		{
			name:    "as over HTTP/1",
			failure: context.Cause,
		},
	}

	cases := []struct {
		name        string
		answer      func(req *http.Request, failure func(ctx context.Context) error) (*http.Response, error)
		expected    string
		expectedLog string
	}{
		{
			name: "without an answer",
			answer: func(req *http.Request, failure func(ctx context.Context) error) (*http.Response, error) {
				<-req.Context().Done()

				return nil, failure(req.Context())
			},
			expected: "superspace: GET /api/dns_zones/z: context deadline exceeded: the attempt took longer than 1m0s",
		},
		{
			name: "with an answer whose body does not come",
			answer: func(req *http.Request, failure func(ctx context.Context) error) (*http.Response, error) {
				response := stubResponse(http.StatusOK, nil, "")
				response.Body = stalled{ctx: req.Context(), failure: failure}

				return response, nil
			},
			expected:    "superspace: GET /api/dns_zones/z: reading the 200 answer: context deadline exceeded: the attempt took longer than 1m0s",
			expectedLog: `level=WARN msg="superspace answer cut off" call=1 method=GET path=/api/dns_zones/z after=1m0s`,
		},
	}

	for _, testCase := range cases {
		for _, how := range failures {
			t.Run(fmt.Sprintf("%s, %s", testCase.name, how.name), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var output bytes.Buffer
					client := newStubbedClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
						return testCase.answer(req, how.failure)
					}), WithLogger(slog.New(slog.NewTextHandler(&output, nil))))
					start := time.Now()

					_, err := client.Zones.Get(t.Context(), "z")

					require.EqualError(t, err, testCase.expected)
					require.ErrorIs(t, err, context.DeadlineExceeded)
					assert.Equal(t, time.Minute, time.Since(start))
					assert.Contains(t, output.String(), testCase.expectedLog)
					assert.Equal(t, 1, strings.Count(output.String(), "\n"), "one line: the attempt's, or the body's cut")
				})
			})
		}
	}
}

func TestCall_AnAnswerThatRepeatsTheKeyDoesNotPutItInTheError(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header http.Header
		body   string
	}{
		{
			name:   "a content type on a 200 that is not JSON",
			status: http.StatusOK,
			header: http.Header{"Content-Type": {fmt.Sprintf("text/%s", testKey)}},
			body:   testKey,
		},
		{
			name:   "a 200 with a value the decoder quotes",
			status: http.StatusOK,
			body:   fmt.Sprintf(`{"dns_zone":{"id":"z","dnssec":false,"records":[{"id":"r","record_type":0,"name":null,"value":"v","ttl":300,"site":null,"created_at":"%s"}]}}`, testKey),
		},
		{
			name:   "a redirect to a Location that is no address",
			status: http.StatusFound,
			header: http.Header{"Location": {fmt.Sprintf("http://[%s", testKey)}},
		},
		{
			name:   "a 500 with a text",
			status: http.StatusInternalServerError,
			body:   fmt.Sprintf("Authorization: Bearer %s, again %s", testKey, testKey),
		},
		{
			name:   "a 422 with texts",
			status: http.StatusUnprocessableEntity,
			body:   fmt.Sprintf(`{"errors":["no access for %s","%s"],"code":"%s"}`, testKey, testKey, testKey),
		},
		{
			name:   "a 200 that is not JSON",
			status: http.StatusOK,
			body:   fmt.Sprintf("Authorization: Bearer %s, again %s", testKey, testKey),
		},
		{
			name:   "a 200 without its object",
			status: http.StatusOK,
			body:   fmt.Sprintf(`{"headers":"Bearer %s","more":"%s"}`, testKey, testKey),
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				maps.Copy(w.Header(), testCase.header)
				w.WriteHeader(testCase.status)
				_, _ = io.WriteString(w, testCase.body)
			}, WithMaxRetries(0))

			_, err := client.Zones.Get(t.Context(), "z")

			require.Error(t, err)
			assert.NotContains(t, err.Error(), testKey)
			assert.GreaterOrEqual(t, strings.Count(err.Error(), hidden), 2)

			var apiErr *APIError
			if errors.As(err, &apiErr) {
				assert.NotContains(t, fmt.Sprintf("%#v", apiErr), testKey)
			}
		})
	}
}

func TestCall_AKeyWithItsSlashesEscapedDoesNotGetInTheError(t *testing.T) {
	const key = "ab/cd/ef-0123456789"

	cases := []struct {
		name   string
		status int
		body   string
	}{
		{
			name:   "a 422 with a text",
			status: http.StatusUnprocessableEntity,
			body:   `{"errors":["no access for ab\/cd\/ef-0123456789"]}`,
		},
		{
			name:   "a 200 without its object",
			status: http.StatusOK,
			body:   `{"headers":"Bearer ab\/cd\/ef-0123456789"}`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(testCase.status)
				_, _ = io.WriteString(w, testCase.body)
			}))
			t.Cleanup(server.Close)
			endpoint, err := url.JoinPath(server.URL, "api")
			require.NoError(t, err)
			client, err := New(key, WithEndpoint(endpoint))
			require.NoError(t, err)

			_, err = client.Zones.Get(t.Context(), "z")

			require.ErrorContains(t, err, hidden)
			assert.NotContains(t, err.Error(), "cd")
		})
	}
}

func TestCall_AnAnswersDataThatHoldsTheKeysTextComesBackAsItIs(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"dns_zone":{"id":"z","name":"%s.example.com","dnssec":false,"records":[]}}`, testKey)
	})

	actual, err := client.Zones.Get(t.Context(), "z")

	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("%s.example.com", testKey), actual.Name)
}

func TestCall_AnIDThatCannotBeSentSendsNothing(t *testing.T) {
	calls := []struct {
		name string
		// takesRecord says the call has a record ID besides the zone's.
		takesRecord bool
		call        func(ctx context.Context, client *Client, zoneID, recordID string) error
	}{
		{
			name: "Zones.Get",
			call: func(ctx context.Context, client *Client, zoneID, _ string) error {
				_, err := client.Zones.Get(ctx, zoneID)
				return err
			},
		},
		{
			name: "Records.Create",
			call: func(ctx context.Context, client *Client, zoneID, _ string) error {
				_, err := client.Records.Create(ctx, zoneID, models.RecordCreate{})
				return err
			},
		},
		{
			name:        "Records.Get",
			takesRecord: true,
			call: func(ctx context.Context, client *Client, zoneID, recordID string) error {
				_, err := client.Records.Get(ctx, zoneID, recordID)
				return err
			},
		},
		{
			name:        "Records.Update",
			takesRecord: true,
			call: func(ctx context.Context, client *Client, zoneID, recordID string) error {
				return client.Records.Update(ctx, zoneID, recordID, models.RecordUpdate{})
			},
		},
		{
			name:        "Records.Delete",
			takesRecord: true,
			call: func(ctx context.Context, client *Client, zoneID, recordID string) error {
				return client.Records.Delete(ctx, zoneID, recordID)
			},
		},
	}

	for _, testCase := range calls {
		for _, unsendable := range []string{"", ".", "..", "a/b", "../../z", `a\b`} {
			ids := [][2]string{{unsendable, "r"}}
			if testCase.takesRecord {
				ids = append(ids, [2]string{"z", unsendable})
			}

			for _, pair := range ids {
				t.Run(fmt.Sprintf("%s for zone %q and record %q", testCase.name, pair[0], pair[1]), func(t *testing.T) {
					next := &recordingTransport{}
					client := newStubbedClient(t, next)

					err := testCase.call(t.Context(), client, pair[0], pair[1])

					require.ErrorIs(t, err, ErrInvalidArgument)
					assert.ErrorContains(t, err, `a zone or record ID is empty, "." or "..", or holds "/" or "\"`)
					assert.Empty(t, next.requests)
				})
			}
		}
	}
}

func TestCall_EscapesAnID(t *testing.T) {
	var path string
	client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		w.WriteHeader(http.StatusAccepted)
	})

	err := client.Records.Delete(t.Context(), "a%2Fb", "c?d#e f")

	require.NoError(t, err)
	assert.Equal(t, "/api/dns_zones/a%252Fb/records/c%3Fd%23e%20f", path)
}

func TestCall_ShowsAnIDEscapedInAnError(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	err := client.Records.Delete(t.Context(), "a b", "r")

	assert.EqualError(t, err, fmt.Sprintf("superspace: DELETE /api/dns_zones/a%%20b/records/r: 404 Not Found: the API does not know an ID in this path, or by its documentation the key cannot reach it, or the endpoint %s is wrong", schemeHostAndPath(client.endpoint)))
}

func TestCall_KeepsTheEndpointsPathAsItWasGiven(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
	}{
		{
			name:     "an escaped slash",
			endpoint: "https://api.example.com/a%2Fb",
		},
		{
			name:     "an escaped slash and one at the end",
			endpoint: "https://api.example.com/a%2Fb/",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			next := &recordingTransport{responses: []*http.Response{stubResponse(http.StatusAccepted, nil, "")}}
			client := newStubbedClient(t, next, WithEndpoint(testCase.endpoint))

			err := client.Records.Delete(t.Context(), "z", "r")

			require.NoError(t, err)
			assert.Equal(t, "/a%2Fb/dns_zones/z/records/r", next.requests[0].URL.EscapedPath())
		})
	}
}

func TestRecordsUpdate_SendsOnlyWhatIsSet(t *testing.T) {
	cases := []struct {
		name     string
		change   models.RecordUpdate
		expected string
	}{
		{
			name:     "a TTL",
			change:   models.RecordUpdate{TTL: new(600)},
			expected: `{"dns_record":{"ttl":600}}`,
		},
		{
			name:     "a value",
			change:   models.RecordUpdate{Value: new("192.0.2.2")},
			expected: `{"dns_record":{"value":"192.0.2.2"}}`,
		},
		{
			name: "an empty value, a TTL of 0 and a priority of 0, which are set too",
			change: models.RecordUpdate{
				Value:    new(""),
				TTL:      new(0),
				Priority: new(0),
			},
			expected: `{"dns_record":{"value":"","ttl":0,"priority":0}}`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var body []byte
			client := newServerClient(t, func(w http.ResponseWriter, r *http.Request) {
				body, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusAccepted)
			})

			err := client.Records.Update(t.Context(), "z", "r", testCase.change)

			require.NoError(t, err)
			assert.JSONEq(t, testCase.expected, string(body))
		})
	}
}

func TestRecordsUpdate_AnUnknownIDIsNotFound(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	err := client.Records.Update(t.Context(), "z", "r", models.RecordUpdate{TTL: new(600)})

	assert.ErrorIs(t, err, ErrNotFound)
}

func TestRecordsCreate_ReturnsTheRecordAsTheAPIStoredIt(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"dns_record":{"id":"r","record_type":2,"name":"www","value":"target.example.org","ttl":14400,"site":null}}`)
	})
	sent := models.RecordCreate{
		Type:  models.TypeCNAME,
		Name:  "WWW.example.com.",
		Value: "target.example.org.",
	}

	actual, err := client.Records.Create(t.Context(), "z", sent)

	require.NoError(t, err)
	assert.Equal(t, "r", actual.ID)
	assert.Equal(t, "www", actual.Name)
	assert.Equal(t, "target.example.org", actual.Value)
	assert.Equal(t, 14400, actual.TTL)
}

func TestNew_TriesA5xxAgainAsItsOptionsSay(t *testing.T) {
	cases := []struct {
		name             string
		opts             []Option
		expectedRequests int
		expectedTime     time.Duration
	}{
		{
			name:             "three times from 200 milliseconds by default",
			expectedRequests: 4,
			expectedTime:     1400 * time.Millisecond,
		},
		{
			name:             "from another first wait",
			opts:             []Option{WithRetryWait(time.Second)},
			expectedRequests: 4,
			expectedTime:     7 * time.Second,
		},
		{
			name:             "another number of times",
			opts:             []Option{WithMaxRetries(1)},
			expectedRequests: 2,
			expectedTime:     200 * time.Millisecond,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				next := &recordingTransport{responses: []*http.Response{stubResponse(http.StatusServiceUnavailable, nil, "")}}
				client := newStubbedClient(t, next, testCase.opts...)
				retriesOf(t, client).randFloat = midpoint
				start := time.Now()

				_, err := client.Zones.Get(t.Context(), "z")

				require.Error(t, err)
				assert.Len(t, next.requests, testCase.expectedRequests)
				assert.Equal(t, testCase.expectedTime, time.Since(start))
			})
		})
	}
}

func TestCall_SaysWhenTheAPIAsksToWaitLongerThanTheClientDoes(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		expected string
	}{
		{
			name:     "after a 503",
			status:   http.StatusServiceUnavailable,
			expected: "superspace: GET /api/dns_zones/z: 503 Service Unavailable; the API asks to wait 1h0m0s, and the client waits at most 1m0s",
		},
		{
			name:     "after a 429",
			status:   http.StatusTooManyRequests,
			expected: "superspace: GET /api/dns_zones/z: 429 Too Many Requests; the API asks to wait 1h0m0s, and the client waits at most 11m0s",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var output bytes.Buffer
			next := &recordingTransport{responses: []*http.Response{
				stubResponse(testCase.status, http.Header{"Retry-After": {"3600"}}, ""),
			}}
			client := newStubbedClient(t, next, WithLogger(slog.New(slog.NewTextHandler(&output, nil))))

			_, err := client.Zones.Get(t.Context(), "z")

			require.EqualError(t, err, testCase.expected)
			assert.Len(t, next.requests, 1)
			assert.Contains(t, output.String(), `level=WARN msg="superspace request not tried again" call=1 method=GET path=/api/dns_zones/z reason="the API asks to wait 1h0m0s, and the client waits at most `)
		})
	}
}

func TestLogging_NumbersTheCallOnEveryLine(t *testing.T) {
	var output bytes.Buffer
	next := &recordingTransport{responses: []*http.Response{
		stubResponse(http.StatusServiceUnavailable, nil, ""),
		stubResponse(http.StatusAccepted, nil, ""),
	}}
	logger := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	client := newStubbedClient(t, next, WithLogger(logger), WithRetryWait(0))

	require.NoError(t, client.Records.Delete(t.Context(), "z", "r"))
	require.NoError(t, client.Records.Delete(t.Context(), "z", "r"))

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	require.Len(t, lines, 4)
	assert.Contains(t, lines[0], `msg="superspace request" call=1 method=DELETE path=/api/dns_zones/z/records/r attempt=1`)
	assert.Contains(t, lines[1], `level=WARN msg="superspace answered a 5xx, waiting" call=1 method=DELETE path=/api/dns_zones/z/records/r status=503 wait=0s`)
	assert.Contains(t, lines[2], `msg="superspace request" call=1 method=DELETE path=/api/dns_zones/z/records/r attempt=2`)
	assert.Contains(t, lines[3], `msg="superspace request" call=2 method=DELETE path=/api/dns_zones/z/records/r attempt=1`)
}

func TestCall_HidesTheKeyBeforeItCutsAnAnswer(t *testing.T) {
	body := fmt.Sprintf("%s%s", strings.Repeat("0", 297), testKey)
	client := newStubbedClient(t, &recordingTransport{responses: []*http.Response{stubResponse(http.StatusOK, nil, body)}})

	_, err := client.Zones.Get(t.Context(), "z")

	require.ErrorContains(t, err, "(hi...")
	assert.NotContains(t, err.Error(), testKey[:3])
}

func TestCall_TakesAnAnswerOfTheLargestSizeItReads(t *testing.T) {
	zone := `{"dns_zone":{"id":"z","dnssec":false,"records":[]}}`
	body := fmt.Sprintf("%s%s", zone, strings.Repeat(" ", answerLimit-len(zone)))
	client := newStubbedClient(t, &recordingTransport{responses: []*http.Response{stubResponse(http.StatusOK, nil, body)}})

	_, err := client.Zones.Get(t.Context(), "z")

	assert.NoError(t, err)
}

func TestNew_WaitsWithJitter(t *testing.T) {
	client, err := New(testKey)
	require.NoError(t, err)
	retries := retriesOf(t, client)

	first, second := retries.randFloat(), retries.randFloat()

	assert.NotEqual(t, first, second)
}
