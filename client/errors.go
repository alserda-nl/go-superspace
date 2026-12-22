package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// jsonMediaType is the media type of the bodies the API takes and gives.
const jsonMediaType = "application/json"

// textShown is how many characters of a body an error's text shows: some are a whole HTML page.
const textShown = 300

// The errors to match with errors.Is.
var (
	// ErrInvalidConfig is New's error for an empty key or an option it cannot use.
	ErrInvalidConfig = errors.New("superspace: invalid client configuration")
	// ErrInvalidArgument is the error of a call given an ID it cannot send; no request is sent.
	ErrInvalidArgument = errors.New("superspace: invalid argument")
	// ErrNotFound matches the 404 of an ID the API does not know.
	ErrNotFound = errors.New("superspace: not found")
	// ErrUnauthorized matches every 401.
	ErrUnauthorized = errors.New("superspace: the API key was refused")
	// ErrZoneNotFound is ByName's error for a name without a zone.
	ErrZoneNotFound = errors.New("superspace: no zone with that name")
	// ErrAmbiguousZone is ByName's error for a name that more than one zone has.
	ErrAmbiguousZone = errors.New("superspace: more than one zone with that name")
)

// APIError is the API's answer to a call when its status is 400 or above; errors.As finds it in a
// call's error.
type APIError struct {
	Method     string
	Path       string // with /api
	StatusCode int
	Messages   []string // the texts of "errors", or the one of "error"; without a carriage return at the end
	Code       string
	Text       string // the body, when no message could be read from it
	Attempts   int
}

// Error describes the call and the API's answer in one line.
func (e *APIError) Error() string {
	status := http.StatusText(e.StatusCode)

	text := fmt.Sprintf("superspace: %s %s: %d %s", e.Method, e.Path, e.StatusCode, status)
	// A part that only repeats the status adds nothing.
	for _, part := range []string{strings.Join(e.Messages, "; "), shorten(e.Text)} {
		if part != "" && !strings.EqualFold(part, status) {
			text = fmt.Sprintf("%s: %s", text, part)
		}
	}
	if e.Code != "" {
		text = fmt.Sprintf("%s (%s)", text, e.Code)
	}
	if e.Attempts > 1 {
		text = fmt.Sprintf("%s (after %d attempts)", text, e.Attempts)
	}

	return text
}

// Is matches ErrNotFound for a 404 with an empty body, and ErrUnauthorized for a 401. A 404 with a
// body is an unknown path or a proxy's page, not a record that is gone.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrNotFound:
		return e.StatusCode == http.StatusNotFound && len(e.Messages) == 0 && e.Text == ""
	case ErrUnauthorized:
		return e.StatusCode == http.StatusUnauthorized
	}

	return false
}

// newAPIError reads an answer of 400 or above into an APIError.
func newAPIError(method, path string, status int, body []byte) *APIError {
	apiErr := &APIError{
		Method:     method,
		Path:       path,
		StatusCode: status,
	}

	var answered struct {
		Errors []string `json:"errors"`
		Error  string   `json:"error"`
		Code   string   `json:"code"`
	}
	// A body that is not JSON, or has another shape, leaves what it does not hold empty.
	_ = json.Unmarshal(body, &answered)

	messages := answered.Errors
	if len(messages) == 0 {
		messages = []string{answered.Error}
	}
	for _, message := range messages {
		if message = strings.TrimSuffix(message, "\r"); message != "" {
			apiErr.Messages = append(apiErr.Messages, message)
		}
	}

	apiErr.Code = answered.Code
	if len(apiErr.Messages) == 0 {
		apiErr.Text = strings.TrimSpace(string(body))
	}

	return apiErr
}

// shorten cuts text longer than textShown characters to that many, followed by "...".
func shorten(text string) string {
	runes := []rune(text)
	if len(runes) <= textShown {
		return text
	}

	return fmt.Sprintf("%s...", string(runes[:textShown]))
}

// withoutURL drops the address of every *url.Error in err, as an address can carry a secret in its
// query.
func withoutURL(err error) error {
	var urlErr *url.Error
	for errors.As(err, &urlErr) {
		if urlErr.Err == nil {
			return fmt.Errorf("%s failed", urlErr.Op)
		}

		err = urlErr.Err
	}

	return err
}
