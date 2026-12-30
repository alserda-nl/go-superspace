package client

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/alserda-nl/go-superspace/models"
)

func TestAPIError(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		messages    []string
		code        string
		text        string
		notFound    bool
		// unauthorized says the error matches ErrUnauthorized.
		unauthorized bool
		// expected is the error's text, not looked at when empty.
		expected string
	}{
		{
			name:        "a refusal",
			status:      http.StatusUnprocessableEntity,
			contentType: "application/json",
			body:        `{"errors":["Ttl must be greater than 29"]}`,
			messages:    []string{"Ttl must be greater than 29"},
			expected:    "superspace: GET /api/dns_zones/z: 422 Unprocessable Entity: Ttl must be greater than 29",
		},
		{
			name:        "a text with a carriage return",
			status:      http.StatusUnprocessableEntity,
			contentType: "application/json",
			body:        `{"errors":["The domain name is not valid\r"]}`,
			messages:    []string{"The domain name is not valid"},
		},
		{
			name:        "two texts and a code",
			status:      http.StatusUnprocessableEntity,
			contentType: "application/json",
			body:        `{"errors":["Record type is not a number","Value is not a valid ip address"],"code":"record_type_not_allowed"}`,
			messages:    []string{"Record type is not a number", "Value is not a valid ip address"},
			code:        "record_type_not_allowed",
			expected:    "superspace: GET /api/dns_zones/z: 422 Unprocessable Entity: Record type is not a number; Value is not a valid ip address (record_type_not_allowed)",
		},
		{
			name:        "texts and a single text, of which the texts count",
			status:      http.StatusUnprocessableEntity,
			contentType: "application/json",
			body:        `{"errors":["Value can't be blank"],"error":"Unprocessable"}`,
			messages:    []string{"Value can't be blank"},
		},
		{
			name:        "a body without the wrapper",
			status:      http.StatusBadRequest,
			contentType: "application/json",
			body:        `{"status":400,"error":"Bad Request"}`,
			messages:    []string{"Bad Request"},
			expected:    "superspace: GET /api/dns_zones/z: 400 Bad Request",
		},
		{
			name:         "a refused key",
			status:       http.StatusUnauthorized,
			contentType:  "text/plain",
			body:         "HTTP Token: Access denied.\n",
			text:         "HTTP Token: Access denied.",
			unauthorized: true,
			expected:     "superspace: GET /api/dns_zones/z: 401 Unauthorized: HTTP Token: Access denied.: the API key was refused",
		},
		{
			name:        "an unknown ID",
			status:      http.StatusNotFound,
			contentType: "text/html",
			notFound:    true,
			expected:    "superspace: GET /api/dns_zones/z: 404 Not Found: the API does not know an ID in this path, or by its documentation the key cannot reach it, or the endpoint ENDPOINT is wrong",
		},
		{
			name:        "an unknown ID with white space",
			status:      http.StatusNotFound,
			contentType: "text/html",
			body:        "\n",
			notFound:    true,
		},
		{
			name:        "a 404 with a text of its own",
			status:      http.StatusNotFound,
			contentType: "application/json",
			body:        `{"errors":["Zone is locked"]}`,
			messages:    []string{"Zone is locked"},
			expected:    "superspace: GET /api/dns_zones/z: 404 Not Found: Zone is locked",
		},
		{
			name:        "an unknown path",
			status:      http.StatusNotFound,
			contentType: "application/json",
			body:        `{"status":404,"error":"Not Found"}`,
			messages:    []string{"Not Found"},
			expected:    "superspace: GET /api/dns_zones/z: 404 Not Found: the API does not know this path; check the endpoint ENDPOINT",
		},
		{
			name:        "a 404 of an unknown shape",
			status:      http.StatusNotFound,
			contentType: "application/json",
			body:        `{}`,
			text:        "{}",
			expected:    "superspace: GET /api/dns_zones/z: 404 Not Found: {}",
		},
		{
			name:        "a 404 page",
			status:      http.StatusNotFound,
			contentType: "text/html",
			body:        "<html>gone</html>",
			text:        "<html>gone</html>",
			expected:    "superspace: GET /api/dns_zones/z: 404 Not Found: <html>gone</html>: the API does not know this path; check the endpoint ENDPOINT",
		},
		{
			name:        "no access",
			status:      http.StatusForbidden,
			contentType: "application/json",
			body:        `{"errors":["Not Authorized"]}`,
			messages:    []string{"Not Authorized"},
		},
		{
			name:     "too many requests",
			status:   http.StatusTooManyRequests,
			expected: "superspace: GET /api/dns_zones/z: 429 Too Many Requests",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", testCase.contentType)
				w.WriteHeader(testCase.status)
				_, _ = io.WriteString(w, testCase.body)
			}, WithMaxRetries(0))

			_, err := client.Zones.Get(t.Context(), "z")

			var actual *APIError
			require.ErrorAs(t, err, &actual)
			assert.Equal(t, &APIError{
				Method:     http.MethodGet,
				Path:       "/api/dns_zones/z",
				StatusCode: testCase.status,
				Messages:   testCase.messages,
				Code:       testCase.code,
				Text:       testCase.text,
				Attempts:   1,
				endpoint:   schemeHostAndPath(client.endpoint),
			}, actual)
			assert.Equal(t, testCase.notFound, errors.Is(err, ErrNotFound), "errors.Is(err, ErrNotFound)")
			assert.Equal(t, testCase.unauthorized, errors.Is(err, ErrUnauthorized), "errors.Is(err, ErrUnauthorized)")
			if testCase.expected != "" {
				assert.EqualError(t, err, strings.ReplaceAll(testCase.expected, "ENDPOINT", schemeHostAndPath(client.endpoint)))
			}
		})
	}
}

