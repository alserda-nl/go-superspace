package client

import (
	"log/slog"
	"net/http"
	"time"
)

// loggingTransport logs one line per attempt: the path without its query, and never a header or a
// body, as a header holds the API key. An error's text is as the transport under it gave it.
type loggingTransport struct {
	// next sends the request on.
	next http.RoundTripper
	// logger gets the lines.
	logger *slog.Logger
}

// RoundTrip sends the request and logs the attempt, at the level levelOf picks.
func (l *loggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	response, err := l.next.RoundTrip(req)

	attributes := append(requestAttrs(req), slog.Int("attempt", attemptOf(req)), slog.Duration("duration", time.Since(start)))
	if err != nil {
		attributes = append(attributes, slog.String("error", withoutURL(err).Error()))
	} else {
		attributes = append(attributes, slog.Int("status", response.StatusCode))
	}

	l.logger.LogAttrs(req.Context(), levelOf(response, err), "superspace request", attributes...)

	return response, err
}

// unreadMessage is the line's message for a body that could not be read whole.
const unreadMessage = "superspace answer not read whole"

// requestAttrs returns what every line says of a request: the number of its call, which ties the
// lines of one call together, its method and its path.
func requestAttrs(req *http.Request) []slog.Attr {
	return []slog.Attr{
		slog.Int64("call", callOf(req).number),
		slog.String("method", req.Method),
		slog.String("path", req.URL.EscapedPath()),
	}
}

// levelOf returns Warn for an attempt that got no answer or a temporary status, a 429 or a 5xx
// other than 501, and Debug for any other.
func levelOf(response *http.Response, err error) slog.Level {
	if err != nil || temporary(response.StatusCode) {
		return slog.LevelWarn
	}

	return slog.LevelDebug
}
