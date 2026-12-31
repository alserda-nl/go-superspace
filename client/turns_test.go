package client

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// answerTime is how long clockedAPI takes for an answer.
const answerTime = 100 * time.Millisecond

func TestRateLimit_ARefusedRequestIsTriedAgainAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(refuses("/api/a", 3))
		client := newClockedClient(t, api)

		var first sync.WaitGroup
		first.Go(func() { assert.NoError(t, callOne(t.Context(), client, "a")) })
		time.Sleep(500 * time.Millisecond)
		callAll(t, client, "b", "c", "d")
		first.Wait()

		// b, c and d were asked for during a's first wait, and go once the API answers a.
		require.Len(t, api.paths, 7)
		assert.Equal(t, []string{"/api/a", "/api/a", "/api/a", "/api/a"}, api.paths[:4])
		assert.ElementsMatch(t, []string{"/api/b", "/api/c", "/api/d"}, api.paths[4:])
		assert.Equal(t, []time.Duration{
			0,
			1100 * time.Millisecond,
			3200 * time.Millisecond,
			7300 * time.Millisecond,
			7400 * time.Millisecond,
			7400 * time.Millisecond,
			7400 * time.Millisecond,
		}, api.times, "the waits should be 1, 2 and 4 seconds")
	})
}

func TestRateLimit_RefusedRequestsGoBeforeTheOnesNotSentYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(path string, nth int) *http.Response {
			if nth == 1 && (path == "/api/a" || path == "/api/b" || path == "/api/c") {
				return refusal()
			}

			return stubResponse(http.StatusOK, nil, "{}")
		})
		client := newClockedClient(t, api)

		var refused sync.WaitGroup
		refused.Go(func() { callAll(t, client, "a", "b", "c") })
		time.Sleep(200 * time.Millisecond)
		callAll(t, client, "d", "e", "f")
		refused.Wait()

		// d, e and f were asked for while a, b and c waited, so they go after all three.
		require.Len(t, api.paths, 9)
		assert.Equal(t, []string{"/api/a", "/api/b", "/api/c", "/api/a", "/api/b", "/api/c"}, api.paths[:6])
		assert.ElementsMatch(t, []string{"/api/d", "/api/e", "/api/f"}, api.paths[6:])
	})
}

func TestRateLimit_AServerErrorKeepsNoOtherRequestBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(path string, nth int) *http.Response {
			if path == "/api/a" && nth == 1 {
				return stubResponse(http.StatusServiceUnavailable, nil, "")
			}

			return stubResponse(http.StatusOK, nil, "{}")
		})
		client := newClockedClient(t, api, WithRetryWait(5*time.Second))

		var failed sync.WaitGroup
		failed.Go(func() { assert.NoError(t, callOne(t.Context(), client, "a")) })
		time.Sleep(200 * time.Millisecond)
		callAll(t, client, "b", "c")
		failed.Wait()

		assert.Equal(t, []string{"/api/a", "/api/b", "/api/c", "/api/a"}, api.paths)
	})
}

func TestRateLimit_GivesUpAfterElevenMinutesOfRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var refusing atomic.Bool
		refusing.Store(true)
		api := newClockedAPI(func(string, int) *http.Response {
			if refusing.Load() {
				return refusal()
			}

			return stubResponse(http.StatusOK, nil, "{}")
		})
		client := newClockedClient(t, api)

		err := callOne(t.Context(), client, "a")

		assert.EqualError(t, err, "superspace: GET /api/a: 429 Too Many Requests: Rate limit exceeded (after 17 attempts); the client waited 11m0s in all while the API answered 429")
		require.Len(t, api.paths, 17)
		assert.Equal(t, 11*time.Minute+16*answerTime, api.times[16], "the waits should be 1, 2, 4, 8, 16, 32, nine times 60 and 57 seconds")

		// The API still refuses, so the next request is sent once.
		api.restart()

		err = callOne(t.Context(), client, "b")

		assert.EqualError(t, err, "superspace: GET /api/b: 429 Too Many Requests: Rate limit exceeded; the client waited 11m0s in all while the API answered 429")
		assert.Len(t, api.paths, 1)

		// An answer other than a 429 starts the eleven minutes again.
		refusing.Store(false)
		require.NoError(t, callOne(t.Context(), client, "c"))
		refusing.Store(true)
		time.AfterFunc(3*time.Second, func() { refusing.Store(false) })

		assert.NoError(t, callOne(t.Context(), client, "d"))
	})
}

