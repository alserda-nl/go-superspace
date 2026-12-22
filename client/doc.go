// Package client is a Go client for the Superspace DNS API: New makes a Client from an API key,
// its calls are grouped in Zones and Records, and every answer of 400 or above is an *APIError.
// After a 429 it tries the refused request again alone, for 11 minutes by default.
package client
