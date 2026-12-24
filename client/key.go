package client

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// hidden stands in for the key wherever it is printed, logged or encoded.
const hidden = "(hidden)"

// apiKey gives the API key. A function prints as an address where fmt or a dump reaches it without
// asking its methods, as in an unexported field; the methods make fmt, slog and JSON show hidden.
type apiKey func() string

// keyOf returns key as an apiKey.
func keyOf(key string) apiKey {
	return func() string {
		return key
	}
}

// Format writes hidden for every fmt verb.
func (apiKey) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, hidden)
}

// MarshalJSON encodes hidden.
func (apiKey) MarshalJSON() ([]byte, error) {
	return json.Marshal(hidden)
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
	signed.Header.Set("Authorization", fmt.Sprintf("Bearer %s", k.key()))

	return k.next.RoundTrip(signed)
}

// onEndpoint reports whether address has the endpoint's scheme and host, the host in any case.
func onEndpoint(address, endpoint *url.URL) bool {
	return address.Scheme == endpoint.Scheme && strings.EqualFold(address.Host, endpoint.Host)
}
