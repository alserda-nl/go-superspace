package client

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// testKey is a made-up API key.
const testKey = "made-up-key"

// newTestClient makes a client whose requests go to transport, without retry waits.
func newTestClient(t *testing.T, transport http.RoundTripper) *Client {
	t.Helper()

	client, err := New(testKey, WithHTTPClient(&http.Client{Transport: transport}), WithRetryWait(0))
	require.NoError(t, err)

	return client
}

// newRetries returns the retries around next, waiting a millisecond after the first 5xx and without
// the jitter.
func newRetries(next http.RoundTripper, maxRetries int) *retryTransport {
	return &retryTransport{
		next:             next,
		turns:            newTurns(),
		maxRetries:       maxRetries,
		firstWait:        time.Millisecond,
		rateLimitTimeout: defaultRateLimitTimeout,
		randFloat:        midpoint,
	}
}

// midpoint pins the jitter to a factor of exactly 1.0 (0.8 + 0.4 * 0.5).
func midpoint() float64 {
	return 0.5
}

// roundTripFunc lets a function stand in for a transport.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// recordingTransport answers with its responses in turn, the last one again once they run out,
// and keeps every request and request body it got.
type recordingTransport struct {
	// responses are the answers it gives, in turn.
	responses []*http.Response
	// requests are the requests it got, in the order they came.
	requests []*http.Request
	// bodies are the bodies of the requests that had one.
	bodies []string
}

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		body, _ := io.ReadAll(req.Body)
		r.bodies = append(r.bodies, string(body))
	}
	r.requests = append(r.requests, req)

	response := r.responses[min(len(r.requests), len(r.responses))-1]
	response.Request = req

	return response, nil
}

// stubResponse is an answer with status, header, an empty one when it is nil, and body.
func stubResponse(status int, header http.Header, body string) *http.Response {
	if header == nil {
		header = http.Header{}
	}

	return &http.Response{
		StatusCode: status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}