func TestWithRateLimitTimeout_SetsHowLongARefusedRequestIsTriedAgain(t *testing.T) {
	cases := []struct {
		name             string
		timeout          time.Duration
		expectedAttempts int
	}{
		{
			name:             "none, the first 429 comes back",
			timeout:          0,
			expectedAttempts: 1,
		},
		{
			name:             "less than the first wait",
			timeout:          300 * time.Millisecond,
			expectedAttempts: 2,
		},
		{
			name:             "waits of 1, 2 and 4 seconds, and the last cut from 8 to 3",
			timeout:          10 * time.Second,
			expectedAttempts: 5,
		},
		{
			name:             "waits that add up to it",
			timeout:          7 * time.Second,
			expectedAttempts: 4,
		},
		{
			name:             "longer than the default, a minute at a time",
			timeout:          2 * time.Hour,
			expectedAttempts: 126,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api := newClockedAPI(func(string, int) *http.Response { return refusal() })
				client := newClockedClient(t, api, WithRateLimitTimeout(testCase.timeout))

				err := callOne(t.Context(), client, "a")

				var apiErr *APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)

				require.Len(t, api.times, testCase.expectedAttempts, "WithRateLimitTimeout(%s)", testCase.timeout)
				retries := testCase.expectedAttempts - 1
				assert.Equal(t, testCase.timeout+time.Duration(retries)*answerTime, api.times[retries], "the last try should come when the time is up")
			})
		})
	}
}

func TestWithRateLimitTimeout_CountsTheWaitsOfRequestsRefusedInARow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(string, int) *http.Response { return refusal() })
		client := newClockedClient(t, api, WithRateLimitTimeout(10*time.Second))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		// a waits 1 and 2 seconds, and its context ends in the wait after those.
		require.ErrorIs(t, callOne(ctx, client, "a"), context.DeadlineExceeded)
		api.restart()

		require.Error(t, callOne(t.Context(), client, "b"))

		assert.Equal(t, []time.Duration{0, 4*time.Second + answerTime, 7*time.Second + 2*answerTime}, api.times, "b should get the 7 seconds a left")
	})
}

func TestWithRateLimitTimeout_AnAnswerDuringAWaitStartsItAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(path string, _ int) *http.Response {
			if path == "/api/slow" {
				time.Sleep(10 * time.Second)
				return stubResponse(http.StatusOK, nil, "{}")
			}

			return refusal()
		})
		client := newClockedClient(t, api, WithRateLimitTimeout(20*time.Second))

		var slow sync.WaitGroup
		slow.Go(func() { assert.NoError(t, callOne(t.Context(), client, "slow")) })
		synctest.Wait()
		require.Error(t, callOne(t.Context(), client, "a"))
		slow.Wait()

		require.Len(t, api.times, 9)
		assert.Equal(t, 15*time.Second+4*answerTime, api.times[5], "slow should be answered during a's wait of 8 seconds")
		assert.Equal(t, api.times[5]+12*time.Second+3*answerTime, api.times[8], "of the 20 seconds only those 8 should count")
	})
}

func TestWithRateLimitTimeout_ARetryAfterBeyondItEndsTheTries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(string, int) *http.Response {
			return stubResponse(http.StatusTooManyRequests, http.Header{"Retry-After": {"30"}}, "")
		})
		client := newClockedClient(t, api, WithRateLimitTimeout(45*time.Second))

		err := callOne(t.Context(), client, "a")

		assert.EqualError(t, err, "superspace: GET /api/a: 429 Too Many Requests (after 2 attempts); the API asks to wait 30s, and the client has 12s left to wait")
		assert.Equal(t, []time.Duration{0, 33*time.Second + answerTime}, api.times, "30 seconds, and a tenth on top at the midpoint")
	})
}

