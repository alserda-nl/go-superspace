package client

import (
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// New's defaults.
const (
	defaultEndpoint   = "https://control.superspace.nl/api"
	defaultMaxRetries = 3
	defaultRetryWait  = 200 * time.Millisecond
	// defaultRateLimitTimeout outlasts the 10 minutes the API's documentation counts requests in.
	defaultRateLimitTimeout = 11 * time.Minute
)

// Client calls the Superspace DNS API. It is safe for concurrent use, and all its calls wait
// together after a 429.
type Client struct {
	// Zones holds the calls for zones.
	Zones *ZonesArea
	// Records holds the calls for the records of a zone.
	Records *RecordsArea

	// httpClient sends every request through the key, the retries and the log.
	httpClient *http.Client
	// endpoint is the API's address, without a trailing slash.
	endpoint *url.URL
	// key gives the API key, to keep it out of the errors.
	key apiKey
	// logger gets the line about a body too long to read; nil logs nothing.
	logger *slog.Logger
	// calls numbers the calls, for the log.
	calls atomic.Int64
}

// Option changes how New makes a Client.
type Option func(*config)

// config is what the options set.
type config struct {
	endpoint   string
	httpClient *http.Client
	// maxRetries is how often a 5xx that allows it is tried again.
	maxRetries int
	// retryWait is the wait after the first 5xx.
	retryWait time.Duration
	// rateLimitTimeout is how long refused requests are tried again.
	rateLimitTimeout time.Duration
	// logger gets the log's lines; nil logs nothing.
	logger *slog.Logger
}

// check refuses the settings New cannot use, but for the endpoint, which New reads itself.
func (c *config) check() error {
	switch {
	case c.httpClient == nil:
		return fmt.Errorf("%w: the HTTP client cannot be nil", ErrInvalidConfig)
	case c.maxRetries < 0:
		return fmt.Errorf("%w: the number of retries is %d, it cannot be negative", ErrInvalidConfig, c.maxRetries)
	case c.retryWait < 0:
		return fmt.Errorf("%w: the retry wait is %s, it cannot be negative", ErrInvalidConfig, c.retryWait)
	case c.rateLimitTimeout < 0:
		return fmt.Errorf("%w: the rate limit timeout is %s, it cannot be negative", ErrInvalidConfig, c.rateLimitTimeout)
	}

	return nil
}

// WithEndpoint sets the API's address with its path, https://control.superspace.nl/api by
// default. A test points it at the fake: WithEndpoint(fake.Endpoint()).
func WithEndpoint(endpoint string) Option {
	return func(c *config) { c.endpoint = endpoint }
}

// WithHTTPClient makes the Client send through a copy of httpClient, with its transport as it is
// set up. Its Timeout also cuts a wait after a 429, and its CheckRedirect is asked after the
// Client's own checks, in place of Go's stop after 10 redirects.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *config) { c.httpClient = httpClient }
}

// WithLogger turns logging on: a line per attempt, at Debug, or at Warn when it got no answer, a
// 429 or a 5xx other than 501, and a line at Warn per wait, per give-up on a wait and per body
// that could not be read. Never a header or a body.
func WithLogger(logger *slog.Logger) Option {
	return func(c *config) { c.logger = logger }
}

// WithMaxRetries sets how often a call is tried again after a 500, 502, 503 or 504, 3 by default;
// a POST is not. 0 turns off every retry, the one after a 429 included.
func WithMaxRetries(maxRetries int) Option {
	return func(c *config) { c.maxRetries = maxRetries }
}

// WithRetryWait sets the wait after a call's first 5xx, 200 milliseconds by default; 0 tries again
// at once. It doubles per retry, 5 seconds at most, plus or minus 20 percent. A longer Retry-After,
// of up to a minute, is waited instead, with up to 20 percent on top.
func WithRetryWait(wait time.Duration) Option {
	return func(c *config) { c.retryWait = wait }
}

// WithRateLimitTimeout sets how long the Client waits in all while the API answers nothing but 429,
// 11 minutes by default, before it returns the 429. 0 never tries again after a 429. The attempts'
// own time comes on top, and the call's context is what bounds the whole.
func WithRateLimitTimeout(timeout time.Duration) Option {
	return func(c *config) { c.rateLimitTimeout = timeout }
}

