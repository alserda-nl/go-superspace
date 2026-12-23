// Package client is a Go client for the Superspace DNS API: New makes a Client from an API key,
// its calls are grouped in Zones and Records, and an answer that is no success is an *APIError.
// After a 429 it tries the refused request again alone; see WithRateLimitTimeout.
package client