func TestRateLimit_RequestsBehindTheOneThatGaveUpFailAfterOneSend(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(string, int) *http.Response { return refusal() })
		client := newClockedClient(t, api)

		failed := sendMany(client, 10, 30)

		assert.Equal(t, 30, failed)
		assert.Len(t, api.paths, 46, "one request should be sent 17 times and the 29 others once")
	})
}

func TestRateLimit_OnlyTheFirstInLineGoesBeforeARequestRefusedLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// early has the turn after its 429 when x, y and z come; late's 429 comes after theirs.
		api := newClockedAPI(func(path string, nth int) *http.Response {
			switch {
			case path == "/api/late" && nth == 1:
				time.Sleep(450 * time.Millisecond)
				return refusal()
			case path == "/api/early" && nth == 1:
				return refusal()
			default:
				return stubResponse(http.StatusOK, nil, "{}")
			}
		})
		client := newClockedClient(t, api)

		var all sync.WaitGroup
		for i, path := range []string{"late", "early", "x", "y", "z"} {
			all.Go(func() {
				time.Sleep(time.Duration(i) * 150 * time.Millisecond)
				assert.NoError(t, callOne(t.Context(), client, path), "reading %s", path)
			})
		}
		all.Wait()

		// x was first in line when late was refused; y and z go after late is answered, at one moment.
		require.Len(t, api.paths, 7)
		assert.Equal(t, []string{"/api/late", "/api/early", "/api/early", "/api/x", "/api/late"}, api.paths[:5])
		assert.ElementsMatch(t, []string{"/api/y", "/api/z"}, api.paths[5:])
	})
}

func TestRateLimit_TheCallsForZonesAndForRecordsWaitTogether(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(path string, nth int) *http.Response {
			switch {
			case path == "/api/dns_zones/z" && nth == 1:
				return refusal()
			case path == "/api/dns_zones/z":
				return stubResponse(http.StatusOK, nil, `{"dns_zone":{"id":"z","dnssec":false,"records":[]}}`)
			default:
				return stubResponse(http.StatusOK, nil, `{"dns_record":{"id":"r","record_type":0,"name":"www","value":"192.0.2.1","ttl":300,"site":null}}`)
			}
		})
		client := newClockedClient(t, api)

		var zone sync.WaitGroup
		zone.Go(func() {
			_, err := client.Zones.Get(t.Context(), "z")
			assert.NoError(t, err)
		})
		time.Sleep(200 * time.Millisecond)
		_, err := client.Records.Get(t.Context(), "z", "r")
		zone.Wait()

		// The record was asked for during the zone's wait, so it goes after the zone is answered.
		require.NoError(t, err)
		assert.Equal(t, []string{"/api/dns_zones/z", "/api/dns_zones/z", "/api/dns_zones/z/records/r"}, api.paths)
	})
}

func TestRateLimit_ARetryAfterShorterThanTheWaitDoesNotShortenIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(_ string, nth int) *http.Response {
			switch nth {
			case 1:
				return refusal()
			case 2:
				return stubResponse(http.StatusTooManyRequests, http.Header{"Retry-After": {"1"}}, "")
			default:
				return stubResponse(http.StatusOK, nil, "{}")
			}
		})
		client := newClockedClient(t, api)

		require.NoError(t, callOne(t.Context(), client, "a"))

		assert.Equal(t, []time.Duration{0, time.Second + answerTime, 3*time.Second + 2*answerTime}, api.times, "the second wait should stay 2 seconds")
	})
}

func TestRateLimit_AGiveUpCountsNoMoreOnceItsTimeHasPassedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(path string, nth int) *http.Response {
			if path == "/api/a" || nth == 1 {
				return refusal()
			}

			return stubResponse(http.StatusOK, nil, "{}")
		})
		client := newClockedClient(t, api, WithRateLimitTimeout(3*time.Second))
		require.Error(t, callOne(t.Context(), client, "a"), "a uses up the 3 seconds")

		atOnce := callOne(t.Context(), client, "b")
		time.Sleep(2 * time.Second)
		soon := callOne(t.Context(), client, "c")
		time.Sleep(time.Second)
		api.restart()
		later := callOne(t.Context(), client, "d")

		require.Error(t, atOnce, "a refused request fails while the 3 seconds count")
		require.Error(t, soon, "and still does two seconds after the last wait")
		require.NoError(t, later, "3 seconds after the last wait the count starts again")
		assert.Equal(t, []time.Duration{0, answerTime + time.Second}, api.times, "d waits the first wait of a new count")
	})
}

