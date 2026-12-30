package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/alserda-nl/go-superspace/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetryTransport_TriesAgainWhatTheAnswerAllows(t *testing.T) {
	type testCase struct {
		name             string
		method           string
		statuses         []int
		expectedStatus   int
		expectedAttempts int
	}

	cases := make([]testCase, 0, 21)
	cases = append(cases,
		testCase{
			name:             "a POST after a 429",
			method:           http.MethodPost,
			statuses:         []int{429, 200},
			expectedStatus:   http.StatusOK,
			expectedAttempts: 2,
		},
		testCase{
			name:             "nothing after a 404",
			method:           http.MethodGet,
			statuses:         []int{404, 200},
			expectedStatus:   http.StatusNotFound,
			expectedAttempts: 1,
		},
	)
	for _, status := range []int{501, 505, 520} {
		cases = append(cases, testCase{
			name:             fmt.Sprintf("nothing after a %d, which another attempt does not change", status),
			method:           http.MethodGet,
			statuses:         []int{status, 200},
			expectedStatus:   status,
			expectedAttempts: 1,
		})
	}
	for _, status := range []int{500, 502, 503, 504} {
		for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
			cases = append(cases, testCase{
				name:             fmt.Sprintf("a %s after a %d", method, status),
				method:           method,
				statuses:         []int{status, 200},
				expectedStatus:   http.StatusOK,
				expectedAttempts: 2,
			})
		}

		cases = append(cases, testCase{
			name:             fmt.Sprintf("a POST not after a %d, which can come after the record was stored", status),
			method:           http.MethodPost,
			statuses:         []int{status, 200},
			expectedStatus:   status,
			expectedAttempts: 1,
		})
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				responses := make([]*http.Response, 0, len(testCase.statuses))
				for _, status := range testCase.statuses {
					responses = append(responses, stubResponse(status, nil, ""))
				}
				next := &recordingTransport{responses: responses}
				request, err := http.NewRequestWithContext(t.Context(), testCase.method, "https://control.superspace.nl/api/dns_zones/z", nil)
				require.NoError(t, err)

				response, err := newRetries(next, 4).RoundTrip(request)

				require.NoError(t, err)
				assert.Equal(t, testCase.expectedStatus, response.StatusCode, "RoundTrip(%s) answering %v returned the wrong answer", testCase.method, testCase.statuses)
				assert.Len(t, next.requests, testCase.expectedAttempts, "RoundTrip(%s) answering %v sent the wrong number of attempts", testCase.method, testCase.statuses)
			})
		})
	}
}

func TestRetryTransport_A429DoesNotCountAsARetryAfterA5xx(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		responses := make([]*http.Response, 0, 7)
		for _, status := range []int{429, 503, 429, 429, 503, 429, 200} {
			responses = append(responses, stubResponse(status, nil, ""))
		}
		next := &recordingTransport{responses: responses}
		request, err := http.NewRequest(http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
		require.NoError(t, err)

		response, err := newRetries(next, 2).RoundTrip(request)
		require.NoError(t, err)

		assert.Equal(t, http.StatusOK, response.StatusCode)
		assert.Len(t, next.requests, 7)
	})
}

func TestRetryTransport_StopsAfterMaxRetries(t *testing.T) {
	next := &recordingTransport{responses: []*http.Response{stubResponse(http.StatusServiceUnavailable, nil, "")}}
	request, err := http.NewRequest(http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
	require.NoError(t, err)

	response, err := newRetries(next, 2).RoundTrip(request)
	require.NoError(t, err)

	assert.Equal(t, http.StatusServiceUnavailable, response.StatusCode)
	assert.Len(t, next.requests, 3)
}

func TestRetryTransport_NumbersTheAttemptsAndSendsTheBodyAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		next := &recordingTransport{responses: []*http.Response{
			stubResponse(http.StatusTooManyRequests, nil, ""),
			stubResponse(http.StatusServiceUnavailable, nil, ""),
			stubResponse(http.StatusOK, nil, ""),
		}}
		request, err := http.NewRequest(http.MethodPatch, "https://control.superspace.nl/api/dns_zones/z", strings.NewReader(`{"a": 1}`))
		require.NoError(t, err)

		_, err = newRetries(next, 3).RoundTrip(request)
		require.NoError(t, err)

		assert.Equal(t, []string{`{"a": 1}`, `{"a": 1}`, `{"a": 1}`}, next.bodies)
		for i, sent := range next.requests {
			assert.Equal(t, i+1, attemptOf(sent), "the number of attempt %d", i+1)
		}
	})
}

