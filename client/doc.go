// Package client is a Go client for the Superspace DNS API: New makes a Client from an API key,
// its calls are grouped in Zones and Records, and an answer that is no success is an *APIError.
// After a 429 the Client holds back its other requests while it tries the refused one again; see
// WithRateLimitTimeout.
package client
