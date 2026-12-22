package client

import (
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAPIError(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body string
		status                  int
		messages                []string
		code, text, want        string
		notFound, unauthorized  bool
	}{
		{name: "a refusal", status: 422, contentType: "application/json", body: `{"errors":["Ttl must be greater than 29"]}`, messages: []string{"Ttl must be greater than 29"}, want: "superspace: GET /api/dns_zones/z: 422 Unprocessable Entity: Ttl must be greater than 29"},
		{name: "a text with a carriage return", status: 422, contentType: "application/json", body: `{"errors":["The domain name is not valid\r"]}`, messages: []string{"The domain name is not valid"}},
		{name: "two texts and a code", status: 422, contentType: "application/json", body: `{"errors":["Record type is not a number","Value is not a valid ip address"],"code":"record_type_not_allowed"}`, messages: []string{"Record type is not a number", "Value is not a valid ip address"}, code: "record_type_not_allowed", want: "superspace: GET /api/dns_zones/z: 422 Unprocessable Entity: Record type is not a number; Value is not a valid ip address (record_type_not_allowed)"},
		{name: "a body without the wrapper", status: 400, contentType: "application/json", body: `{"status":400,"error":"Bad Request"}`, messages: []string{"Bad Request"}, want: "superspace: GET /api/dns_zones/z: 400 Bad Request"},
		{name: "a refused key", status: 401, contentType: "text/plain", body: "HTTP Token: Access denied.\n", text: "HTTP Token: Access denied.", unauthorized: true},
		{name: "an unknown ID", status: 404, contentType: "text/html", notFound: true, want: "superspace: GET /api/dns_zones/z: 404 Not Found"},
		{name: "an unknown ID with white space", status: 404, contentType: "text/html", body: "\n", notFound: true},
		{name: "an unknown path", status: 404, contentType: "application/json", body: `{"status":404,"error":"Not Found"}`, messages: []string{"Not Found"}},
		{name: "a 404 of an unknown shape", status: 404, contentType: "application/json", body: `{}`, text: "{}"},
		{name: "a 404 page", status: 404, contentType: "text/html", body: "<html>gone</html>", text: "<html>gone</html>"},
		{name: "no access", status: 403, contentType: "application/json", body: `{"errors":["Not Authorized"]}`, messages: []string{"Not Authorized"}},
		{name: "too many requests", status: 429, want: "superspace: GET /api/dns_zones/z: 429 Too Many Requests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newServerClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}, WithMaxRetries(0))

			_, err := client.Zones.Get(t.Context(), "z")

			var actual *APIError
			require.ErrorAs(t, err, &actual)
			assert.Equal(t, &APIError{
				Method:     http.MethodGet,
				Path:       "/api/dns_zones/z",
				StatusCode: tc.status,
				Messages:   tc.messages,
				Code:       tc.code,
				Text:       tc.text,
				Attempts:   1,
			}, actual)
			assert.Equal(t, tc.notFound, errors.Is(err, ErrNotFound), "errors.Is(err, ErrNotFound)")
			assert.Equal(t, tc.unauthorized, errors.Is(err, ErrUnauthorized), "errors.Is(err, ErrUnauthorized)")
			if tc.want != "" {
				assert.EqualError(t, err, tc.want)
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