func TestRetryTransport_ReturnsTheAnswerWhenTheBodyCannotBeSentAgain(t *testing.T) {
	cases := []struct {
		name    string
		getBody func() (io.ReadCloser, error)
	}{
		{
			name:    "no way to read it again",
			getBody: nil,
		},
		{
			name: "reading it again fails",
			getBody: func() (io.ReadCloser, error) {
				return nil, errors.New("gone")
			},
		},
	}

	for _, testCase := range cases {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
			t.Run(fmt.Sprintf("%s after a %d", testCase.name, status), func(t *testing.T) {
				next := &recordingTransport{responses: []*http.Response{stubResponse(status, nil, "")}}
				request, err := http.NewRequest(http.MethodPatch, "https://control.superspace.nl/api/dns_zones/z", io.MultiReader(strings.NewReader("{}")))
				require.NoError(t, err)
				request.GetBody = testCase.getBody

				response, err := newRetries(next, 3).RoundTrip(request)
				require.NoError(t, err)

				assert.Equal(t, status, response.StatusCode, "RoundTrip should return the %d at once (%s)", status, testCase.name)
				assert.Len(t, next.requests, 1, "RoundTrip should send one attempt (%s)", testCase.name)
			})
		}
	}
}

func TestRetryTransport_DoesNotTryAConnectionErrorAgain(t *testing.T) {
	attempts := 0
	next := roundTripFunc(func(*http.Request) (*http.Response, error) {
		attempts++
		return nil, errors.New("connection refused")
	})
	request, err := http.NewRequest(http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
	require.NoError(t, err)

	_, err = newRetries(next, 3).RoundTrip(request)

	assert.EqualError(t, err, "connection refused")
	assert.Equal(t, 1, attempts)
}

func TestRetryTransport_StopsWaitingWhenTheContextEnds(t *testing.T) {
	stopped := errors.New("the run was stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	next := roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel(stopped)

		return stubResponse(http.StatusServiceUnavailable, nil, ""), nil
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
	require.NoError(t, err)

	retries := newRetries(next, 3)
	retries.firstWait = time.Hour

	_, err = retries.RoundTrip(request)

	assert.ErrorIs(t, err, stopped)
	assert.ErrorIs(t, err, context.Canceled)
	assert.EqualError(t, err, "waiting 5s to send it again after a 503: context canceled: the run was stopped")
}

func TestRetryTransport_ClosesTheBodyItWouldSendAgainWhenTheWaitEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	next := roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel()

		return stubResponse(http.StatusServiceUnavailable, nil, ""), nil
	})
	again := &closableBody{Reader: strings.NewReader("{}")}
	request, err := http.NewRequestWithContext(ctx, http.MethodPatch, "https://control.superspace.nl/api/dns_zones/z/records/r", strings.NewReader("{}"))
	require.NoError(t, err)
	request.GetBody = func() (io.ReadCloser, error) {
		return again, nil
	}
	retries := newRetries(next, 3)
	retries.firstWait = time.Hour

	_, err = retries.RoundTrip(request)

	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, again.closed.Load())
}