func TestRateLimit_LogsHowFarAWaitIsAndThatItGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var output bytes.Buffer
		api := newClockedAPI(func(string, int) *http.Response { return refusal() })
		logger := slog.New(slog.NewTextHandler(&output, nil))
		client := newClockedClient(t, api, WithLogger(logger), WithRateLimitTimeout(3*time.Second))

		err := callOne(t.Context(), client, "a")

		require.EqualError(t, err, "superspace: GET /api/a: 429 Too Many Requests: Rate limit exceeded (after 3 attempts); the client waited 3s in all while the API answered 429")
		assert.Contains(t, output.String(), `msg="superspace answered 429, waiting" call=1 method=GET path=/api/a refused=1 wait=1s waited=0s left=3s`)
		assert.Contains(t, output.String(), `msg="superspace answered 429, waiting" call=1 method=GET path=/api/a refused=2 wait=2s waited=1s left=2s`)
		assert.Contains(t, output.String(), `level=WARN msg="superspace request not tried again" call=1 method=GET path=/api/a reason="the client waited 3s in all while the API answered 429"`)
	})
}

func TestRateLimit_AnAllowanceThatRefillsFailsNoRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		allowance := &refillingAllowance{perMinute: 60, last: time.Now()}
		client, err := New(testKey, WithHTTPClient(&http.Client{Transport: allowance}))
		require.NoError(t, err)
		start := time.Now()

		failed := sendMany(client, 10, 300)

		assert.Zero(t, failed, "no request should fail while the allowance refills")
		assert.InDelta(t, 5, time.Since(start).Minutes(), 1, "300 requests take 5 minutes at 60 a minute")
	})
}

func TestRateLimit_AContextEndsEveryWait(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		timeout  time.Duration
		expected string
	}{
		{
			name:     "after its own 429",
			path:     "a",
			timeout:  500 * time.Millisecond,
			expected: "superspace: GET /api/a: waiting 1s to send it again after a 429: context deadline exceeded; the client waited 400ms in all while the API answered 429",
		},
		{
			name:     "after it was refused again",
			path:     "a",
			timeout:  1500 * time.Millisecond,
			expected: "superspace: GET /api/a: waiting 2s to send it again after a 429: context deadline exceeded (after 2 attempts); the client waited 1.3s in all while the API answered 429",
		},
		{
			name:     "for its turn after its own 429, behind another refused request",
			path:     "b",
			timeout:  500 * time.Millisecond,
			expected: "superspace: GET /api/b: waiting to send it again after a 429: context deadline exceeded",
		},
		{
			name:     "first in line, before the refused request is tried again",
			path:     "c",
			timeout:  500 * time.Millisecond,
			expected: "superspace: GET /api/c: waiting for its turn while the API answers 429: context deadline exceeded",
		},
		{
			name:     "further back in line, after it was refused again",
			path:     "e",
			timeout:  2 * time.Second,
			expected: "superspace: GET /api/e: waiting for its turn while the API answers 429: context deadline exceeded",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// a and b go before a's first 429 comes; c to f are asked for during a's first wait.
				api := newClockedAPI(func(path string, nth int) *http.Response {
					if (path == "/api/a" && nth <= 3) || (path == "/api/b" && nth == 1) {
						return refusal()
					}

					return stubResponse(http.StatusOK, nil, "{}")
				})
				client := newClockedClient(t, api)
				ctx, cancel := context.WithTimeout(t.Context(), testCase.timeout)
				defer cancel()

				errs := readDuringAWait(t, client, testCase.path, ctx)

				for path, err := range errs {
					if path == testCase.path {
						assert.ErrorIs(t, err, context.DeadlineExceeded, "%s's wait should end with its context", path)
						assert.EqualError(t, err, testCase.expected)
						continue
					}

					assert.NoError(t, err, "%s should go on after %s's context ended", path, testCase.path)
				}
			})
		})
	}
}

