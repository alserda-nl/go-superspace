package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
)

// apiURL returns the address of a call under the client's endpoint, each segment escaped. An
// empty segment, "." or "..", or one with a slash or a backslash, can ask for another path, so it
// fails with ErrInvalidArgument.
func (c *Client) apiURL(segments []string, query url.Values) (*url.URL, error) {
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		if segment == "" || segment == "." || segment == ".." || strings.ContainsAny(segment, `/\`) {
			return nil, fmt.Errorf("%w: a zone or record ID is empty, \".\" or \"..\", or holds \"/\" or \"\\\", in /%s", ErrInvalidArgument, strings.Join(segments, "/"))
		}

		escaped[i] = url.PathEscape(segment)
	}

	address := *c.endpoint
	address.Path = strings.Join(append([]string{c.endpoint.Path}, segments...), "/")
	address.RawPath = strings.Join(append([]string{c.endpoint.EscapedPath()}, escaped...), "/")
	address.RawQuery = query.Encode()

	return &address, nil
}

// The members' names in a request and in an answer.
const (
	nameMember  = "name"
	siteMember  = "site"
	ttlMember   = "ttl"
	typeMember  = "record_type"
	valueMember = "value"
	jsonNull    = "null"
)

// callFor sends a call and returns the answer's member name, which must hold each of the required
// fields; when the member is a list, each of its entries must.
func callFor[T any](ctx context.Context, c *Client, method string, segments []string, query url.Values, body any, name string, required ...string) (T, error) {
	got, err := c.call(ctx, method, segments, query, nil, body)
	if err != nil {
		var none T
		return none, err
	}

	return memberAs[T](got, name, required...)
}

// memberAs returns the answer's member called name, which must hold each of the required fields.
func memberAs[T any](got *answer, name string, required ...string) (T, error) {
	var none, member T

	raw, err := got.member(name, required)
	if err != nil {
		return none, err
	}

	if err := json.Unmarshal(raw, &member); err != nil {
		return none, got.errorf("decoding %s: %w: %s", name, hiding(got.hide, err), got.shown(raw))
	}

	return member, nil
}

// callWithoutResult sends a call whose answer holds nothing to read. A body that is not JSON is
// the page of something other than the API, so it fails.
func (c *Client) callWithoutResult(ctx context.Context, method string, segments []string, body any) error {
	got, err := c.call(ctx, method, segments, nil, nil, body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(got.body)) > 0 && !json.Valid(got.body) {
		return got.errorf("%s is not JSON: %s", got.describe(), got.shown(got.body))
	}

	return nil
}

// call sends a request to the API path made of segments, with header among its headers and body
// as JSON when there is one, and returns the answer.
func (c *Client) call(ctx context.Context, method string, segments []string, query url.Values, header http.Header, body any) (*answer, error) {
	address, err := c.apiURL(segments, query)
	if err != nil {
		return nil, err
	}

	var content []byte
	if body != nil {
		if content, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("superspace: %s %s: encoding the body: %w", method, address.EscapedPath(), err)
		}
	}

	return c.exchange(ctx, method, address, header, content)
}

// answer is what a request got back, read whole.
type answer struct {
	// method and path are the request's, for an error about its answer.
	method, path string
	status       int
	header       http.Header
	body         []byte
	// hide takes the key out of a text.
	hide func(string) string
}

// describe names an answer by its status and its content type, if any: "the 200 answer
// (text/html)".
func (a *answer) describe() string {
	if contentType := a.hide(a.header.Get("Content-Type")); contentType != "" {
		return fmt.Sprintf("the %d answer (%s)", a.status, contentType)
	}

	return fmt.Sprintf("the %d answer", a.status)
}

// errorf returns an error about an answer that is a success, led by its request as every error of
// a call is. The API answered a create with a success, so what it creates is most likely stored.
func (a *answer) errorf(format string, args ...any) error {
	err := fmt.Errorf("superspace: %s %s: %w", a.method, a.path, fmt.Errorf(format, args...))
	switch a.method {
	case http.MethodPost:
		return fmt.Errorf("%w; %w", err, ErrMaybeStored)
	case http.MethodPatch, http.MethodDelete:
		return fmt.Errorf("%w; %s", err, maybeCarriedOut)
	}

	return err
}

// shown returns a part of the body as an error shows it: without the key, which an answer can
// repeat from the request's headers, on one line and cut to textShown characters.
func (a *answer) shown(raw []byte) string {
	return shorten(a.hide(string(raw)))
}

// member returns the answer's member called name. It fails when the answer is no JSON object or
// lacks the member, and when the member, or an entry of a member that is a list, lacks one of the
// required fields.
func (a *answer) member(name string, required []string) (json.RawMessage, error) {
	if len(bytes.TrimSpace(a.body)) == 0 {
		return nil, a.errorf("%s is empty", a.describe())
	}

	var members map[string]json.RawMessage
	if err := json.Unmarshal(a.body, &members); err != nil {
		return nil, a.errorf("decoding %s: %w: %s", a.describe(), hiding(a.hide, err), a.shown(a.body))
	}

	raw := members[name]
	if blank(raw) {
		return nil, a.errorf("%s holds no %s: %s", a.describe(), name, a.shown(a.body))
	}

	var entries []json.RawMessage
	isList := json.Unmarshal(raw, &entries) == nil
	if !isList {
		entries = []json.RawMessage{raw}
	}

	subject := fmt.Sprintf("the %s", name)
	for i, entry := range entries {
		if isList {
			subject = fmt.Sprintf("entry %d of the %s", i+1, name)
		}

		// An entry that is no object has none of the fields.
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(entry, &fields)
		for _, field := range required {
			if blank(fields[field]) {
				return nil, a.errorf("%s of %s holds no %s: %s", subject, a.describe(), field, a.shown(entry))
			}
		}

		if err := a.checkRecords(name, subject, entry, fields); err != nil {
			return nil, err
		}
	}

	return raw, nil
}

// checkRecords checks what a record holds in each record of the member called name: in the member
// itself, or in the records of a zone. subject names the entry that fields are of.
func (a *answer) checkRecords(name, subject string, entry json.RawMessage, fields map[string]json.RawMessage) error {
	switch name {
	case recordKey:
		return a.checkRecord(subject, entry)
	case zoneKey:
		// Records that are no list fail when they are decoded.
		var records []json.RawMessage
		_ = json.Unmarshal(fields["records"], &records)
		for i, record := range records {
			if err := a.checkRecord(fmt.Sprintf("entry %d of the records of %s", i+1, subject), record); err != nil {
				return err
			}
		}
	}

	return nil
}

// checkRecord fails when record lacks a member that would decode as a value the API did not give:
// a missing type reads as an A record. subject names the record in the error.
func (a *answer) checkRecord(subject string, record json.RawMessage) error {
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(record, &fields)

	lacked := ""
	for _, member := range []string{siteMember, nameMember} {
		if _, ok := fields[member]; !ok {
			lacked = member
		}
	}
	for _, member := range []string{ttlMember, valueMember, typeMember} {
		if value, ok := fields[member]; !ok || string(value) == jsonNull {
			lacked = member
		}
	}
	if blank(fields["id"]) {
		lacked = "id"
	}
	if lacked == "" {
		return nil
	}

	return a.errorf("%s of %s holds no %s: %s", subject, a.describe(), lacked, a.shown(record))
}

// blank reports whether a JSON value is missing, null or a string of nothing but white space.
func blank(value json.RawMessage) bool {
	var text string

	// A null reads as the empty string.
	return len(value) == 0 || json.Unmarshal(value, &text) == nil && strings.TrimSpace(text) == ""
}

// callKey carries a call's callInfo in the context of its requests.
type callKey struct{}

// callInfo is what the requests of one call share.
type callInfo struct {
	// number ties the lines of one call together in the log.
	number int64
	// note is what the retries add to the call's error: why they stopped.
	note string
	// sent is how often the request was sent, on the last redirect's way when it was redirected.
	sent int
	// serverErrored says an attempt was answered 5xx other than 501, so the API may have carried it out.
	serverErrored bool
	// reached says the last attempt can have reached the API and got no 429, which refuses it.
	reached bool
}

// callOf returns req's call, an empty one for a request the client did not make.
func callOf(req *http.Request) *callInfo {
	if info, ok := req.Context().Value(callKey{}).(*callInfo); ok {
		return info
	}

	return &callInfo{}
}

// exchange sends one request, with content as its JSON body when it is not nil, and returns the
// answer. One that is no success becomes an *APIError, a redirect the client does not follow too,
// and one longer than answerLimit fails.
func (c *Client) exchange(ctx context.Context, method string, address *url.URL, header http.Header, content []byte) (*answer, error) {
	path := address.EscapedPath()
	request, err := c.newRequest(ctx, method, address, header, content)
	if err != nil {
		return nil, fmt.Errorf("superspace: %s %s: %w", method, path, err)
	}

	info := callOf(request)
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, unanswered(method, path, info, response, hiding(c.hide, withoutURL(err)))
	}
	defer func() { _ = response.Body.Close() }()

	got := &answer{
		method: method,
		path:   path,
		status: response.StatusCode,
		header: response.Header,
		hide:   c.hide,
	}
	var readErr error
	if got.body, readErr = readAnswer(response.Body); readErr != nil {
		// A body that broke off is logged where it is read.
		if c.logger != nil && errors.Is(readErr, errTooLong) {
			c.logger.LogAttrs(ctx, slog.LevelWarn, unreadMessage, append(requestAttrs(request), slog.String("error", readErr.Error()))...)
		}
		readErr = fmt.Errorf("reading %s: %w", got.describe(), readErr)
	}

	if got.status >= http.StatusMultipleChoices {
		apiErr := newAPIError(got)
		apiErr.endpoint = schemeHostAndPath(c.endpoint)
		apiErr.Attempts = info.sent
		apiErr.note = info.note
		apiErr.serverErrored = info.serverErrored
		apiErr.cause = readErr

		return nil, apiErr
	}
	if readErr != nil {
		return nil, got.errorf("%w", readErr)
	}

	return got, nil
}

// newRequest returns the request of a new call, with header among its headers and content as its
// JSON body when it is not nil.
func (c *Client) newRequest(ctx context.Context, method string, address *url.URL, header http.Header, content []byte) (*http.Request, error) {
	var body io.Reader
	if content != nil {
		// A bytes.Reader lets the retries send the body again.
		body = bytes.NewReader(content)
	}

	info := &callInfo{number: c.calls.Add(1)}
	request, err := http.NewRequestWithContext(context.WithValue(ctx, callKey{}, info), method, address.String(), body)
	if err != nil {
		return nil, err
	}

	maps.Copy(request.Header, header)
	request.Header.Set("Accept", jsonMediaType)
	if content != nil {
		request.Header.Set("Content-Type", jsonMediaType)
	}

	return request, nil
}

// unanswered is the error of a call that Go gave no answer to read for: Go's own error, or an
// *APIError for the answer that asked for a redirect the client did not follow.
func unanswered(method, path string, info *callInfo, response *http.Response, err error) error {
	if response != nil {
		// Go gives the answer that asked for the redirect, its body closed.
		return &APIError{
			Method:     method,
			Path:       path,
			StatusCode: response.StatusCode,
			Attempts:   info.sent,
			// An attempt before the redirect may have been answered 5xx.
			serverErrored: info.serverErrored,
			cause:         err,
		}
	}

	err = fmt.Errorf("superspace: %s %s: %w", method, path, err)
	// Nothing says the API did not carry out a call that reached it, or a change that was answered 5xx before.
	switch {
	case method == http.MethodPost && info.reached:
		return fmt.Errorf("%w; %w", err, ErrMaybeStored)
	case (method == http.MethodPatch || method == http.MethodDelete) && (info.reached || info.serverErrored):
		return fmt.Errorf("%w; %s", err, maybeCarriedOut)
	}

	return err
}

// hide takes the key out of text that goes into an error, also as JSON can write its slashes.
func (c *Client) hide(text string) string {
	key := c.key()

	return strings.NewReplacer(key, hidden, strings.ReplaceAll(key, "/", `\/`), hidden).Replace(text)
}

// hiddenError is an error whose text does not hold the key; errors.Is and errors.As find its cause.
type hiddenError struct {
	text  string
	cause error
}

func (e *hiddenError) Error() string {
	return e.text
}

func (e *hiddenError) Unwrap() error {
	return e.cause
}

// hiding returns err with its text passed through hide.
func hiding(hide func(string) string, err error) error {
	return &hiddenError{
		text:  hide(err.Error()),
		cause: err,
	}
}

// answerLimit is the most of an answer the client reads, so an answer that does not end cannot
// fill the memory.
const answerLimit = 32 << 20

// errTooLong is readAnswer's error for a body over answerLimit.
var errTooLong = fmt.Errorf("it is longer than %d MiB, the most the client reads", answerLimit>>20)

// readAnswer reads body up to answerLimit. It returns what it read, also when it fails: for a
// longer body, or for one that breaks off.
func readAnswer(body io.Reader) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(body, answerLimit+1))
	if err != nil {
		return content, err
	}
	if len(content) > answerLimit {
		return content[:answerLimit], errTooLong
	}

	return content, nil
}

// attemptOf returns the number the retries gave req's attempt, or 0 for one they did not send.
func attemptOf(req *http.Request) int {
	attempt, _ := req.Context().Value(attemptKey{}).(int)

	return attempt
}