func TestRetryTransport_ARetryAfterThatAsksForNothingKeepsTheBackoff(t *testing.T) {
	cases := []struct {
		name   string
		header http.Header
	}{
		{
			name: "no header",
		},
		{
			name:   "a Retry-After of 0",
			header: http.Header{"Retry-After": {"0"}},
		},
		{
			name:   "a date already past",
			header: http.Header{"Retry-After": {"Thu, 01 Jan 1970 00:00:00 GMT"}},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var actual []time.Duration
				retries := newRetries(roundTripFunc(func(*http.Request) (*http.Response, error) {
					actual = append(actual, time.Since(start))
					return stubResponse(http.StatusServiceUnavailable, testCase.header, ""), nil
				}), 3)
				retries.firstWait = 200 * time.Millisecond
				request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
				require.NoError(t, err)

				response, err := retries.RoundTrip(request)
				require.NoError(t, err)
				require.NoError(t, response.Body.Close())

				assert.Equal(t, []time.Duration{0, 200 * time.Millisecond, 600 * time.Millisecond, 1400 * time.Millisecond}, actual)
			})
		})
	}
}

func TestRetryTransport_ReturnsTheAnswerAtOnceAfterALongRetryAfter(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		retryAfter string
	}{
		{
			name:       "a 503 with 61 seconds",
			status:     http.StatusServiceUnavailable,
			retryAfter: "61",
		},
		{
			name:       "a 503 with more seconds than a time.Duration holds",
			status:     http.StatusServiceUnavailable,
			retryAfter: "9223372037",
		},
		{
			name:       "a 503 with a date two minutes away",
			status:     http.StatusServiceUnavailable,
			retryAfter: time.Now().Add(2 * time.Minute).UTC().Format(http.TimeFormat),
		},
		{
			name:       "a 429 with a second more than the rate limit timeout",
			status:     http.StatusTooManyRequests,
			retryAfter: "661",
		},
		{
			name:       "a 429 with more seconds than a time.Duration holds",
			status:     http.StatusTooManyRequests,
			retryAfter: "9223372037",
		},
		{
			name:       "a 429 with a date twelve minutes away",
			status:     http.StatusTooManyRequests,
			retryAfter: time.Now().Add(12 * time.Minute).UTC().Format(http.TimeFormat),
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			next := &recordingTransport{responses: []*http.Response{
				stubResponse(testCase.status, http.Header{"Retry-After": {testCase.retryAfter}}, ""),
				stubResponse(http.StatusOK, nil, ""),
			}}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
			require.NoError(t, err)

			response, err := newRetries(next, 3).RoundTrip(request)
			require.NoError(t, err)

			assert.Equal(t, testCase.status, response.StatusCode, "RoundTrip should return %s at once", testCase.name)
			assert.Len(t, next.requests, 1, "RoundTrip should send one attempt after %s", testCase.name)
		})
	}
}

func TestRetryTransport_WaitsARetryAfterOfAMinute(t *testing.T) {
	next := &recordingTransport{responses: []*http.Response{
		stubResponse(http.StatusServiceUnavailable, http.Header{"Retry-After": {"60"}}, ""),
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
	require.NoError(t, err)

	_, err = newRetries(next, 3).RoundTrip(request)

	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.EqualError(t, err, "waiting 1m6s to send it again after a 503: context deadline exceeded", "a minute, and a tenth on top at the midpoint")
}

func TestRetryTransport_NamesALaterAttemptThatGotNoAnswer(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprintf("after a %d", status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				client := newTestClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
					attempts++
					if attempts == 1 {
						return stubResponse(status, nil, ""), nil
					}

					// A transport that is an http.Client of its own wraps its error in a *url.Error.
					return nil, &url.Error{
						Op:  "Get",
						URL: req.URL.String(),
						Err: io.EOF,
					}
				}))

				err := client.callWithoutResult(t.Context(), http.MethodGet, []string{"dns_zones"}, nil)

				assert.ErrorIs(t, err, io.EOF)
				assert.EqualError(t, err, fmt.Sprintf("superspace: GET /api/dns_zones: attempt 2, after a %d: the connection closed before an answer came: EOF", status))
			})
		})
	}
}

