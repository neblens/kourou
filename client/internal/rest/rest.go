package rest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	drainLimit       = 4 << 10
	rateLimitRetries = 3
	pageSize         = 1000
	maxWait          = time.Minute
)

var rateLimitDelay = time.Second

var (
	ErrInvalidID  = errors.New("invalid id")
	loopbackHosts = []string{"localhost", "127.0.0.1", "::1"}
)

type Client struct {
	URL     string
	HTTP    *http.Client
	Header  http.Header
	Timeout time.Duration
}

type Error struct {
	Status     int
	Message    string
	RetryAfter time.Duration
	BuildID    string
}

func (e *Error) Error() string { return e.Message }

func AnswerError(res *http.Response) *Error {
	var body struct {
		Error   string `json:"error"`
		BuildID string `json:"build_id"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, drainLimit)).Decode(&body) != nil {
		body.Error, body.BuildID = "", ""
	}
	return &Error{
		Status:     res.StatusCode,
		Message:    cmp.Or(body.Error, http.StatusText(res.StatusCode), fmt.Sprintf("status %d", res.StatusCode)),
		RetryAfter: retryAfter(res.Header.Get("Retry-After")),
		BuildID:    body.BuildID,
	}
}

func retryAfter(value string) time.Duration {
	if seconds, err := strconv.Atoi(value); err == nil {
		return time.Duration(max(seconds, 0)) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}

func BaseURL(raw string, loopbackHTTP bool) (string, error) {
	u, err := url.Parse(raw)
	secure := err == nil && (u.Scheme == "https" || loopbackHTTP && u.Scheme == "http" && slices.Contains(loopbackHosts, u.Hostname()))
	if !secure || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		if loopbackHTTP {
			return "", fmt.Errorf("URL %q is not https://<host>[/<path>], or http:// to localhost", raw)
		}
		return "", fmt.Errorf("URL %q is not https://<host>[/<path>]", raw)
	}
	return strings.TrimSuffix(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), nil
}

func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func Endpoint(segments []string) (string, error) {
	var path strings.Builder
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("%w %q", ErrInvalidID, segment)
		}
		path.WriteString("/")
		path.WriteString(url.PathEscape(segment))
	}
	return path.String(), nil
}

func Close(res *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, drainLimit))
	_ = res.Body.Close()
}

func (c Client) Request(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, body)
	if err != nil {
		return nil, err
	}
	maps.Copy(req.Header, c.Header)
	return req, nil
}

func (c Client) Send(req *http.Request) (*http.Response, error) {
	for retries := 0; ; retries++ {
		res, err := c.HTTP.Do(req)
		if err != nil {
			return nil, err
		}
		if res.StatusCode >= 200 && res.StatusCode <= 299 {
			return res, nil
		}
		refused := AnswerError(res)
		Close(res)
		if refused.Status != http.StatusTooManyRequests || retries == rateLimitRetries || req.Body != nil && req.GetBody == nil {
			return nil, refused
		}
		if err := Wait(req.Context(), cmp.Or(refused.RetryAfter, rateLimitDelay), refused); err != nil {
			return nil, err
		}
		if req.GetBody != nil {
			if req.Body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
	}
}

func (c Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.Timeout > 0 {
		return context.WithTimeout(ctx, c.Timeout)
	}
	return ctx, func() {}
}

func (c Client) Do(ctx context.Context, method string, segments []string, query url.Values, body, out any) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	path, err := Endpoint(segments)
	if err != nil {
		return err
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := c.Request(ctx, method, path, reader)
	if err != nil {
		return err
	}
	res, err := c.Send(req)
	if err != nil {
		return err
	}
	defer Close(res)
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(res.Body).Decode(out); err != nil {
		return fmt.Errorf("decode %s %s answer: %w", method, path, err)
	}
	return nil
}

func All[T any](ctx context.Context, c Client, segments []string, query url.Values) ([]T, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	query = maps.Clone(query)
	if query == nil {
		query = url.Values{}
	}
	query.Set("limit", strconv.Itoa(pageSize))
	all := []T{}
	for {
		var page struct {
			Items []T    `json:"items"`
			Next  string `json:"next"`
		}
		if err := c.Do(ctx, http.MethodGet, segments, query, nil, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.Next == "" {
			return all, nil
		}
		if len(page.Items) == 0 || page.Next == query.Get("after") {
			return nil, fmt.Errorf("list %s: the server answered a page that does not move forward", strings.Join(segments, "/"))
		}
		query.Set("after", page.Next)
	}
}

func Wait(ctx context.Context, delay time.Duration, cause error) error {
	if delay > maxWait {
		return cause
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
