package newsdataapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const slowDownBody = `{"status":"error","results":{"message":"slow down","code":"RateLimitExceeded"}}`

// ---- the API key never appears in errors or logs ---------------------------

func closedPortURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close() // nothing listens there now
	return "http://" + addr + "/api/"
}

func TestNetworkErrorsAndLogsNeverContainTheAPIKey(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer slow.Close()

	cases := map[string][]Option{
		"connection refused": {WithBaseURL(closedPortURL(t))},
		"client timeout":     {WithBaseURL(slow.URL), WithTimeout(50 * time.Millisecond)},
	}
	for name, opts := range cases {
		logger := &recordingLogger{}
		opts = append(opts, WithMaxRetries(2), WithRetryBackoff(time.Millisecond), WithLogger(logger))
		c, err := NewClient("SECRET-KEY-123", opts...)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Latest(context.Background(), Params{"q": "x"})
		if err == nil {
			t.Fatalf("%s: expected an error", name)
		}
		if strings.Contains(err.Error(), "SECRET-KEY-123") {
			t.Errorf("%s: the key leaked into the error: %v", name, err)
		}
		for _, line := range logger.all() {
			if strings.Contains(line, "SECRET-KEY-123") {
				t.Errorf("%s: the key leaked into a log line: %s", name, line)
			}
		}
	}
}

// ---- 429 Retry-After -------------------------------------------------------

func TestRetryAfterLongerThanTheBackoffCapReturnsAtOnce(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "615")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(slowDownBody))
			return
		}
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()
	// The backoff cap stays at its 60 s default.
	c, err := NewClient("key", WithBaseURL(srv.URL), WithMaxRetries(3))
	if err != nil {
		t.Fatal(err)
	}
	// A bound so a client that waits out the 615 s fails here instead of hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	started := time.Now()
	_, err = c.Latest(ctx, Params{"q": "x"})
	var rlErr *NewsdataRateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("error = %v (%T), want *NewsdataRateLimitError", err, err)
	}
	if rlErr.RetryAfter != 615 {
		t.Errorf("RetryAfter = %d, want 615", rlErr.RetryAfter)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("%d requests, want 1: the wait is left to the caller", n)
	}
	if d := time.Since(started); d > time.Second {
		t.Errorf("took %s", d)
	}
}

func TestRetryAfterZeroWaitsOneSecondBeforeRetrying(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(slowDownBody))
			return
		}
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithMaxRetries(3), WithRetryBackoff(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	if _, err := c.Latest(context.Background(), Params{"q": "x"}); err != nil {
		t.Fatalf("Latest returned %v", err)
	}
	if d := time.Since(started); d < 990*time.Millisecond {
		t.Errorf("retried after %s; Retry-After + 1 s expected", d)
	}
}

// ---- the client's own timeout is retried ------------------------------------

func TestTheClientTimeoutIsRetried(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			time.Sleep(300 * time.Millisecond) // only the first request is slow
		}
		_, _ = w.Write([]byte(successBody(`[{"title":"second attempt"}]`)))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithTimeout(100*time.Millisecond),
		WithMaxRetries(3), WithRetryBackoff(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}

	resp, err := c.Latest(context.Background(), Params{"q": "x"})
	if err != nil {
		t.Fatalf("Latest returned %v; a client timeout should be retried", err)
	}
	if arts, _ := resp.Articles(); len(arts) != 1 || arts[0].Title != "second attempt" {
		t.Errorf("unexpected response: %s", resp.Results)
	}
}

// ---- "results": null is not a success ---------------------------------------

func TestNullResultsAreAnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","results":null}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithMaxRetries(1))
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.Latest(context.Background(), Params{"q": "x"})
	var apiErr *NewsdataAPIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error = %v (%T), want *NewsdataAPIError", err, err)
	}
}

// ---- nil pointers and a zero backoff ------------------------------------------

func TestNilPointerParametersAreUnset(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.Latest(context.Background(), Params{
		"q":               "x",
		"image":           (*bool)(nil),
		"sentiment_score": (*float64)(nil),
	})
	if err != nil {
		t.Fatalf("Latest returned %v; nil pointers mean unset", err)
	}
	if strings.Contains(query, "image=") || strings.Contains(query, "sentiment_score=") {
		t.Errorf("nil parameters were sent: %s", query)
	}
}

func TestAZeroRetryBackoffMeansNoWait(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"error"}`))
			return
		}
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithMaxRetries(2),
		WithRetryBackoff(0), WithRetryBackoffMax(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	if _, err := c.Latest(context.Background(), Params{"q": "x"}); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(started); d > time.Second {
		t.Errorf("waited %s; a zero backoff means no wait", d)
	}
}

// ---- rawQuery across pages ----------------------------------------------------

func twoV2Pages(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if len(queries) == 1 {
			_, _ = w.Write([]byte(`{"status":"success","total_results":2,"results":[{"id":"a"}],"next_page":"p2"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","total_results":2,"results":[{"id":"b"}],"next_page":null}`))
	}))
	return srv, &queries
}

func TestScrollAllWithRawQueryFollowsThePageCursor(t *testing.T) {
	srv, queries := twoV2Pages(t)
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}

	merged, err := c.ScrollAll(context.Background(), EndpointNewsV2, Params{"rawQuery": "q=bitcoin&language=en"}, 0)
	if err != nil {
		t.Fatalf("ScrollAll returned %v", err)
	}
	if !strings.Contains(string(merged.Results), `"b"`) {
		t.Errorf("merged results = %s", merged.Results)
	}
	if len(*queries) != 2 || !strings.Contains((*queries)[1], "page=p2") || !strings.Contains((*queries)[1], "q=bitcoin") {
		t.Errorf("queries = %v", *queries)
	}
}

func TestPaginateWithRawQueryFollowsThePageCursor(t *testing.T) {
	srv, queries := twoV2Pages(t)
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}

	pages := 0
	err = c.Paginate(context.Background(), EndpointNewsV2, Params{"rawQuery": "q=bitcoin&language=en"},
		func(r *Response, err error) bool {
			if err == nil {
				pages++
			}
			return true
		})
	if err != nil {
		t.Fatalf("Paginate returned %v", err)
	}
	if pages != 2 || !strings.Contains((*queries)[1], "page=p2") {
		t.Errorf("pages = %d, queries = %v", pages, *queries)
	}
}
