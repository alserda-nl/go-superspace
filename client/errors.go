package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// jsonMediaType is the media type of the bodies the API takes and gives.
const jsonMediaType = "application/json"

// maybeCarriedOut is what an error says of a change or a delete that the API can have carried out.
const maybeCarriedOut = "the API may have carried this out"

// textShown is how many characters of a body an error's text shows: some are a whole HTML page.
const textShown = 300

// The errors to match with errors.Is.
var (
	// ErrMaybeStored says that a create failed after its request left: the API may have stored the record, so read the zone before creating it again.
	ErrMaybeStored = errors.New("the API may have stored the record, so read the zone before creating it again")
	// ErrInvalidConfig is New's error for a key or an option it cannot use.
	ErrInvalidConfig = errors.New("superspace: invalid client configuration")
	// ErrInvalidArgument is the error of a call given an ID it cannot send; no request is sent.
	ErrInvalidArgument = errors.New("superspace: invalid argument")
	// ErrNotFound matches the 404 of an ID the API does not know, by its documentation also of one the key cannot reach, or of a wrong endpoint.
	ErrNotFound = errors.New("superspace: not found")
	// ErrUnauthorized matches every 401.
	ErrUnauthorized = errors.New("superspace: the API key was refused")
	// ErrZoneNotFound is the error of ByName and ZoneByName for a name without a zone.
	ErrZoneNotFound = errors.New("superspace: no zone with that name")
	// ErrAmbiguousZone is the error of ByName and ZoneByName for a name that more than one zone has.
	ErrAmbiguousZone = errors.New("superspace: more than one zone with that name")
)

// APIError is the API's answer to a call when it is no success, a status of 300 or above;
// errors.As finds it in a call's error.
type APIError struct {
	Method     string
	Path       string // the request's path, the endpoint's own included
	StatusCode int
	Messages   []string // the texts of "errors", or the one of "error"; without a carriage return at the end
	Code       string   // the API's code for the refusal, such as record_managed_by_redirect; empty without one
	Text       string   // the body, when no message could be read from it
	Attempts   int      // how often the request was sent

	// note is what the retries add to the text: why they did not try again.
	note string
	// endpoint is the endpoint's scheme, host and path.
	endpoint string
	// serverErrored says an attempt of the call was answered 5xx other than 501.
	serverErrored bool
	// cause is why the answer could not be read whole or its redirect was not followed, if so.
	cause error
}

// Unwrap returns why the answer could not be read whole or its redirect was not followed, if so.
func (e *APIError) Unwrap() error {
	return e.cause
}

// Error describes the call and the API's answer in one line.
func (e *APIError) Error() string {
	status := http.StatusText(e.StatusCode)

	text := strings.TrimSpace(fmt.Sprintf("superspace: %s %s: %d %s", e.Method, e.Path, e.StatusCode, status))
	// A part that only repeats the status adds nothing.
	parts := 0
	for _, part := range []string{shorten(strings.Join(e.Messages, "; ")), shorten(e.Text)} {
		if part != "" && !strings.EqualFold(part, status) {
			text = fmt.Sprintf("%s: %s", text, part)
			parts++
		}
	}

	endpoint := "the endpoint"
	if e.endpoint != "" {
		endpoint = fmt.Sprintf("the endpoint %s", e.endpoint)
	}
	// A 404 says no more than its status, or comes from something other than the API.
	notJSON := e.cause == nil && e.Text != "" && !json.Valid([]byte(e.Text))
	switch {
	case e.Is(ErrNotFound):
		text = fmt.Sprintf("%s: the API does not know an ID in this path, or by its documentation the key cannot reach it, or %s is wrong", text, endpoint)
	case e.StatusCode == http.StatusNotFound && (notJSON || parts == 0 && len(e.Messages) > 0):
		text = fmt.Sprintf("%s: the API does not know this path; check %s", text, endpoint)
	case e.StatusCode == http.StatusUnauthorized:
		text = fmt.Sprintf("%s: the API key was refused", text)
	}
	if e.cause != nil {
		text = fmt.Sprintf("%s: %s", text, e.cause)
	}
	if e.Code != "" {
		text = fmt.Sprintf("%s (%s)", text, shorten(e.Code))
	}
	if e.Attempts > 1 {
		text = fmt.Sprintf("%s (after %d attempts)", text, e.Attempts)
	}
	if e.note != "" {
		text = fmt.Sprintf("%s; %s", text, e.note)
	}

	changes := e.Method == http.MethodPatch || e.Method == http.MethodDelete
	switch {
	case e.Method == http.MethodDelete && e.StatusCode == http.StatusNotFound && e.serverErrored:
		text = fmt.Sprintf("%s; an earlier attempt may have removed the record", text)
	case e.mayHaveStored():
		text = fmt.Sprintf("%s; %s", text, ErrMaybeStored)
	case changes && (!e.refused() || e.serverErrored):
		text = fmt.Sprintf("%s; %s", text, maybeCarriedOut)
	}

	return text
}