func TestRateLimit_AContextThatEndsTheWaitForATurnAfterA5xxNamesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(path string, _ int) *http.Response {
			if path == "/api/a" {
				return stubResponse(http.StatusServiceUnavailable, nil, "")
			}

			return refusal()
		})
		client := newClockedClient(t, api)
		go func() { _ = callOne(t.Context(), client, "b") }()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()

		err := callOne(ctx, client, "a")

		assert.EqualError(t, err, "superspace: GET /api/a: attempt 2, after a 503: waiting for its turn while the API answers 429: context deadline exceeded")
	})
}

func TestRateLimit_WaitsForALongerRetryAfter(t *testing.T) {
	cases := []struct {
		name       string
		retryAfter string
		expected   time.Duration
	}{
		{
			name:       "longer than the wait, with a tenth on top at the midpoint",
			retryAfter: "30",
			expected:   33 * time.Second,
		},
		{
			name:       "longer than any wait of its own",
			retryAfter: "120",
			expected:   132 * time.Second,
		},
		{
			name:       "as long as the rate limit timeout, which leaves nothing to put on top",
			retryAfter: "660",
			expected:   11 * time.Minute,
		},
		{
			name:       "shorter than the wait",
			retryAfter: "0",
			expected:   time.Second,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				api := newClockedAPI(func(_ string, nth int) *http.Response {
					if nth == 1 {
						return stubResponse(http.StatusTooManyRequests, http.Header{"Retry-After": {testCase.retryAfter}}, "")
					}

					return stubResponse(http.StatusOK, nil, "{}")
				})
				client := newClockedClient(t, api)

				require.NoError(t, callOne(t.Context(), client, "a"))

				assert.Equal(t, []time.Duration{0, answerTime + testCase.expected}, api.times, "a Retry-After of %s", testCase.retryAfter)
			})
		})
	}
}

func TestRateLimit_ARetryAfterCountsFromItsAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(_ string, nth int) *http.Response {
			if nth == 1 {
				return stubResponse(http.StatusTooManyRequests, http.Header{"Retry-After": {"30"}}, "")
			}

			return stubResponse(http.StatusOK, nil, "{}")
		})
		client := newClockedClient(t, api)

		callAll(t, client, "a", "b", "c")

		// b and c were refused with a, so their 30 seconds pass while a has the turn for its 33.
		assert.Equal(t, []string{"/api/a", "/api/b", "/api/c", "/api/a", "/api/b", "/api/c"}, api.paths)
		assert.Equal(t, []time.Duration{
			33*time.Second + answerTime,
			34*time.Second + 2*answerTime,
			35*time.Second + 3*answerTime,
		}, api.times[3:])
	})
}

func TestRateLimit_ClosesARefusedAnswerBeforeItWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		body := &closableBody{Reader: strings.NewReader("too many")}
		api := newClockedAPI(func(_ string, nth int) *http.Response {
			if nth == 1 {
				refused := stubResponse(http.StatusTooManyRequests, nil, "")
				refused.Body = body
				time.AfterFunc(time.Millisecond, func() {
					assert.True(t, body.closed.Load(), "the connection should be free during the wait")
				})

				return refused
			}

			return stubResponse(http.StatusOK, nil, "{}")
		})
		client := newClockedClient(t, api)

		require.NoError(t, callOne(t.Context(), client, "a"))
	})
}

func TestRateLimit_LogsEachWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var output bytes.Buffer
		api := newClockedAPI(refuses("/api/a", 1))
		client := newClockedClient(t, api, WithLogger(slog.New(slog.NewTextHandler(&output, nil))))

		require.NoError(t, callOne(t.Context(), client, "a"))

		assert.Contains(t, output.String(), `level=WARN msg="superspace answered 429, waiting" call=1 method=GET path=/api/a refused=1 wait=1s waited=0s left=11m0s`)
		assert.Equal(t, 1, strings.Count(output.String(), "waiting"), "a wait should be one line")
	})
}