func TestRetryTransport_ServerErrorWait(t *testing.T) {
	retries := newRetries(nil, 3)
	retries.firstWait = 200 * time.Millisecond

	cases := []struct {
		name       string
		retry      int
		retryAfter string
		expected   time.Duration
		// tooLong says the answer asks for more than the retries wait.
		tooLong bool
	}{
		{
			name:     "the first wait",
			retry:    1,
			expected: 200 * time.Millisecond,
		},
		{
			name:     "doubled per retry",
			retry:    3,
			expected: 800 * time.Millisecond,
		},
		{
			name:     "capped at five seconds",
			retry:    10,
			expected: 5 * time.Second,
		},
		{
			name:     "capped when the doubling overflows",
			retry:    70,
			expected: 5 * time.Second,
		},
		{
			name:       "Retry-After in seconds wins, with a tenth on top at the midpoint",
			retry:      1,
			retryAfter: "7",
			expected:   7700 * time.Millisecond,
		},
		{
			name:       "a Retry-After shorter than the backoff leaves the backoff",
			retry:      4,
			retryAfter: "1",
			expected:   1600 * time.Millisecond,
		},
		{
			name:       "a Retry-After of a minute is waited for",
			retry:      1,
			retryAfter: "60",
			expected:   66 * time.Second,
		},
		{
			name:       "a Retry-After of more than a minute is not",
			retry:      1,
			retryAfter: "61",
			expected:   61 * time.Second,
			tooLong:    true,
		},
		{
			name:       "a Retry-After date in the past leaves the client's own wait",
			retry:      1,
			retryAfter: "Wed, 21 Oct 2015 07:28:00 GMT",
			expected:   200 * time.Millisecond,
		},
		{
			name:       "a Retry-After below zero is ignored",
			retry:      1,
			retryAfter: "-5",
			expected:   200 * time.Millisecond,
		},
		{
			name:       "a Retry-After that is neither is ignored",
			retry:      1,
			retryAfter: "soon",
			expected:   200 * time.Millisecond,
		},
		{
			name:       "a Retry-After too long for a time.Duration is its longest",
			retry:      1,
			retryAfter: "9223372037",
			expected:   time.Duration(mostSeconds) * time.Second,
			tooLong:    true,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			response := stubResponse(http.StatusServiceUnavailable, http.Header{"Retry-After": {testCase.retryAfter}}, "")

			actual, inTime := retries.serverErrorWait(testCase.retry, response)

			assert.Equal(t, testCase.expected, actual, "serverErrorWait(%d, Retry-After %q)", testCase.retry, testCase.retryAfter)
			assert.Equal(t, !testCase.tooLong, inTime)
		})
	}
}

func TestRetryTransport_WaitsNothingWithAZeroFirstWait(t *testing.T) {
	retries := newRetries(nil, 3)
	retries.firstWait = 0
	response := stubResponse(http.StatusServiceUnavailable, nil, "")

	for retry := 1; retry <= 3; retry++ {
		actual, _ := retries.serverErrorWait(retry, response)

		assert.Zero(t, actual, "serverErrorWait(%d) with a zero first wait", retry)
	}
}

func TestRetryTransport_WaitsWithinTwentyPercent(t *testing.T) {
	retries := newRetries(nil, 3)
	retries.firstWait = time.Second

	cases := []struct {
		name string
		wait func() time.Duration
	}{
		{
			name: "after a 503",
			wait: func() time.Duration {
				wait, _ := retries.serverErrorWait(1, stubResponse(http.StatusServiceUnavailable, nil, ""))

				return wait
			},
		},
		{
			name: "after a 429",
			wait: func() time.Duration {
				wait, _ := retries.refusalWait(time.Time{})

				return wait
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			retries.randFloat = func() float64 {
				return 0
			}
			shortest := testCase.wait()

			retries.randFloat = func() float64 {
				return 0.999999
			}
			longest := testCase.wait()

			assert.Equal(t, 800*time.Millisecond, shortest, "the shortest first wait %s", testCase.name)
			assert.Equal(t, 1200*time.Millisecond, longest, "the longest first wait %s, in whole milliseconds", testCase.name)
		})
	}
}

