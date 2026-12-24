package client

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"time"
)

// longestServerErrorWait caps the doubling wait after a 5xx.
const longestServerErrorWait = 5 * time.Second

// How the client rides out a 429: the wait before the refused request is tried again, and what that
// doubles up to while its tries are refused too.
const (
	firstRefusalWait   = time.Second
	longestRefusalWait = time.Minute
)

// serverErrorWait returns the wait before a retry after a 5xx: firstWait doubled per retry, capped
// at longestServerErrorWait, plus or minus 20 percent, or a longer Retry-After and up to 20 percent
// more. It reports false, with what was asked, when that is over longestRetryAfter.
func (r *retryTransport) serverErrorWait(retry int, response *http.Response) (time.Duration, bool) {
	asked, _ := retryAfter(response.Header.Get("Retry-After"))
	if asked > longestRetryAfter {
		return asked, false
	}

	wait := r.jitter(doubled(r.firstWait, longestServerErrorWait, retry-1))
	if asked > wait {
		wait = r.atLeast(asked)
	}

	return wait, true
}

// refusalWait returns the wait before a refused request is tried again, at least until notBefore,
// or why rateLimitTimeout leaves no time for it. The caller holds the turn.
func (r *retryTransport) refusalWait(notBefore time.Time) (time.Duration, string) {
	refused, used := r.turns.soFar(r.rateLimitTimeout)
	left := r.rateLimitTimeout - used
	// The API asked for it before the request queued for the turn, which may have taken most of it.
	asked := time.Until(notBefore).Round(time.Millisecond)
	switch {
	case left <= 0:
		return 0, fmt.Sprintf("the client waited %s in all while the API answered 429", used)
	case asked > left:
		return 0, fmt.Sprintf("the API asks to wait %s, and the client has %s left to wait", asked, left)
	}

	wait := min(r.jitter(doubled(firstRefusalWait, longestRefusalWait, refused)), left)
	if asked > wait {
		// What the API asks for is the least to wait.
		wait = min(r.atLeast(asked), left)
	}

	return wait, ""
}

// tooLong is why an answer that asks to wait longer than the client ever does is not tried again.
func tooLong(asked, most time.Duration) string {
	return fmt.Sprintf("the API asks to wait %s, and the client waits at most %s", asked.Round(time.Second), most.Round(time.Second))
}

// doubled returns first doubled as many times as times says, longest at most.
func doubled(first, longest time.Duration, times int) time.Duration {
	wait := min(first, longest)
	for range times {
		wait = min(2*wait, longest)
	}

	return wait
}

// jitter returns wait plus or minus 20 percent, in whole milliseconds, as errors and the log show it.
func (r *retryTransport) jitter(wait time.Duration) time.Duration {
	return time.Duration(float64(wait) * (0.8 + 0.4*r.randFloat())).Round(time.Millisecond)
}

// atLeast returns asked plus up to 20 percent, so that clients the API sent away together do not
// come back together.
func (r *retryTransport) atLeast(asked time.Duration) time.Duration {
	return asked + time.Duration(0.2*r.randFloat()*float64(asked)).Round(time.Millisecond)
}

// longestRetryAfter is the longest Retry-After the retries after a 5xx wait for; a longer one
// returns the answer at once.
const longestRetryAfter = time.Minute

// mostSeconds is the most whole seconds a time.Duration holds.
const mostSeconds = math.MaxInt64 / int64(time.Second)

// retryAfter reads a Retry-After header, as seconds or as an HTTP date, and reports false for a
// header it cannot use.
func retryAfter(header string) (time.Duration, bool) {
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil && seconds >= 0 {
		return time.Duration(min(seconds, mostSeconds)) * time.Second, true
	}
	if date, err := http.ParseTime(header); err == nil {
		return max(time.Until(date), 0), true
	}

	return 0, false
}
