// Package httpapi holds what the API-key drivers share: retries with backoff
// for 429 and 5xx, an SSE reader, and error messages scrubbed of keys.
package httpapi

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Backoff is the wait before each retry: 2, 4 and 8 s, so at most 3 retries.
var Backoff = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}

// Sleep waits d or until ctx is done.
type Sleep func(ctx context.Context, d time.Duration) error

// RealSleep is Sleep on the wall clock.
func RealSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Classify turns a non-2xx response body into an error; the drivers know
// their provider's error shape.
type Classify func(status int, body []byte) *provider.Error

// Client sends requests with retries.
type Client struct {
	HTTP     *http.Client // nil uses http.DefaultClient
	Sleep    Sleep        // nil uses RealSleep; tests pass a no-op
	Backoff  []time.Duration
	Classify Classify
	Secret   string // redacted from every error message
}

// Retryable reports whether an error code is retried.
func Retryable(c provider.Code) bool {
	return c == provider.CodeRateLimited || c == provider.CodeUnavailable
}

// Do sends the request built by build, retrying 429 and 5xx responses and
// network errors after each Backoff wait. It returns a 2xx response or an
// *provider.Error whose message is the provider's own, with keys redacted.
func (c *Client) Do(ctx context.Context, build func(context.Context) (*http.Request, error)) (*http.Response, error) {
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	sleep := c.Sleep
	if sleep == nil {
		sleep = RealSleep
	}
	backoff := c.Backoff
	if backoff == nil {
		backoff = Backoff
	}
	for attempt := 0; ; attempt++ {
		req, err := build(ctx)
		if err != nil {
			return nil, c.err(provider.CodeUnavailable, err.Error())
		}
		resp, err := hc.Do(req)
		var perr *provider.Error
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			perr = c.err(provider.CodeUnavailable, err.Error())
		case resp.StatusCode/100 == 2:
			return resp, nil
		default:
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
			_ = resp.Body.Close()
			perr = c.Classify(resp.StatusCode, body)
			perr.Message = auth.Redact(perr.Message, c.Secret)
		}
		if !Retryable(perr.Code) || attempt >= len(backoff) {
			return nil, perr
		}
		if err := sleep(ctx, backoff[attempt]); err != nil {
			return nil, err
		}
	}
}

func (c *Client) err(code provider.Code, msg string) *provider.Error {
	return &provider.Error{Code: code, Message: auth.Redact(msg, c.Secret)}
}

// CodeFor maps an HTTP status to the error taxonomy.
func CodeFor(status int) provider.Code {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return provider.CodeInvalidAPIKey
	case status == http.StatusTooManyRequests:
		return provider.CodeRateLimited
	case status >= 500:
		return provider.CodeUnavailable
	default:
		return provider.CodeUnavailable
	}
}

// IsQuota reports whether a provider message is about credits or spend
// limits rather than a rate limit, so it is not retried.
func IsQuota(msg string) bool {
	m := strings.ToLower(msg)
	for _, w := range []string{"credit", "quota", "spending limit", "billing", "insufficient"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

// SSE reads server-sent events and calls fn with each event's name and data.
// fn returns false to stop. A read error (a broken stream) is returned.
func SSE(r io.Reader, fn func(event, data string) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var event string
	var data []string
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		switch {
		case line == "":
			if len(data) > 0 {
				if !fn(event, strings.Join(data, "\n")) {
					return nil
				}
			}
			event, data = "", nil
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[len("event:"):])
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line[len("data:"):], " "))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(data) > 0 {
		fn(event, strings.Join(data, "\n"))
	}
	return nil
}

// Broken is the error for a stream that ended before the provider said so.
func Broken(name string, err error) *provider.Error {
	msg := i18n.Sprintf("the %s stream ended early", name)
	if err != nil && !errors.Is(err, io.EOF) {
		msg += ": " + err.Error()
	}
	return &provider.Error{Code: provider.CodeUnavailable, Message: msg}
}

// ErrEvent wraps an error as a stream event.
func ErrEvent(e *provider.Error) provider.Event {
	return provider.Event{Kind: provider.EventError, Err: e}
}