func TestRetryAfter_ReadsAFutureDate(t *testing.T) {
	date := time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)

	actual := retryAfter(date)

	assert.InDelta(t, float64(time.Minute), float64(actual), float64(2*time.Second))
}

func TestRetryTransport_CapsALongFirstWait(t *testing.T) {
	retries := newRetries(nil, 3)
	retries.firstWait = 10 * time.Second

	actual, _ := retries.serverErrorWait(1, stubResponse(http.StatusServiceUnavailable, nil, ""))

	assert.Equal(t, 5*time.Second, actual, "serverErrorWait(1) with a first wait of 10 s")
}

func TestRetryTransport_AddsUpToTwentyPercentToWhatARetryAfterAsks(t *testing.T) {
	retries := newRetries(nil, 3)
	response := stubResponse(http.StatusServiceUnavailable, http.Header{"Retry-After": {"10"}}, "")

	retries.randFloat = func() float64 {
		return 0
	}
	shortest, _ := retries.serverErrorWait(1, response)

	retries.randFloat = func() float64 {
		return 0.999999
	}
	longest, _ := retries.serverErrorWait(1, response)

	assert.Equal(t, 10*time.Second, shortest, "never less than the API asks for")
	assert.Equal(t, 12*time.Second, longest, "in whole milliseconds")
}

func TestRetryTransport_ReadsAndClosesTheAnswerItTriesAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := &closableBody{Reader: strings.NewReader("a page")}
		unavailable := stubResponse(http.StatusServiceUnavailable, nil, "")
		unavailable.Body = body
		next := &recordingTransport{responses: []*http.Response{unavailable, stubResponse(http.StatusOK, nil, "")}}
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
		require.NoError(t, err)

		_, err = newRetries(next, 3).RoundTrip(request)

		require.NoError(t, err)
		assert.True(t, body.closed.Load())

		rest, _ := io.ReadAll(body)
		assert.Empty(t, rest, "the answer should be read to its end, so that its connection serves the next attempt")
	})
}

func TestRetryTransport_ClosesTheBodyOfARequestItNeverSends(t *testing.T) {
	retries := newRetries(nil, 3)
	// Another request has the turn.
	retries.turns.turn <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	body := &closableBody{Reader: strings.NewReader("{}")}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://control.superspace.nl/api/dns_zones/z/records", body)
	require.NoError(t, err)

	_, err = retries.RoundTrip(request)

	require.EqualError(t, err, "waiting for its turn: context canceled")
	assert.True(t, body.closed.Load())
}