func TestAPIError_SaysHowManyAttempts(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}, WithMaxRetries(2), WithRetryWait(0))

	_, err := client.Zones.Get(t.Context(), "z")

	assert.EqualError(t, err, "superspace: GET /api/dns_zones/z: 503 Service Unavailable (after 3 attempts)")
}

func TestAPIError_ShowsThreeHundredCharactersOfAPageOnOneLine(t *testing.T) {
	client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprintf(w, "<html>\n<body>\n%s", strings.Repeat("é", 400))
	}, WithMaxRetries(0))

	_, err := client.Zones.Get(t.Context(), "z")

	assert.EqualError(t, err, fmt.Sprintf("superspace: GET /api/dns_zones/z: 502 Bad Gateway: <html> <body> %s...", strings.Repeat("é", 286)))
}

func TestAPIError_SaysWhenACreateMayBeStored(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		expected string
	}{
		{
			name:     "a 300, which is no refusal",
			status:   http.StatusMultipleChoices,
			expected: "superspace: POST /api/dns_zones/z/records: 300 Multiple Choices; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:     "a 422, which refuses it",
			status:   http.StatusUnprocessableEntity,
			expected: "superspace: POST /api/dns_zones/z/records: 422 Unprocessable Entity",
		},
		{
			name:     "a 429, which refuses it",
			status:   http.StatusTooManyRequests,
			expected: "superspace: POST /api/dns_zones/z/records: 429 Too Many Requests",
		},
		{
			name:     "a 500",
			status:   http.StatusInternalServerError,
			expected: "superspace: POST /api/dns_zones/z/records: 500 Internal Server Error; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:     "a 501, which says the API cannot do it",
			status:   http.StatusNotImplemented,
			expected: "superspace: POST /api/dns_zones/z/records: 501 Not Implemented",
		},
		{
			name:     "a 520, which a proxy can give for a server that did not answer it",
			status:   520,
			expected: "superspace: POST /api/dns_zones/z/records: 520; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:     "a 502",
			status:   http.StatusBadGateway,
			expected: "superspace: POST /api/dns_zones/z/records: 502 Bad Gateway; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:     "a 503",
			status:   http.StatusServiceUnavailable,
			expected: "superspace: POST /api/dns_zones/z/records: 503 Service Unavailable; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:     "a 504",
			status:   http.StatusGatewayTimeout,
			expected: "superspace: POST /api/dns_zones/z/records: 504 Gateway Timeout; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			requests := 0
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.WriteHeader(testCase.status)
			}, WithRateLimitTimeout(0))

			_, err := client.Records.Create(t.Context(), "z", models.RecordCreate{})

			assert.EqualError(t, err, testCase.expected)
			assert.Equal(t, strings.Contains(testCase.expected, ErrMaybeStored.Error()), errors.Is(err, ErrMaybeStored), "errors.Is(err, ErrMaybeStored)")
			assert.Equal(t, 1, requests)
		})
	}
}

