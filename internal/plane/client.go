// Package plane is a client for the REST API v1 of a self-hosted Plane
// Community Edition instance. Community Edition serves v1 only.
package plane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client calls one workspace of one Plane instance.
type Client struct {
	BaseURL   string // instance origin, such as https://plane.example.com
	APIKey    string
	Workspace string // workspace slug
	HTTP      *http.Client
	// MaxRetries bounds how often a request rate-limited with 429 is retried.
	MaxRetries int
	// Sleep waits between retries; tests replace it.
	Sleep func(time.Duration)
}

// New returns a client with a 30-second request timeout.
func New(baseURL, apiKey, workspace string) *Client {
	return &Client{
		BaseURL:    strings.TrimRight(baseURL, "/"),
		APIKey:     apiKey,
		Workspace:  workspace,
		HTTP:       &http.Client{Timeout: 30 * time.Second},
		MaxRetries: 5,
		Sleep:      time.Sleep,
	}
}

// APIError is a non-2xx response.
type APIError struct {
	Method string
	Path   string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 500 {
		body = body[:500] + "..."
	}
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.Path, e.Status, body)
}

// IsNotFound reports whether err is an HTTP 404 from Plane.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// WorkspacePath prefixes path with this client's workspace.
func (c *Client) WorkspacePath(path string) string {
	return "workspaces/" + url.PathEscape(c.Workspace) + "/" + strings.TrimLeft(path, "/")
}

// Do sends one request to /api/v1/<path> and decodes a JSON response into
// out when out is not nil. path must end with a slash, as Plane requires.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	raw, err := c.Raw(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", method, path, err)
	}
	return nil
}

// Raw sends one request and returns the response body unparsed.
func (c *Client) Raw(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
	}
	u := c.BaseURL + "/api/v1/" + strings.TrimLeft(path, "/")
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-API-Key", c.APIKey)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%s %s: read response: %w", method, path, err)
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < c.MaxRetries {
			c.Sleep(retryAfter(resp.Header.Get("Retry-After"), attempt))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			return nil, &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: string(data)}
		}
		return data, nil
	}
}

// retryAfter reads a Retry-After header in seconds, falling back to an
// exponential backoff starting at one second.
func retryAfter(header string, attempt int) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && s >= 0 {
		return time.Duration(s) * time.Second
	}
	return time.Second << attempt
}

// page is one page of a cursor-paginated list.
type page[T any] struct {
	Results         []T    `json:"results"`
	NextCursor      string `json:"next_cursor"`
	NextPageResults bool   `json:"next_page_results"`
}

// perPage is the page size for every list; Plane accepts up to 1000.
const perPage = 100

// List fetches every page of a paginated list, or stops once keep has
// accepted limit items when limit > 0. keep may be nil to accept every item.
func List[T any](ctx context.Context, c *Client, path string, query url.Values, limit int, keep func(T) bool) ([]T, error) {
	q := url.Values{}
	for k, v := range query {
		q[k] = v
	}
	q.Set("per_page", strconv.Itoa(perPage))
	var out []T
	for {
		var p page[T]
		if err := c.Do(ctx, http.MethodGet, path, q, nil, &p); err != nil {
			return nil, err
		}
		for _, item := range p.Results {
			if keep != nil && !keep(item) {
				continue
			}
			out = append(out, item)
			if limit > 0 && len(out) >= limit {
				return out, nil
			}
		}
		if !p.NextPageResults || p.NextCursor == "" {
			return out, nil
		}
		q.Set("cursor", p.NextCursor)
	}
}
