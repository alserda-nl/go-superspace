package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"
	"time"
)

// longestServerErrorWait caps the doubling wait after a 5xx.
const longestServerErrorWait = 5 * time.Second

// attemptTimeout is how long one attempt may take, from sending it to the end of its answer.
const attemptTimeout = time.Minute

// errAttemptTimeout is the cause of an attempt that attemptTimeout cut off.
var errAttemptTimeout = fmt.Errorf("the attempt took longer than %s", attemptTimeout)

// How the client rides out a 429: the wait before the refused request is tried again, and what that
// doubles up to while its tries are refused too.
const (
	firstRefusalWait   = time.Second
	longestRefusalWait = time.Minute
)

// attemptKey carries an attempt's number in its request's context, for the log and for
// APIError.Attempts.
type attemptKey struct{}

// retryTransport sends each request, and again when the answer allows it: after a 429 alone, while
// the others wait, and after a 500, 502, 503 or 504 at most maxRetries times.
type retryTransport struct {
	// next sends each attempt.
	next http.RoundTripper
	// turns says when a request may go.
	turns *turns
	// maxRetries is how often a 5xx that allows it is tried again; 0 turns off the tries after a 429 too.
	maxRetries int
	// firstWait is the wait after the first 5xx, doubled for each one after it.
	firstWait time.Duration
	// rateLimitTimeout is how long refused requests wait together before a 429 is returned.
	rateLimitTimeout time.Duration
	// logger gets the lines about waits; nil logs nothing.
	logger *slog.Logger
	// randFloat returns a number in [0, 1); tests pin it.
	randFloat func() float64
}

// sending is a request on its way through the retries.
type sending struct {
	// req is the request, ready to send.
	req *http.Request
	// sent is how often it was sent.
	sent int
	// status is its last answer's status, 0 before the first.
	status int
	// notBefore is when the Retry-After of its last 429 ends.
	notBefore time.Time
}

// failed adds the attempt's number and the last answer's status to err, unless nothing was answered yet.
func (s *sending) failed(attempt int, err error) error {
	if s.status == 0 {
		return err
	}

	// Without its *url.Error, which would make a later withoutURL drop this text with it.
	return fmt.Errorf("attempt %d, after a %d: %w", attempt, s.status, withoutURL(err))
}

// RoundTrip sends the request, again while the answer allows it, and returns the last answer. A
// context that ends during a wait fails it.
func (r *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	s := &sending{req: req}
	for retry := 1; ; retry++ {
		response, err := r.sendInTurn(s)
		if err != nil {
			return nil, err
		}
		if retry > r.maxRetries || !retryable(req.Method, response.StatusCode) {
			return response, nil
		}

		wait, inTime := r.serverErrorWait(retry, response)
		if !inTime {
			r.giveUp(s.req, tooLong(wait, longestRetryAfter))
			return response, nil
		}

		// A body that cannot be sent again makes this answer the last.
		again, err := rewindRequest(s.req)
		if err != nil {
			return response, nil
		}

		drainAndClose(response.Body)
		r.log(s.req, "superspace answered a 5xx, waiting", slog.Int("status", response.StatusCode), slog.Duration("wait", wait))
		if err := sleepBefore(again, wait, response.StatusCode); err != nil {
			return nil, err
		}
		s.req = again
	}
}

// sendInTurn sends s when its turn comes and returns the answer, a 429 only after waiting it out.
func (r *retryTransport) sendInTurn(s *sending) (*http.Response, error) {
	if err := r.turns.wait(s.req.Context()); err != nil {
		closeBody(s.req)
		return nil, s.failed(s.sent+1, err)
	}

	response, err := r.send(s)
	if err != nil || s.status != http.StatusTooManyRequests || !r.waitsOut() {
		return response, err
	}

	return r.waitOutRefusals(s, response)
}

// waitOutRefusals takes the turn after a 429 and keeps it, trying s again until the API answers
// otherwise or the client gives up.
func (r *retryTransport) waitOutRefusals(s *sending, response *http.Response) (*http.Response, error) {
	if asked := time.Until(s.notBefore); asked > r.rateLimitTimeout {
		r.giveUp(s.req, tooLong(asked, r.rateLimitTimeout))
		return response, nil
	}

	release, err := r.turns.keep(s.req.Context())
	if err != nil {
		return nil, fmt.Errorf("waiting to send it again after a 429: %w", err)
	}
	defer release()

	for s.status == http.StatusTooManyRequests {
		wait, stop := r.refusalWait(s.notBefore)
		if stop != "" {
			r.giveUp(s.req, stop)
			return response, nil
		}

		// A body that cannot be sent again makes this answer the last.
		again, err := rewindRequest(s.req)
		if err != nil {
			return response, nil
		}

		r.logWait(s.req, wait)
		if err := sleepBefore(again, wait, response.StatusCode); err != nil {
			return nil, err
		}

		s.req = again
		if response, err = r.send(s); err != nil {
			return nil, err
		}
		if response.StatusCode == http.StatusTooManyRequests {
			r.turns.refused(wait)
		}
	}

	return response, nil
}