func TestAPIError_PutsItsPartsInOneOrder(t *testing.T) {
	err := &APIError{
		Method:     http.MethodPost,
		Path:       "/api/dns_zones/z/records",
		StatusCode: http.StatusServiceUnavailable,
		Messages:   []string{"busy", "try later"},
		Code:       "overloaded",
		Attempts:   2,
		note:       "the API asks to wait 2m0s, and the client waits at most 1m0s",
		cause:      io.ErrUnexpectedEOF,
	}

	assert.EqualError(t, err, "superspace: POST /api/dns_zones/z/records: 503 Service Unavailable: busy; try later: unexpected EOF (overloaded) (after 2 attempts); the API asks to wait 2m0s, and the client waits at most 1m0s; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again")
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.ErrorIs(t, err, ErrMaybeStored)
}

func TestWithoutURL_DropsTheLayersOnTop(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		expected string
	}{
		{
			name: "one layer inside another",
			err: &url.Error{
				Op:  "Get",
				URL: "https://api.example.com/api?page=secret",
				Err: &url.Error{
					Op:  "Get",
					URL: "https://api.example.com/api?page=secret",
					Err: io.ErrUnexpectedEOF,
				},
			},
			expected: "unexpected EOF",
		},
		{
			name: "a layer without an error inside",
			err: &url.Error{
				Op:  "Get",
				URL: "https://api.example.com/api?page=secret",
			},
			expected: "Get failed",
		},
		{
			name:     "an error without an address",
			err:      io.ErrUnexpectedEOF,
			expected: "unexpected EOF",
		},
		{
			name: "a layer inside what the error wraps, such as a caller's own cause",
			err: fmt.Errorf("context canceled: %w", &url.Error{
				Op:  "Get",
				URL: "https://other.example.com/",
				Err: io.EOF,
			}),
			expected: `context canceled: Get "https://other.example.com/": EOF`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			actual := withoutURL(testCase.err)

			assert.EqualError(t, actual, testCase.expected)
		})
	}
}

func TestAPIError_PrintsItsMessagesShortenedAndWithoutControlCharacters(t *testing.T) {
	message := fmt.Sprintf("a\nb\tc\x1b[31md %s", strings.Repeat("x", 1000))
	apiErr := &APIError{
		Method:     http.MethodGet,
		Path:       "/api/dns_zones",
		StatusCode: http.StatusUnprocessableEntity,
		Messages:   []string{message},
	}

	actual := apiErr.Error()

	expected := fmt.Sprintf("superspace: GET /api/dns_zones: 422 Unprocessable Entity: a b c [31md %s...", strings.Repeat("x", textShown-12))
	assert.Equal(t, expected, actual)
	assert.Equal(t, []string{message}, apiErr.Messages)
}

func TestAPIError_SaysWhenAChangeOrADeleteMayBeCarriedOut(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		status   int
		expected string
	}{
		{
			name:     "a change answered 503",
			method:   http.MethodPatch,
			status:   http.StatusServiceUnavailable,
			expected: "superspace: PATCH /p: 503 Service Unavailable; the API may have carried this out",
		},
		{
			name:     "a delete answered 500",
			method:   http.MethodDelete,
			status:   http.StatusInternalServerError,
			expected: "superspace: DELETE /p: 500 Internal Server Error; the API may have carried this out",
		},
		{
			name:     "a change that was refused",
			method:   http.MethodPatch,
			status:   http.StatusUnprocessableEntity,
			expected: "superspace: PATCH /p: 422 Unprocessable Entity",
		},
		{
			name:     "a delete the API does not do",
			method:   http.MethodDelete,
			status:   http.StatusNotImplemented,
			expected: "superspace: DELETE /p: 501 Not Implemented",
		},
		{
			name:     "a read answered 503",
			method:   http.MethodGet,
			status:   http.StatusServiceUnavailable,
			expected: "superspace: GET /p: 503 Service Unavailable",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := &APIError{
				Method:     testCase.method,
				Path:       "/p",
				StatusCode: testCase.status,
			}

			assert.EqualError(t, err, testCase.expected)
			assert.NotErrorIs(t, err, ErrMaybeStored)
		})
	}
}