func TestWithRateLimitTimeout_ZeroReturnsA429WithoutATurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(func(string, int) *http.Response { return refusal() })
		client := newClockedClient(t, api, WithRateLimitTimeout(0))

		// The turn is taken while a is under way, so a would wait for good if it asked for it.
		retries := retriesOf(t, client)
		time.AfterFunc(time.Millisecond, func() { retries.turns.turn <- struct{}{} })
		require.Error(t, callOne(t.Context(), client, "a"))

		assert.Equal(t, answerTime, time.Since(api.start))
	})
}

func TestWithMaxRetries_ZeroReturnsA429AtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := newClockedAPI(refuses("/api/a", 1))
		client := newClockedClient(t, api, WithMaxRetries(0))

		err := callOne(t.Context(), client, "a")

		assert.EqualError(t, err, "superspace: GET /api/a: 429 Too Many Requests: Rate limit exceeded")
		assert.Len(t, api.paths, 1)
	})
}

// readDuringAWait reads a and b at once and c to f 200 milliseconds later, the one called limited
// with limit as its context, and returns each path's error.
func readDuringAWait(t *testing.T, client *Client, limited string, limit context.Context) map[string]error {
	t.Helper()

	paths := []string{"a", "b", "c", "d", "e", "f"}
	errs := make(map[string]error, len(paths))
	var mu sync.Mutex
	var all sync.WaitGroup
	for i, path := range paths {
		all.Go(func() {
			delay := time.Duration(i) * time.Millisecond
			if i >= 2 {
				delay += 200 * time.Millisecond
			}
			time.Sleep(delay)

			ctx := t.Context()
			if path == limited {
				ctx = limit
			}

			err := callOne(ctx, client, path)

			mu.Lock()
			defer mu.Unlock()
			errs[path] = err
		})
	}
	all.Wait()

	return errs
}

// clockedAPI answers from memory on a test's virtual clock, each time after answerTime, and
// keeps which request was sent when.
type clockedAPI struct {
	// answer returns the answer to a path's nth request, counted from 1.
	answer func(path string, nth int) *http.Response

	mu sync.Mutex
	// start is what times counts from.
	start time.Time
	// counts is how many requests each path got.
	counts map[string]int
	// paths are the requests' paths, in the order they were sent.
	paths []string
	// times are when they were sent.
	times []time.Duration
}

func newClockedAPI(answer func(path string, nth int) *http.Response) *clockedAPI {
	return &clockedAPI{
		answer: answer,
		start:  time.Now(),
		counts: map[string]int{},
	}
}

func (a *clockedAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	a.mu.Lock()
	a.paths = append(a.paths, req.URL.Path)
	a.times = append(a.times, time.Since(a.start))
	a.counts[req.URL.Path]++
	nth := a.counts[req.URL.Path]
	a.mu.Unlock()

	time.Sleep(answerTime)
	response := a.answer(req.URL.Path, nth)
	response.Request = req

	return response, nil
}

// restart forgets what was sent and counts the time from now.
func (a *clockedAPI) restart() {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.start = time.Now()
	a.paths = nil
	a.times = nil
}

// refusal is a 429 with a made-up text.
func refusal() *http.Response {
	return stubResponse(
		http.StatusTooManyRequests,
		http.Header{"Content-Type": {"application/json"}},
		`{"errors": ["Rate limit exceeded"]}`,
	)
}

// refuses answers path with a 429 the first times and everything else with a 200.
func refuses(path string, times int) func(string, int) *http.Response {
	return func(sent string, nth int) *http.Response {
		if sent == path && nth <= times {
			return refusal()
		}

		return stubResponse(http.StatusOK, nil, "{}")
	}
}

// refillingAllowance answers 429 while its allowance, empty at first, holds no whole request.
type refillingAllowance struct {
	// perMinute is how many requests it gains in a minute, ten minutes' worth at most.
	perMinute float64

	mu sync.Mutex
	// left is what it holds.
	left float64
	// last is when left was counted.
	last time.Time
}

