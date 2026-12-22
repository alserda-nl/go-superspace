package client

import (
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// New's defaults.
const (
	defaultEndpoint   = "https://control.superspace.nl/api"
	defaultMaxRetries = 3
	defaultRetryWait  = 200 * time.Millisecond
	// defaultRateLimitTimeout outlasts the window of 10 minutes the API counts requests in.
	defaultRateLimitTimeout = 11 * time.Minute
	// headerTimeout is how long one attempt waits for the answer's headers.
	headerTimeout = 60 * time.Second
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
	// logger gets one line per attempt and per wait after a 429; nil logs nothing.
	logger *slog.Logger
}

// check refuses the settings New cannot use, but for the endpoint, which New reads itself.
func (c *config) check() error {
	if c.httpClient == nil {
		return fmt.Errorf("%w: the HTTP client cannot be nil", ErrInvalidConfig)
	}
	if c.maxRetries < 0 || c.retryWait < 0 {
		return fmt.Errorf("%w: retries %d and retry wait %s cannot be negative", ErrInvalidConfig, c.maxRetries, c.retryWait)
	}
	if c.rateLimitTimeout < 0 {
		return fmt.Errorf("%w: a rate limit timeout of %s cannot be negative", ErrInvalidConfig, c.rateLimitTimeout)
	}

	return nil
}

// WithEndpoint sets the API's address, https://control.superspace.nl/api by default. A test
// points it at the fake: WithEndpoint(fake.URL + "/api").
func WithEndpoint(endpoint string) Option {
	return func(c *config) { c.endpoint = endpoint }
}

// WithHTTPClient makes the Client send through a copy of httpClient, with its transport and that
// transport's timeouts. Its Timeout also cuts a wait after a 429.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *config) { c.httpClient = httpClient }
}

// WithLogger turns logging on: one line per attempt and one at Warn per wait after a 429, never
// with a header or a body.
func WithLogger(logger *slog.Logger) Option {
	return func(c *config) { c.logger = logger }
}

// WithMaxRetries sets how often a call is tried again after a 500, 502, 503 or 504, 3 by default;
// a POST is not. 0 sends every request once, a refused one too.
func WithMaxRetries(maxRetries int) Option {
	return func(c *config) { c.maxRetries = maxRetries }
}

// WithRetryWait sets the wait after a call's first 5xx, 200 milliseconds by default. It doubles per
// retry up to 5 seconds, give or take 20 percent; a Retry-After of up to a minute replaces it.
func WithRetryWait(wait time.Duration) Option {
	return func(c *config) { c.retryWait = wait }
}

// WithRateLimitTimeout sets how long the Client waits in all while the API answers nothing but 429,
// 11 minutes by default, before it returns the 429. 0 never tries again after a 429.
func WithRateLimitTimeout(timeout time.Duration) Option {
	return func(c *config) { c.rateLimitTimeout = timeout }
}

// New makes a Client that sends apiKey as a bearer token. An empty key or an option New cannot use
// fails with ErrInvalidConfig, such as an http endpoint on another machine.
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

	if apiKey == "" {
		return nil, fmt.Errorf("%w: the API key is empty", ErrInvalidConfig)
	}
	endpoint, err := parseAddress(strings.TrimSuffix(cfg.endpoint, "/"))
	if err != nil {
		return nil, err
	}
	if err := cfg.check(); err != nil {
		return nil, err
	}

	httpClient := *cfg.httpClient
	httpClient.Transport = transports(apiKey, cfg, endpoint)
	httpClient.CheckRedirect = redirectCheck(endpoint, cfg.httpClient.CheckRedirect)

	client := &Client{
		httpClient: &httpClient,
		endpoint:   endpoint,
	}
	client.Zones = &ZonesArea{client: client}
	client.Records = &RecordsArea{client: client}

	return client, nil
}

// transports builds the chain every request goes through: the key, the retries, the log, then the
// transport that sends it.
func transports(key string, cfg config, endpoint *url.URL) http.RoundTripper {
	base := cfg.httpClient.Transport
	if base == nil {
		base = defaultTransport()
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
		key:      apiKey(key),
	}
}

// maxRedirects is how many redirects a request follows when the caller's http.Client has no
// CheckRedirect of its own, the same as Go's default.
const maxRedirects = 10

// redirectCheck returns the Client's CheckRedirect: it refuses a redirect that would send a body to
// another scheme or host, and leaves any other to callerCheck, or to Go's default when that is nil.
func redirectCheck(endpoint *url.URL, callerCheck func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if req.Body != nil && req.Body != http.NoBody && !onEndpoint(req.URL, endpoint) {
			return fmt.Errorf("a %d would send the request's body to %s://%s, off the client's endpoint", req.Response.StatusCode, req.URL.Scheme, req.URL.Host)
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

// defaultTransport returns a copy of http.DefaultTransport whose attempts wait at most
// headerTimeout for the answer's headers, or http.DefaultTransport when it is of another kind.
func defaultTransport() http.RoundTripper {
	transport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return http.DefaultTransport
	}

	transport = transport.Clone()
	transport.ResponseHeaderTimeout = headerTimeout

	return transport
}

// parseAddress returns the endpoint parsed when it is https, or http to this machine, without a
// user or a query, and fails with ErrInvalidConfig otherwise.
func parseAddress(address string) (*url.URL, error) {
	parsed, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("%w: the endpoint is not an address: %w", ErrInvalidConfig, withoutURL(err))
	}

	shown := schemeHostAndPath(parsed)
	if parsed.User != nil {
		return nil, fmt.Errorf("%w: the endpoint %q holds a user or password; give the key to New instead", ErrInvalidConfig, shown)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.RawQuery != "" {
		return nil, fmt.Errorf("%w: the endpoint %q is not an http or https address without a query", ErrInvalidConfig, shown)
	}
	if parsed.Scheme == "http" && !isLoopback(parsed.Hostname()) {
		return nil, fmt.Errorf("%w: the endpoint %q would send the key unencrypted; http is for this machine only", ErrInvalidConfig, shown)
	}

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
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}