func TestAPIError_SaysThatAnEarlierAttemptMayHaveRemovedTheRecord(t *testing.T) {
	cases := []struct {
		name  string
		first int
		// change says the call is a PATCH, a DELETE otherwise.
		change   bool
		expected string
	}{
		{
			name:     "the earlier attempt was answered 503",
			first:    http.StatusServiceUnavailable,
			expected: "; an earlier attempt may have removed it",
		},
		{
			name:     "the earlier attempt was refused with a 429",
			first:    http.StatusTooManyRequests,
			expected: "",
		},
		{
			name:     "a change, which removes no record",
			first:    http.StatusServiceUnavailable,
			change:   true,
			expected: "; the API may have carried this out",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				answers := []*http.Response{
					stubResponse(testCase.first, nil, ""),
					stubResponse(http.StatusNotFound, nil, ""),
				}
				client := newStubbedClient(t, &recordingTransport{responses: answers}, WithRetryWait(0))

				method := http.MethodDelete
				if testCase.change {
					method = http.MethodPatch
				}

				err := client.callWithoutResult(t.Context(), method, strings.Split("dns_zones/z/records/r", "/"), nil)

				require.ErrorIs(t, err, ErrNotFound)
				assert.EqualError(t, err, fmt.Sprintf("superspace: %s /api/dns_zones/z/records/r: 404 Not Found: the API does not know an ID in this path, or by its documentation the key cannot reach it, or the endpoint https://api.example.com/api is wrong (after 2 attempts)%s", method, testCase.expected))
			})
		})
	}
}

func TestAPIError_SaysThatAChangeAnsweredA5xxMayBeCarriedOut(t *testing.T) {
	cases := []struct {
		name string
		// statuses are the answers in turn; an attempt after the last one gets no connection.
		statuses []int
		expected string
	}{
		{
			name:     "503, then a refused connection",
			statuses: []int{http.StatusServiceUnavailable},
			expected: "attempt 2, after a 503: dial tcp: connection refused; the API may have carried this out",
		},
		{
			name:     "503, then 429 until the client gives up",
			statuses: []int{http.StatusServiceUnavailable, http.StatusTooManyRequests},
			expected: "429 Too Many Requests (after 2 attempts); the API asks to wait 1h0m0s, and the client waits at most 11m0s; the API may have carried this out",
		},
		{
			name:     "503, then 422",
			statuses: []int{http.StatusServiceUnavailable, http.StatusUnprocessableEntity},
			expected: "422 Unprocessable Entity (after 2 attempts); the API may have carried this out",
		},
		{
			name:     "501, which says the API cannot do it",
			statuses: []int{http.StatusNotImplemented},
			expected: "501 Not Implemented",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			for _, method := range []string{http.MethodPatch, http.MethodDelete} {
				synctest.Test(t, func(t *testing.T) {
					attempts := 0
					client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
						if attempts == len(testCase.statuses) {
							return nil, refusedDial()
						}
						status := testCase.statuses[attempts]
						attempts++
						header := http.Header{}
						if status == http.StatusTooManyRequests {
							header.Set("Retry-After", "3600")
						}

						return stubResponse(status, header, ""), nil
					}), WithRetryWait(0))

					err := client.callWithoutResult(t.Context(), method, []string{"dns_zones"}, nil)

					require.Error(t, err)
					assert.Contains(t, err.Error(), testCase.expected)
					assert.Equal(t, strings.HasSuffix(testCase.expected, maybeCarriedOut), strings.Contains(err.Error(), maybeCarriedOut))
				})
			}
		})
	}
}

func TestAPIError_PrintsItsCodeShortened(t *testing.T) {
	code := fmt.Sprintf("a\nb\x1b%s", strings.Repeat("x", 5000))
	apiErr := &APIError{
		Method:     http.MethodGet,
		Path:       "/p",
		StatusCode: http.StatusUnprocessableEntity,
		Code:       code,
	}

	actual := apiErr.Error()

	assert.Equal(t, fmt.Sprintf("superspace: GET /p: 422 Unprocessable Entity (a b %s...)", strings.Repeat("x", textShown-4)), actual)
	assert.Equal(t, code, apiErr.Code)
}

func TestShorten_CutsOnlyATextLongerThanItShows(t *testing.T) {
	whole := strings.Repeat("x", textShown)

	actual := shorten(whole)
	cut := shorten(fmt.Sprintf("%sy", whole))

	assert.Equal(t, whole, actual)
	assert.Equal(t, fmt.Sprintf("%s...", whole), cut)
}