// send sends s once, with attemptTimeout for the attempt and its answer. It keeps a 429's body and
// frees its connection for the wait; any other answer starts the count of refusals again.
func (r *retryTransport) send(s *sending) (*http.Response, error) {
	s.sent++
	ctx, cancel := context.WithTimeoutCause(context.WithValue(s.req.Context(), attemptKey{}, s.sent), attemptTimeout, errAttemptTimeout)

	response, err := r.next.RoundTrip(s.req.WithContext(ctx))
	if err != nil {
		// Without its *url.Error, which would make a later withoutURL drop what is added here.
		err = s.failed(s.sent, withCause(ctx, withoutURL(err)))
		cancel()
		// A create without an answer may have reached the API, unless it was never sent.
		if s.req.Method == http.MethodPost && !unsent(err) {
			err = fmt.Errorf("%w; %s", err, maybeStored)
		}

		return nil, err
	}
	if response.Body == nil {
		response.Body = http.NoBody
	}
	response.Body = &attemptBody{
		ReadCloser: response.Body,
		ctx:        ctx,
		cancel:     cancel,
		cutOff:     func() { r.log(s.req, "superspace answer cut off", slog.Duration("after", attemptTimeout)) },
	}

	s.status = response.StatusCode
	if response.StatusCode == http.StatusTooManyRequests {
		asked, _ := retryAfter(response.Header.Get("Retry-After"))
		s.notBefore = time.Now().Add(asked)
		keepBody(response)
	} else {
		r.turns.resetRefusals()
	}

	return response, nil
}

// attemptBody is an answer's body under its attempt's time limit: closing it ends the limit, and a
// read that the limit cut off says so and calls cutOff.
type attemptBody struct {
	io.ReadCloser

	ctx    context.Context
	cancel context.CancelFunc
	cutOff func()
}

func (b *attemptBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = withCause(b.ctx, err)
		if errors.Is(err, errAttemptTimeout) {
			b.cutOff()
		}
	}

	return n, err
}

func (b *attemptBody) Close() error {
	defer b.cancel()

	return b.ReadCloser.Close()
}

// unsent reports whether err shows that the request never left: no connection to the API or to
// a proxy was made, or the API's certificate was not trusted.
func unsent(err error) bool {
	var opErr *net.OpError
	var certErr *tls.CertificateVerificationError

	return errors.As(err, &certErr) || (errors.As(err, &opErr) && (opErr.Op == "dial" || opErr.Op == "proxyconnect"))
}

// waitsOut reports whether the client tries a request again after a 429 at all.
func (r *retryTransport) waitsOut() bool {
	return r.maxRetries > 0 && r.rateLimitTimeout > 0
}

// retryable reports whether an answer with status is worth another attempt. A POST is not sent
// again: the API may have stored the record before it answered a 5xx.
func retryable(method string, status int) bool {
	return method != http.MethodPost && serverError(status)
}