func TestCall_ACreateWithoutAnAnswerSaysTheRecordMayBeStored(t *testing.T) {
	cases := []struct {
		name     string
		method   string
		failure  error
		expected string
	}{
		{
			name:     "a POST whose answer did not come",
			method:   http.MethodPost,
			failure:  io.ErrUnexpectedEOF,
			expected: "superspace: POST /api/dns_zones/z/records: unexpected EOF; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:     "a POST that reached no server",
			method:   http.MethodPost,
			failure:  refusedDial(),
			expected: "superspace: POST /api/dns_zones/z/records: dial tcp: connection refused",
		},
		{
			name:   "a POST whose connection broke while it waited for the answer",
			method: http.MethodPost,
			failure: &net.OpError{
				Op:  "read",
				Net: "tcp",
				Err: errors.New("connection reset by peer"),
			},
			expected: "superspace: POST /api/dns_zones/z/records: read tcp: connection reset by peer; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again",
		},
		{
			name:   "a POST that reached no proxy",
			method: http.MethodPost,
			failure: &net.OpError{
				Op:  "proxyconnect",
				Net: "tcp",
				Err: errors.New("connection refused"),
			},
			expected: "superspace: POST /api/dns_zones/z/records: proxyconnect tcp: connection refused",
		},
		{
			name:     "a POST to a server whose certificate is not trusted",
			method:   http.MethodPost,
			failure:  &tls.CertificateVerificationError{Err: errors.New("x509: certificate signed by unknown authority")},
			expected: "superspace: POST /api/dns_zones/z/records: tls: failed to verify certificate: x509: certificate signed by unknown authority",
		},
		{
			name:     "a DELETE whose answer did not come",
			method:   http.MethodDelete,
			failure:  io.ErrUnexpectedEOF,
			expected: "superspace: DELETE /api/dns_zones/z/records: unexpected EOF; the API may have carried this out",
		},
		{
			name:     "a PATCH whose answer did not come",
			method:   http.MethodPatch,
			failure:  io.ErrUnexpectedEOF,
			expected: "superspace: PATCH /api/dns_zones/z/records: unexpected EOF; the API may have carried this out",
		},
		{
			name:     "a PATCH that reached no server",
			method:   http.MethodPatch,
			failure:  refusedDial(),
			expected: "superspace: PATCH /api/dns_zones/z/records: dial tcp: connection refused",
		},
		{
			name:     "a GET whose connection closed without an answer",
			method:   http.MethodGet,
			failure:  io.EOF,
			expected: "superspace: GET /api/dns_zones/z/records: the connection closed before an answer came: EOF",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
				return nil, testCase.failure
			}))

			err := client.callWithoutResult(t.Context(), testCase.method, []string{"dns_zones", "z", "records"}, nil)

			require.ErrorIs(t, err, testCase.failure)
			assert.EqualError(t, err, testCase.expected)
			assert.Equal(t, strings.Contains(testCase.expected, ErrMaybeStored.Error()), errors.Is(err, ErrMaybeStored), "errors.Is(err, ErrMaybeStored)")
		})
	}
}

// refusedDial is the error of a connection that could not be made.
func refusedDial() error {
	return &net.OpError{
		Op:  "dial",
		Net: "tcp",
		Err: errors.New("connection refused"),
	}
}

func TestCall_ACreateCutOffByItsContextSaysTheRecordMayBeStored(t *testing.T) {
	// A caller's cause can hold a network error of another call, which says nothing of this one.
	causes := []struct {
		name  string
		cause error
	}{
		{
			name:  "a cause that holds another call's failed dial",
			cause: fmt.Errorf("superspace: GET /api/dns_zones/a: %w", refusedDial()),
		},
		{
			name: "a cause with an address of its own",
			cause: &url.Error{
				Op:  "Get",
				URL: "https://other.example.com/",
				Err: io.EOF,
			},
		},
	}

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

	for _, testCase := range causes {
		for _, how := range failures {
			t.Run(fmt.Sprintf("%s, %s", testCase.name, how.name), func(t *testing.T) {
				ctx, cancel := context.WithCancelCause(t.Context())
				client := newStubbedClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
					cancel(testCase.cause)

					return nil, how.failure(req.Context())
				}))

				_, err := client.Records.Create(ctx, "z", models.RecordCreate{})

				require.ErrorIs(t, err, context.Canceled)
				require.ErrorIs(t, err, testCase.cause)
				assert.ErrorIs(t, err, ErrMaybeStored)
				assert.True(t, strings.HasSuffix(err.Error(), fmt.Sprintf("; %s", ErrMaybeStored)), "the error should end with the advice: %s", err)
			})
		}
	}
}

