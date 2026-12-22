package client

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

// hidden stands in for the key wherever it is printed, logged or encoded.
const hidden = "(hidden)"

// apiKey is the API key. Printing it with fmt, logging it with slog or encoding it as JSON hides it.
type apiKey string

// Format writes the stand-in for every fmt verb.
func (apiKey) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, hidden)
}

// MarshalJSON encodes the stand-in.
func (apiKey) MarshalJSON() ([]byte, error) {
	return json.Marshal(hidden)
}

// LogValue makes slog log the stand-in.
func (apiKey) LogValue() slog.Value {
	return slog.StringValue(hidden)
}

// keyTransport adds the key to the requests for the endpoint, and to no other.
type keyTransport struct {
	next     http.RoundTripper
	endpoint *url.URL
	key      apiKey
}

// RoundTrip sends a copy of req with the key as a bearer token when req goes to the endpoint.
func (k *keyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !onEndpoint(req.URL, k.endpoint) {
		return k.next.RoundTrip(req)
	}

	signed := req.Clone(req.Context())
	signed.Header.Set("Authorization", "Bearer "+string(k.key))

	return k.next.RoundTrip(signed)
}

// onEndpoint reports whether address has the endpoint's scheme and host, the host in any case.
func onEndpoint(address, endpoint *url.URL) bool {
	return address.Scheme == endpoint.Scheme && strings.EqualFold(address.Host, endpoint.Host)
}