// serverError reports whether status is a 5xx that can pass by itself: 500, 502, 503 or 504.
func serverError(status int) bool {
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// temporary reports whether a status blames the API or the moment rather than the request: a 429
// or a 5xx other than 501 Not Implemented.
func temporary(status int) bool {
	return status == http.StatusTooManyRequests || (status >= http.StatusInternalServerError && status != http.StatusNotImplemented)
}

// serverErrorWait returns the wait before a retry after a 5xx: firstWait doubled per retry, capped
// at longestServerErrorWait, plus or minus 20 percent, or what a usable Retry-After asks for and up
// to 20 percent more. It reports false, with what was asked, when that is over longestRetryAfter.
func (r *retryTransport) serverErrorWait(retry int, response *http.Response) (time.Duration, bool) {
	asked, ok := retryAfter(response.Header.Get("Retry-After"))
	switch {
	case !ok:
		return r.jitter(doubled(r.firstWait, longestServerErrorWait, retry-1)), true
	case asked > longestRetryAfter:
		return asked, false
	default:
		return r.atLeast(asked), true
	}
}

// refusalWait returns the wait before a refused request is tried again, at least until notBefore,
// or why rateLimitTimeout leaves no time for it. The caller holds the turn.
func (r *retryTransport) refusalWait(notBefore time.Time) (time.Duration, string) {
	used := r.turns.used(r.rateLimitTimeout)
	left := r.rateLimitTimeout - used
	// The API asked for it before the request queued for the turn, which may have taken most of it.
	asked := time.Until(notBefore).Round(time.Millisecond)
	switch {
	case left <= 0:
		return 0, fmt.Sprintf("the client waited %s in all while the API answered 429", used)
	case asked > left:
		return 0, fmt.Sprintf("the API asks to wait %s, and the client has %s left to wait", asked, left)
	}

	wait := min(r.jitter(doubled(firstRefusalWait, longestRefusalWait, int(r.turns.refusals.Load()))), left)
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

// logWait says why nothing goes for wait, and how much of rateLimitTimeout was used and was left
// before it.
func (r *retryTransport) logWait(req *http.Request, wait time.Duration) {
	used := r.turns.used(r.rateLimitTimeout)
	r.log(
		req,
		"superspace answered 429, waiting",
		slog.Int("refused", int(r.turns.refusals.Load())+1),
		slog.Duration("wait", wait),
		slog.Duration("waited", used),
		slog.Duration("left", r.rateLimitTimeout-used),
	)
}

// giveUp notes on req's call why its answer is not tried again, for the error, and logs it.
func (r *retryTransport) giveUp(req *http.Request, reason string) {
	callOf(req).note = reason
	r.log(req, "superspace request not tried again", slog.String("reason", reason))
}

// log writes a line at Warn about req, when the client has a logger.
func (r *retryTransport) log(req *http.Request, message string, attributes ...slog.Attr) {
	if r.logger != nil {
		r.logger.LogAttrs(req.Context(), slog.LevelWarn, message, append(requestAttrs(req), attributes...)...)
	}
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

// sleepBefore waits before again is sent, after an answer with status. When again's context ends
// first it closes again's body and fails.
func sleepBefore(again *http.Request, wait time.Duration, status int) error {
	if err := sleep(again.Context(), wait); err != nil {
		closeBody(again)
		return fmt.Errorf("waiting %s to send it again after a %d: %w", wait, status, err)
	}

	return nil
}

// endOf returns why ctx ended, nil while it has not: its cause, after ctx.Err() when the two
// differ, so that errors.Is finds both.
func endOf(ctx context.Context) error {
	err, cause := ctx.Err(), context.Cause(ctx)
	if err == nil || errors.Is(cause, err) {
		return cause
	}

	return fmt.Errorf("%w: %w", err, cause)
}

// withCause adds to err what it lacks of why ctx ended: Go fails a request whose context ended
// with the context's error over HTTP/2 and with the cause over HTTP/1, so one of them is lost.
func withCause(ctx context.Context, err error) error {
	ended, cause := ctx.Err(), context.Cause(ctx)
	if ended == nil {
		return err
	}

	switch hasEnd, hasCause := errors.Is(err, ended), errors.Is(err, cause); {
	case hasEnd && hasCause:
		return err
	case hasEnd:
		return fmt.Errorf("%w: %w", err, cause)
	case hasCause:
		return fmt.Errorf("%w: %w", ended, err)
	default:
		return fmt.Errorf("%w: %w", err, endOf(ctx))
	}
}

// sleep waits for wait, or returns why ctx ended when that comes first.
func sleep(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return endOf(ctx)
	case <-timer.C:
		return nil
	}
}

// rewindRequest returns req ready to send again: a copy with its body from the start, or req itself
// when it has no body. It fails when the body cannot be read again.
func rewindRequest(req *http.Request) (*http.Request, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return req, nil
	}
	if req.GetBody == nil {
		return nil, errors.New("the request's body cannot be sent again")
	}

	body, err := req.GetBody()
	if err != nil {
		return nil, fmt.Errorf("rewinding the request's body: %w", err)
	}

	again := req.Clone(req.Context())
	again.Body = body

	return again, nil
}

// closeBody closes the body of a request that a RoundTrip does not pass on, as RoundTrip must.
func closeBody(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}

// drainLimit is as much of an answer as drainAndClose reads: an error page's rest, but not a long
// answer the next attempt would wait for.
const drainLimit = 4 << 10

// drainAndClose reads up to drainLimit of the rest of an answer and closes it, so the connection
// of a short answer serves the next attempt.
func drainAndClose(body io.ReadCloser) {
	_, _ = io.CopyN(io.Discard, body, drainLimit)
	_ = body.Close()
}

// keepBody reads a refused answer's body, up to drainLimit, and closes it: the connection is free
// during the wait, and the answer still holds the API's message when the client gives up.
func keepBody(response *http.Response) {
	content, _ := io.ReadAll(io.LimitReader(response.Body, drainLimit))
	_ = response.Body.Close()
	response.Body = io.NopCloser(bytes.NewReader(content))
}
