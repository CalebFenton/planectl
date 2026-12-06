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
	"iter"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// maxRetries bounds how often a request rate-limited with 429 is resent.
	maxRetries = 5
	// maxRetryWait caps one wait, whatever Retry-After asks for.
	maxRetryWait = time.Minute
	// perPage keeps a list that stops early from reading far past its stop;
	// Plane accepts up to 1000.
	perPage = 100
)

// Client calls one workspace of one Plane instance.
type Client struct {
	BaseURL   string // instance origin, such as https://plane.example.com
	Workspace string // workspace slug
	apiKey    string
	http      *http.Client
}

// New returns a client for one workspace of the Plane instance at baseURL.
func New(baseURL, apiKey, workspace string) *Client {
	return &Client{
		BaseURL:   strings.TrimRight(baseURL, "/"),
		Workspace: workspace,
		apiKey:    apiKey,
		http: &http.Client{
			Timeout: 30 * time.Second,
			// Plane answers a path without its trailing slash with 301.
			// Following it would resend a POST, PATCH or DELETE as a GET,
			// and send X-Api-Key to wherever Location points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// APIError is a response outside 2xx.
type APIError struct {
	Method string
	Path   string
	Status int
	Body   string
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("%s %s: HTTP %d", e.Method, e.Path, e.Status)
	body := strings.TrimSpace(e.Body)
	if body == "" {
		return msg
	}
	if len(body) > 500 {
		body = strings.ToValidUTF8(body[:500], "") + "…"
	}
	return msg + ": " + body
}

// HTTPStatus returns the status of the response that err reports, or 0
// when err is not an APIError.
func HTTPStatus(err error) int {
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return apiErr.Status
	}
	return 0
}

// joinPath escapes each segment, so a name or id cannot change the path.
func joinPath(parts ...string) string {
	escaped := make([]string, len(parts))
	for i, p := range parts {
		escaped[i] = url.PathEscape(p)
	}
	return strings.Join(escaped, "/") + "/"
}

func (c *Client) workspacePath(parts ...string) string {
	return joinPath(append([]string{"workspaces", c.Workspace}, parts...)...)
}

func (c *Client) projectPath(projectID string, parts ...string) string {
	return c.workspacePath(append([]string{"projects", projectID}, parts...)...)
}

// IssueURL returns the web UI address of a work item.
func (c *Client) IssueURL(id Identifier) string {
	return fmt.Sprintf("%s/%s/browse/%s/", c.BaseURL, url.PathEscape(c.Workspace), url.PathEscape(id.String()))
}

// do sends one request and decodes its JSON response into out; a nil out
// ignores the response.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	raw, err := c.Raw(ctx, method, path, query, body)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s: decode response: %w", method, path, err)
	}
	return nil
}

func get[T any](ctx context.Context, c *Client, path string, query url.Values) (T, error) {
	var out T
	err := c.do(ctx, http.MethodGet, path, query, nil, &out)
	return out, err
}

func post[T any](ctx context.Context, c *Client, path string, body any) (T, error) {
	var out T
	err := c.do(ctx, http.MethodPost, path, nil, body, &out)
	return out, err
}

func patch[T any](ctx context.Context, c *Client, path string, body any) (T, error) {
	var out T
	err := c.do(ctx, http.MethodPatch, path, nil, body, &out)
	return out, err
}

// Raw sends one request to /api/v1/<path>, which must end with a slash,
// and returns the response body. A non-nil body is sent as JSON.
func (c *Client) Raw(ctx context.Context, method, path string, query url.Values, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
	}
	u := c.BaseURL + "/api/v1/" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-Api-Key", c.apiKey)
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("%s %s: read response: %w", method, path, err)
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries:
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(retryDelay(resp.Header.Get("Retry-After"), attempt)):
			}
		case resp.StatusCode >= 300 && resp.StatusCode < 400:
			msg := "redirect to " + resp.Header.Get("Location")
			if !strings.HasSuffix(path, "/") {
				msg += "; API paths end with /"
			}
			return nil, &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: msg}
		case resp.StatusCode < 200 || resp.StatusCode > 299:
			return nil, &APIError{Method: method, Path: path, Status: resp.StatusCode, Body: string(data)}
		default:
			return data, nil
		}
	}
}

// retryDelay reads Retry-After in either form RFC 9110 allows, seconds or
// an HTTP date, else backs off exponentially.
func retryDelay(header string, attempt int) time.Duration {
	d := time.Second << attempt
	if s, err := strconv.Atoi(header); err == nil {
		// Capped before the multiplication, which overflows past 292 years.
		d = time.Duration(min(s, int(maxRetryWait/time.Second))) * time.Second
	} else if t, err := http.ParseTime(header); err == nil {
		d = time.Until(t)
	}
	return min(max(d, 0), maxRetryWait)
}

type page[T any] struct {
	Results         []T    `json:"results"`
	NextCursor      string `json:"next_cursor"`
	NextPageResults bool   `json:"next_page_results"`
}

// all yields the items of a cursor-paginated list, fetching each page
// when the caller reaches it, so a caller that stops early reads no more.
func all[T any](ctx context.Context, c *Client, path string, query url.Values) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		q := url.Values{}
		maps.Copy(q, query)
		q.Set("per_page", strconv.Itoa(perPage))
		for {
			var p page[T]
			if err := c.do(ctx, http.MethodGet, path, q, nil, &p); err != nil {
				var zero T
				yield(zero, err)
				return
			}
			for _, item := range p.Results {
				if !yield(item, nil) {
					return
				}
			}
			if !p.NextPageResults || p.NextCursor == "" {
				return
			}
			q.Set("cursor", p.NextCursor)
		}
	}
}

// list reads a whole paginated list; an empty list is an empty slice, not
// nil, so it encodes as [].
func list[T any](ctx context.Context, c *Client, path string, query url.Values) ([]T, error) {
	out := []T{}
	for item, err := range all[T](ctx, c, path, query) {
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}
