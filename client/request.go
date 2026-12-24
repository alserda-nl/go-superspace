package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// apiURL returns the address of a call under the client's endpoint, each segment escaped. An
// empty segment, "." or ".." would ask for another path, so it fails with ErrInvalidArgument.
func (c *Client) apiURL(segments []string, query url.Values) (*url.URL, error) {
	escaped := make([]string, len(segments))
	for i, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, fmt.Errorf("%w: a zone or record ID is empty, \".\" or \"..\", in /%s", ErrInvalidArgument, strings.Join(segments, "/"))
		}

		escaped[i] = url.PathEscape(segment)
	}

	address := *c.endpoint
	address.Path = strings.Join(append([]string{c.endpoint.Path}, segments...), "/")
	address.RawPath = strings.Join(append([]string{c.endpoint.EscapedPath()}, escaped...), "/")
	address.RawQuery = query.Encode()

	return &address, nil
}

// callFor sends a call and returns the answer's member name, which must hold each of the required
// fields; when the member is a list, each of its entries must.
func callFor[T any](ctx context.Context, c *Client, method string, segments []string, query url.Values, body any, name string, required ...string) (T, error) {
	var none T

	got, err := c.call(ctx, method, segments, query, body)
	if err != nil {
		return none, err
	}

	raw, err := got.member(name, required)
	if err != nil {
		return none, err
	}

	var member T
	if err := json.Unmarshal(raw, &member); err != nil {
		return none, got.errorf("decoding %s: %w: %s", name, err, got.shown(raw))
	}

	return member, nil
}

// callWithoutResult sends a call whose answer holds nothing to read. A body that is not JSON is
// the page of something other than the API, so it fails.
func (c *Client) callWithoutResult(ctx context.Context, method string, segments []string, body any) error {
	got, err := c.call(ctx, method, segments, nil, body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(got.body)) > 0 && !json.Valid(got.body) {
		return got.errorf("%s is not JSON: %s", got.describe(), got.shown(got.body))
	}

	return nil
}

// call sends a request to the API path made of segments, with body as JSON when there is one,
// and returns the answer.
func (c *Client) call(ctx context.Context, method string, segments []string, query url.Values, body any) (*answer, error) {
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

	return c.exchange(ctx, method, address, content)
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
	if contentType := a.header.Get("Content-Type"); contentType != "" {
		return fmt.Sprintf("the %d answer (%s)", a.status, contentType)
	}

	return fmt.Sprintf("the %d answer", a.status)
}

// errorf returns an error about an answer that is a success, led by its request as every error of
// a call is. The API answered a create with a success, so its record is most likely stored.
func (a *answer) errorf(format string, args ...any) error {
	err := fmt.Errorf("superspace: %s %s: %w", a.method, a.path, fmt.Errorf(format, args...))
	if a.method == http.MethodPost {
		return fmt.Errorf("%w; %s", err, maybeStored)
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
		return nil, a.errorf("decoding %s: %w: %s", a.describe(), err, a.shown(a.body))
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
	}

	return raw, nil
}

// blank reports whether a JSON value is missing, null or an empty string.
func blank(value json.RawMessage) bool {
	return len(value) == 0 || string(value) == "null" || string(value) == `""`
}

// callKey carries a call's callInfo in the context of its requests.
type callKey struct{}

// callInfo is what the requests of one call share.
type callInfo struct {
	// number ties the lines of one call together in the log.
	number int64
	// note is what the retries add to the call's error: why they stopped.
	note string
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
func (c *Client) exchange(ctx context.Context, method string, address *url.URL, content []byte) (*answer, error) {
	path := address.EscapedPath()

	var body io.Reader
	if content != nil {
		// A bytes.Reader lets the retries send the body again.
		body = bytes.NewReader(content)
	}

	info := &callInfo{number: c.calls.Add(1)}
	request, err := http.NewRequestWithContext(context.WithValue(ctx, callKey{}, info), method, address.String(), body)
	if err != nil {
		return nil, fmt.Errorf("superspace: %s %s: %w", method, path, err)
	}

	request.Header.Set("Accept", jsonMediaType)
	if content != nil {
		request.Header.Set("Content-Type", jsonMediaType)
	}

	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, unanswered(method, path, info, response, err)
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
		readErr = fmt.Errorf("reading %s: %w", got.describe(), readErr)
	}

	if got.status >= http.StatusMultipleChoices {
		apiErr := newAPIError(method, path, got.status, got.body, c.hide)
		apiErr.Attempts = attemptOf(response.Request)
		apiErr.note = info.note
		apiErr.cause = readErr

		return nil, apiErr
	}
	if readErr != nil {
		return nil, got.errorf("%w", readErr)
	}

	return got, nil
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
			Attempts:   attemptOf(response.Request),
			cause:      withoutURL(err),
		}
	}

	err = fmt.Errorf("superspace: %s %s: %w", method, path, withoutURL(err))
	// Nothing says the API did not carry out a create that reached it.
	if method == http.MethodPost && info.reached {
		return fmt.Errorf("%w; %s", err, maybeStored)
	}

	return err
}

// hide takes the key out of text that goes into an error, also as JSON can write its slashes.
func (c *Client) hide(text string) string {
	key := c.key()

	return strings.NewReplacer(key, hidden, strings.ReplaceAll(key, "/", `\/`), hidden).Replace(text)
}

// answerLimit is the most of an answer the client reads, so an answer that does not end cannot
// fill the memory.
const answerLimit = 32 << 20

// readAnswer reads body up to answerLimit. It returns what it read, also when it fails: for a
// longer body, or for one that breaks off.
func readAnswer(body io.Reader) ([]byte, error) {
	content, err := io.ReadAll(io.LimitReader(body, answerLimit+1))
	if err != nil {
		return content, err
	}
	if len(content) > answerLimit {
		return content[:answerLimit], fmt.Errorf("it is longer than %d MiB, the most the client reads", answerLimit>>20)
	}

	return content, nil
}

// attemptOf returns the number the retries gave req's attempt, or 0 for a nil req or one the
// retries did not send.
func attemptOf(req *http.Request) int {
	if req == nil {
		return 0
	}

	attempt, _ := req.Context().Value(attemptKey{}).(int)

	return attempt
}