func TestCall_ACreateAnsweredARedirectThatCannotBeReadSaysTheRecordMayBeStored(t *testing.T) {
	client := newStubbedClient(t, &recordingTransport{responses: []*http.Response{
		stubResponse(http.StatusFound, http.Header{"Location": {"http://[bad"}}, ""),
	}})

	_, err := client.Records.Create(t.Context(), "z", models.RecordCreate{})

	require.ErrorContains(t, err, "failed to parse Location header")
	assert.ErrorIs(t, err, ErrMaybeStored)
	assert.True(t, strings.HasSuffix(err.Error(), fmt.Sprintf("; %s", ErrMaybeStored)), "the error should end with the advice: %s", err)
}

func TestCall_ACreateCutOffWhileItWaitsAfterA429SaysNothingOfTheRecord(t *testing.T) {
	cases := []struct {
		name      string
		responses []*http.Response
	}{
		{
			name:      "a 429 to the create",
			responses: []*http.Response{refusal()},
		},
		{
			name: "a 429 to the create that a 307 sent on, which leaves the 307 behind",
			responses: []*http.Response{
				stubResponse(http.StatusTemporaryRedirect, http.Header{"Location": {"/api/v2/dns_zones/z/records"}}, ""),
				refusal(),
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
				defer cancel()
				next := &recordingTransport{responses: testCase.responses}
				client := newStubbedClient(t, next)

				_, err := client.Records.Create(ctx, "z", models.RecordCreate{})

				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.ErrorContains(t, err, "after a 429")
				assert.NotContains(t, err.Error(), ErrMaybeStored.Error(), "a 429 refuses the create")
				assert.NotErrorIs(t, err, ErrMaybeStored)
				assert.Len(t, next.requests, len(testCase.responses))
			})
		})
	}
}

func TestCall_ACreatesWarningOutlastsATransportsOwnURLError(t *testing.T) {
	client := newStubbedClient(t, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, &url.Error{
			Op:  "Post",
			URL: req.URL.String(),
			Err: io.ErrUnexpectedEOF,
		}
	}))

	_, err := client.Records.Create(t.Context(), "z", models.RecordCreate{})

	assert.EqualError(t, err, "superspace: POST /api/dns_zones/z/records: unexpected EOF; the API may have stored it, so read the zone, or for a new zone the list of zones, before creating it again")
	assert.ErrorIs(t, err, ErrMaybeStored)
	assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func TestRetryTransport_LogsAWaitBeforeItWaits(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		expected string
	}{
		{
			name:     "after a 503",
			status:   http.StatusServiceUnavailable,
			expected: `level=WARN msg="superspace answered a 5xx, waiting" call=0 method=GET path=/api/dns_zones/z status=503 wait=11s`,
		},
		{
			name:     "after a 429",
			status:   http.StatusTooManyRequests,
			expected: `level=WARN msg="superspace answered 429, waiting" call=0 method=GET path=/api/dns_zones/z refused=1 wait=11s waited=0s left=11m0s`,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				retries := newRetries(&recordingTransport{responses: []*http.Response{
					stubResponse(testCase.status, http.Header{"Retry-After": {"10"}}, ""),
				}}, 3)
				retries.logger = slog.New(slog.NewTextHandler(&output, nil))
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://control.superspace.nl/api/dns_zones/z", nil)
				require.NoError(t, err)

				_, err = retries.RoundTrip(request)

				require.ErrorIs(t, err, context.DeadlineExceeded)
				assert.Contains(t, output.String(), testCase.expected)
			})
		})
	}
}

func TestCall_CountsTheAttemptsOfATransportThatLeavesTheAnswersRequestEmpty(t *testing.T) {
	client := newStubbedClient(t, roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	}))

	_, err := client.Zones.Get(t.Context(), "z")

	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, 4, apiErr.Attempts)
	assert.EqualError(t, err, "superspace: GET /api/dns_zones/z: 500 Internal Server Error (after 4 attempts)")
}