// New makes a Client that sends apiKey as a bearer token. A key or an option New cannot use fails
// with ErrInvalidConfig, such as an empty key or an http endpoint on another machine.
func New(apiKey string, opts ...Option) (*Client, error) {
	cfg := config{
		endpoint:         defaultEndpoint,
		httpClient:       &http.Client{},
		maxRetries:       defaultMaxRetries,
		retryWait:        defaultRetryWait,
		rateLimitTimeout: defaultRateLimitTimeout,
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	if err := checkKey(apiKey); err != nil {
		return nil, err
	}
	endpoint, err := parseEndpoint(cfg.endpoint)
	if err != nil {
		return nil, err
	}
	if err := cfg.check(); err != nil {
		return nil, err
	}

	key := keyOf(apiKey)
	httpClient := *cfg.httpClient
	httpClient.Transport = transports(key, cfg, endpoint)
	httpClient.CheckRedirect = redirectCheck(endpoint, cfg.httpClient.CheckRedirect)

	client := &Client{
		httpClient: &httpClient,
		endpoint:   endpoint,
		key:        key,
		logger:     cfg.logger,
	}
	client.Zones = &ZonesArea{client: client}
	client.Records = &RecordsArea{client: client}

	return client, nil
}

// checkKey refuses a key that is empty or that a header cannot carry, without showing it.
func checkKey(key string) error {
	switch {
	case key == "":
		return fmt.Errorf("%w: the API key is empty", ErrInvalidConfig)
	case strings.ContainsFunc(key, spaceOrControl):
		return fmt.Errorf("%w: the API key holds white space or a control character, such as a line break at its end", ErrInvalidConfig)
	}

	return nil
}

// spaceOrControl reports whether r is white space or a control character; the client refuses both
// anywhere in a key and in an account ID.
func spaceOrControl(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

// transports builds the chain every request goes through: the key, the retries, the log, then the
// transport that sends it.
func transports(key apiKey, cfg config, endpoint *url.URL) http.RoundTripper {
	base := cfg.httpClient.Transport
	if base == nil {
		base = pinging(http.DefaultTransport)
	}

	logged := base
	if cfg.logger != nil {
		logged = &loggingTransport{
			next:   base,
			logger: cfg.logger,
		}
	}

	return &keyTransport{
		next:     newRetryTransport(logged, cfg),
		endpoint: endpoint,
		key:      key,
	}
}

// maxRedirects is how many redirects a request follows when the caller's http.Client has no
// CheckRedirect of its own, the same as Go's default.
const maxRedirects = 10

// redirectCheck returns the Client's CheckRedirect. It refuses a redirect that changes the method,
// as Go does to a write answered 301, 302 or 303, and one to another scheme or host than the
// endpoint's, where the key does not go. Any other is left to callerCheck, or to Go's default.
func redirectCheck(endpoint *url.URL, callerCheck func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if req.Method != via[0].Method {
			return fmt.Errorf("the redirect to %s would turn the %s into a %s", req.URL.EscapedPath(), via[0].Method, req.Method)
		}
		if !onEndpoint(req.URL, endpoint) {
			return fmt.Errorf("the redirect would send the request to %s://%s, not to the endpoint's scheme and host", req.URL.Scheme, req.URL.Host)
		}
		if callerCheck != nil {
			return callerCheck(req, via)
		}
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}

		return nil
	}
}

// newRetryTransport returns the retries around next, with turns of their own and what cfg sets.
func newRetryTransport(next http.RoundTripper, cfg config) *retryTransport {
	return &retryTransport{
		next:             next,
		turns:            newTurns(),
		maxRetries:       cfg.maxRetries,
		firstWait:        cfg.retryWait,
		rateLimitTimeout: cfg.rateLimitTimeout,
		logger:           cfg.logger,
		randFloat:        rand.Float64,
	}
}

// pingAfter is how long an HTTP/2 connection may be silent before the client checks it.
const pingAfter = 15 * time.Second

// pinging returns a copy of base that checks a silent HTTP/2 connection with a ping, as Go goes on
// sending over one that died. It returns base itself when that is no *http.Transport.
func pinging(base http.RoundTripper) http.RoundTripper {
	transport, ok := base.(*http.Transport)
	if !ok {
		return base
	}

	transport = transport.Clone()
	settings := http.HTTP2Config{}
	if transport.HTTP2 != nil {
		settings = *transport.HTTP2
	}
	if settings.SendPingTimeout == 0 {
		settings.SendPingTimeout = pingAfter
	}
	transport.HTTP2 = &settings

	return transport
}

// parseEndpoint returns the endpoint parsed, without the slashes at its end, when it is https, or
// http to this machine, without a user, a query or a fragment. It fails with ErrInvalidConfig
// otherwise.
func parseEndpoint(address string) (*url.URL, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		// The parser's own text quotes part of the address, which can hold a password.
		return nil, fmt.Errorf("%w: the endpoint is not an address", ErrInvalidConfig)
	}

	shown := schemeHostAndPath(parsed)
	switch {
	case parsed.User != nil:
		return nil, fmt.Errorf("%w: the endpoint %q holds a user or password; give the key to New instead", ErrInvalidConfig, shown)
	case parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "":
		return nil, fmt.Errorf("%w: the endpoint %q was given with a query or a fragment; leave it out", ErrInvalidConfig, shown)
	case (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "":
		return nil, fmt.Errorf("%w: the endpoint %q needs https:// and a host, as in %s", ErrInvalidConfig, shown, defaultEndpoint)
	case strings.HasSuffix(parsed.Host, ":"):
		return nil, fmt.Errorf("%w: the endpoint %q has a colon without a port", ErrInvalidConfig, shown)
	case parsed.Scheme == "http" && !isLoopback(parsed.Hostname()):
		return nil, fmt.Errorf("%w: the endpoint %q would send the key unencrypted; http is for this machine only", ErrInvalidConfig, shown)
	}

	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawPath = strings.TrimRight(parsed.RawPath, "/")

	return parsed, nil
}

// schemeHostAndPath returns address without a user, a password, a query or a fragment.
func schemeHostAndPath(address *url.URL) string {
	shown := url.URL{
		Scheme:  address.Scheme,
		Host:    address.Host,
		Path:    address.Path,
		RawPath: address.RawPath,
	}

	return shown.String()
}

// isLoopback reports whether host is this machine: localhost or a loopback address.
func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}