// refused reports whether the status says the API did not carry the call out: a 4xx or a 501.
func (e *APIError) refused() bool {
	return (e.StatusCode >= http.StatusBadRequest && e.StatusCode < http.StatusInternalServerError) || e.StatusCode == http.StatusNotImplemented
}

// mayHaveStored reports whether the failed call is a create that the API can have carried out.
func (e *APIError) mayHaveStored() bool {
	return e.Method == http.MethodPost && !e.refused()
}

// Is matches ErrNotFound for a 404 with an empty body, ErrUnauthorized for a 401, and ErrMaybeStored
// for a create that was not refused. A 404 with a body is an unknown path or a proxy's page, not a
// record that is gone.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrNotFound:
		return e.StatusCode == http.StatusNotFound && len(e.Messages) == 0 && e.Text == "" && e.cause == nil
	case ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	case ErrMaybeStored:
		return e.mayHaveStored()
	}

	return false
}

// newAPIError reads an answer that is no success into an APIError, its texts without the key.
func newAPIError(got *answer) *APIError {
	apiErr := &APIError{
		Method:     got.method,
		Path:       got.path,
		StatusCode: got.status,
	}

	var answered struct {
		Errors []string `json:"errors"`
		Error  string   `json:"error"`
		Code   string   `json:"code"`
	}

	// A body that is not JSON, or has another shape, leaves what it does not hold empty.
	_ = json.Unmarshal(got.body, &answered)

	messages := answered.Errors
	if len(messages) == 0 {
		messages = []string{answered.Error}
	}
	for _, message := range messages {
		if message = strings.TrimSuffix(message, "\r"); message != "" {
			apiErr.Messages = append(apiErr.Messages, got.hide(message))
		}
	}

	apiErr.Code = got.hide(answered.Code)
	if len(apiErr.Messages) == 0 {
		apiErr.Text = got.hide(strings.TrimSpace(string(got.body)))
	}

	return apiErr
}

// shorten puts text on one line, its control characters as spaces, and cuts one longer than
// textShown characters to that many, followed by "...".
func shorten(text string) string {
	spaced := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}

		return r
	}, text)

	text = strings.Join(strings.Fields(spaced), " ")
	runes := []rune(text)
	if len(runes) <= textShown {
		return text
	}

	return fmt.Sprintf("%s...", string(runes[:textShown]))
}

// withoutURL returns err without the *url.Error layers on top of it, which repeat the method and
// the address that a call's error names already. What err wraps under them stays as it is.
func withoutURL(err error) error {
	for {
		urlErr, ok := err.(*url.Error)
		if !ok {
			return err
		}
		if urlErr.Err == nil {
			return fmt.Errorf("%s failed", urlErr.Op)
		}

		err = urlErr.Err
	}
}
