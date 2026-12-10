// Package restorehub is the official Go client for the Restore Hub API
// (Discord verification, server backups and member restore).
//
//	c := restorehub.NewClient(os.Getenv("RESTOREHUB_API_KEY"))
//	for server, err := range c.Servers.IterServers(ctx, nil) { ... }
package restorehub

//go:generate python3 scripts/generate.py

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/url"
	"time"
)

// Version is the SDK version.
const Version = "1.0.0"

// DefaultBaseURL is the production API origin.
const DefaultBaseURL = "https://api.restorehub.net"

// Client talks to the Restore Hub API. It is safe for concurrent use.
type Client struct {
	services

	apiKey     string
	baseURL    string
	httpClient *http.Client
	maxRetries int
	userAgent  string
	sleep      func(context.Context, time.Duration) error
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API origin (default https://api.restorehub.net).
func WithBaseURL(u string) Option { return func(c *Client) { c.baseURL = trimSlash(u) } }

// WithHTTPClient sets the underlying *http.Client (default: 30s timeout).
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.httpClient = h } }

// WithMaxRetries sets how many times a request is retried (default 2).
// 429 is retried for every method; 5xx and network errors only for GET.
func WithMaxRetries(n int) Option { return func(c *Client) { c.maxRetries = n } }

// WithUserAgent appends to the User-Agent header.
func WithUserAgent(ua string) Option { return func(c *Client) { c.userAgent += " " + ua } }

// NewClient returns a client authenticated with an rh_... API key. Public endpoints work with an empty key.
func NewClient(apiKey string, opts ...Option) *Client {
	c := &Client{
		apiKey:     apiKey,
		baseURL:    DefaultBaseURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		maxRetries: 2,
		userAgent:  "restorehub-go/" + Version,
		sleep:      sleepCtx,
	}
	for _, o := range opts {
		o(c)
	}
	c.initServices()
	return c
}

type multipartFile struct {
	field, filename string
	r               io.Reader
	fields          map[string]string
}

type request struct {
	method    string
	path      string
	query     url.Values
	body      any
	multipart *multipartFile
}

func (c *Client) do(ctx context.Context, r *request, out any) error {
	var payload []byte
	contentType := ""
	switch {
	case r.multipart != nil:
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		fw, err := w.CreateFormFile(r.multipart.field, r.multipart.filename)
		if err != nil {
			return err
		}
		if _, err := io.Copy(fw, r.multipart.r); err != nil {
			return err
		}
		for k, v := range r.multipart.fields {
			if v != "" {
				if err := w.WriteField(k, v); err != nil {
					return err
				}
			}
		}
		if err := w.Close(); err != nil {
			return err
		}
		payload, contentType = buf.Bytes(), w.FormDataContentType()
	case r.body != nil:
		b, err := json.Marshal(r.body)
		if err != nil {
			return fmt.Errorf("restorehub: encode body: %w", err)
		}
		payload, contentType = b, "application/json"
	}
	u := c.baseURL + r.path
	if len(r.query) > 0 {
		u += "?" + r.query.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, r.method, u, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		if payload == nil {
			req.Body, req.ContentLength = http.NoBody, 0
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if c.apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.apiKey)
		}
		resp, err := c.httpClient.Do(req)
		var apiErr *APIError
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			err = &ConnectionError{Err: err}
		} else {
			body, rerr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if rerr != nil {
				err = &ConnectionError{Err: rerr}
			} else if resp.StatusCode < 400 {
				if out == nil || len(bytes.TrimSpace(body)) == 0 {
					return nil
				}
				if err := json.Unmarshal(body, out); err != nil {
					return fmt.Errorf("restorehub: decode response: %w", err)
				}
				return nil
			} else {
				apiErr = newAPIError(resp, body)
				err = apiErr
			}
		}
		if attempt >= c.maxRetries || !shouldRetry(r.method, apiErr) {
			return err
		}
		if serr := c.sleep(ctx, backoff(attempt, apiErr)); serr != nil {
			return serr
		}
	}
}

func shouldRetry(method string, e *APIError) bool {
	if e != nil && e.StatusCode == http.StatusTooManyRequests {
		return true
	}
	// Writes are not idempotent: only GETs are retried on 5xx / network errors.
	if method != http.MethodGet {
		return false
	}
	return e == nil || e.StatusCode == 500 || e.StatusCode == 502 || e.StatusCode == 503 || e.StatusCode == 504
}

func backoff(attempt int, e *APIError) time.Duration {
	if e != nil && e.RetryAfter > 0 {
		return min(e.RetryAfter, time.Minute)
	}
	d := min(500*time.Millisecond<<attempt, 8*time.Second)
	return time.Duration(float64(d) * (0.75 + rand.Float64()/2))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

// pageOf extracts items and the next cursor/page from either list shape:
// {"items": [...], "nextCursor": "..."} or {"data": [...], "pagination": {"page", "totalPages"}}.
func pageOf[T any](page any) (items []T, nextCursor string, nextPage int64, err error) {
	raw, err := json.Marshal(page)
	if err != nil {
		return nil, "", 0, err
	}
	var p struct {
		Items      []T     `json:"items"`
		Data       []T     `json:"data"`
		NextCursor *string `json:"nextCursor"`
		Pagination *struct {
			Page       int64 `json:"page"`
			TotalPages int64 `json:"totalPages"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, "", 0, fmt.Errorf("restorehub: decode page: %w", err)
	}
	items = p.Items
	if items == nil {
		items = p.Data
	}
	if p.NextCursor != nil {
		nextCursor = *p.NextCursor
	}
	if nextCursor == "" && p.Pagination != nil && len(items) > 0 && p.Pagination.Page < p.Pagination.TotalPages {
		nextPage = p.Pagination.Page + 1
	}
	return items, nextCursor, nextPage, nil
}