func (a *refillingAllowance) RoundTrip(req *http.Request) (*http.Response, error) {
	time.Sleep(answerTime)

	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()
	a.left = min(10*a.perMinute, a.left+a.perMinute*now.Sub(a.last).Minutes())
	a.last = now
	response := refusal()
	if a.left >= 1 {
		a.left--
		response = stubResponse(http.StatusOK, nil, "{}")
	}
	response.Request = req

	return response, nil
}

// closableBody remembers that it was closed.
type closableBody struct {
	io.Reader

	closed atomic.Bool
}

func (b *closableBody) Close() error {
	b.closed.Store(true)

	return nil
}

// newClockedClient makes a client whose requests go to api and whose waits have no jitter; a test
// calls it inside its bubble, as the virtual clock stops for a channel from outside.
func newClockedClient(t *testing.T, api http.RoundTripper, opts ...Option) *Client {
	t.Helper()

	client, err := New(testKey, append([]Option{WithHTTPClient(&http.Client{Transport: api})}, opts...)...)
	require.NoError(t, err)
	retriesOf(t, client).randFloat = midpoint

	return client
}

// retriesOf returns the retries under the client's key transport.
func retriesOf(t *testing.T, client *Client) *retryTransport {
	t.Helper()

	key, ok := client.httpClient.Transport.(*keyTransport)
	require.True(t, ok)
	retries, ok := key.next.(*retryTransport)
	require.True(t, ok)

	return retries
}

// callOne reads path under the endpoint.
func callOne(ctx context.Context, client *Client, path string) error {
	return client.callWithoutResult(ctx, http.MethodGet, []string{path}, nil)
}

// callAll reads the paths at the same time, a millisecond apart so that they line up in order.
func callAll(t *testing.T, client *Client, paths ...string) {
	t.Helper()

	var all sync.WaitGroup
	for i, path := range paths {
		all.Go(func() {
			time.Sleep(time.Duration(i) * time.Millisecond)
			assert.NoError(t, callOne(t.Context(), client, path), "reading %s", path)
		})
	}
	all.Wait()
}

// sendMany sends calls from goroutines at once, each the next one when its last is answered, and
// returns how many failed.
func sendMany(client *Client, goroutines, calls int) int {
	var left, failed atomic.Int64
	left.Store(int64(calls))

	var all sync.WaitGroup
	for range goroutines {
		all.Go(func() {
			for left.Add(-1) >= 0 {
				if err := callOne(context.Background(), client, "dns_zones"); err != nil {
					failed.Add(1)
				}
			}
		})
	}
	all.Wait()

	return int(failed.Load())
}

func TestRateLimit_LogsThatARequestWaitsForTheRefusedOne(t *testing.T) {
	cases := []struct {
		name string
		// delay is how long after a the request b is asked for.
		delay time.Duration
	}{
		{
			name:  "asked for during the wait",
			delay: 200 * time.Millisecond,
		},
		{
			name:  "refused while the other one has the turn",
			delay: time.Millisecond,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var output bytes.Buffer
				api := newClockedAPI(func(_ string, nth int) *http.Response {
					if nth == 1 {
						return refusal()
					}

					return stubResponse(http.StatusOK, nil, "{}")
				})
				client := newClockedClient(t, api, WithLogger(slog.New(slog.NewTextHandler(&output, nil))))
				var other sync.WaitGroup
				other.Go(func() {
					time.Sleep(testCase.delay)
					assert.NoError(t, callOne(t.Context(), client, "b"))
				})

				err := callOne(t.Context(), client, "a")
				other.Wait()

				require.NoError(t, err)
				assert.Contains(t, output.String(), `level=WARN msg="superspace request waits for the one that got a 429" call=2 method=GET path=/api/b`)
				assert.NotContains(t, output.String(), `got a 429" call=1`)
			})
		})
	}
}

func TestTurns_ForgetsTheRefusedRequestOnceItsTurnEnds(t *testing.T) {
	turns := newTurns()
	release, err := turns.keep(t.Context())
	require.NoError(t, err)
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	release()

	assert.EqualError(t, turns.wait(ended), "waiting for its turn: context canceled")
	assert.False(t, turns.kept.Load())
	assert.NoError(t, turns.wait(t.Context()))
}
