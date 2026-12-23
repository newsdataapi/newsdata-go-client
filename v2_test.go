package newsdataapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// v2EndpointCalls maps each v2 client method to the path it must request.
func v2EndpointCalls(c *Client) []struct {
	name string
	path string
	call func(context.Context, Params) (*Response, error)
} {
	return []struct {
		name string
		path string
		call func(context.Context, Params) (*Response, error)
	}{
		{"NewsV2", "/2/news", c.NewsV2},
		{"MarketV2", "/2/market", c.MarketV2},
		{"CryptoV2", "/2/crypto", c.CryptoV2},
		{"SourcesV2", "/2/sources", c.SourcesV2},
		{"CountNewsV2", "/2/count/news", c.CountNewsV2},
		{"CountMarketV2", "/2/count/market", c.CountMarketV2},
		{"CountCryptoV2", "/2/count/crypto", c.CountCryptoV2},
	}
}

func TestV2EndpointPaths(t *testing.T) {
	var capturedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()

	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range v2EndpointCalls(c) {
		// sources takes no `q`, so send a filter every v2 endpoint accepts.
		if _, err := tc.call(context.Background(), Params{"language": "en"}); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if capturedPath != tc.path {
			t.Errorf("%s requested %q, want %q", tc.name, capturedPath, tc.path)
		}
	}
}

func TestV1EndpointPathsStayVersioned(t *testing.T) {
	var capturedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()

	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Latest(context.Background(), Params{"q": "x"}); err != nil {
		t.Fatal(err)
	}
	if capturedPath != "/1/latest" {
		t.Errorf("Latest requested %q, want /1/latest", capturedPath)
	}
}

func TestV2AcceptsSnakeCaseVocabulary(t *testing.T) {
	var capturedQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()

	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.NewsV2(context.Background(), Params{
		"q_in_title":       "tesla",
		"exclude_country":  "cn",
		"source_url":       "bbc.com",
		"source_priority":  "top",
		"content":          true,
		"remove_duplicate": true,
		"exclude_field":    "description",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"q_in_title=tesla", "exclude_country=cn", "source_url=bbc.com",
		"source_priority=top", "content=1", "remove_duplicate=1",
		"exclude_field=description",
	} {
		if !strings.Contains(capturedQuery, want) {
			t.Errorf("query %q missing %q", capturedQuery, want)
		}
	}
}

func TestV2RejectsReplacedV1Spellings(t *testing.T) {
	c, err := NewClient("key")
	if err != nil {
		t.Fatal(err)
	}
	for name, params := range map[string]Params{
		"qintitle":         {"qintitle": "x"},
		"domain":           {"domain": "bbc.com"},
		"domainurl":        {"domainurl": "bbc.com"},
		"excludedomain":    {"excludedomain": "bbc.com"},
		"excludedomainurl": {"excludedomainurl": "bbc.com"},
		"prioritydomain":   {"prioritydomain": "top"},
		"full_content":     {"full_content": true},
		"removeduplicate":  {"removeduplicate": true},
		"excludefield":     {"excludefield": "description"},
	} {
		_, err := c.NewsV2(context.Background(), params)
		var vErr *NewsdataValidationError
		if !errors.As(err, &vErr) {
			t.Errorf("%s: expected a validation error, got %v", name, err)
		}
	}
}

func TestV1StillAcceptsV1Spellings(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(successBody(`[]`)))
	}))
	defer srv.Close()

	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Latest(context.Background(), Params{
		"qintitle":     "x",
		"domain":       "bbc.com",
		"full_content": true,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestV2MutexGroups(t *testing.T) {
	c, err := NewClient("key")
	if err != nil {
		t.Fatal(err)
	}
	for name, params := range map[string]Params{
		"source_url":    {"source_url": "a.com", "exclude_source_url": "b.com"},
		"q group":       {"q": "a", "q_in_title": "b"},
		"country group": {"country": "us", "exclude_country": "cn"},
	} {
		_, err := c.NewsV2(context.Background(), params)
		var vErr *NewsdataValidationError
		if !errors.As(err, &vErr) {
			t.Errorf("%s: expected a validation error, got %v", name, err)
		}
	}
}

// The v2 envelope spells the total and cursor differently; Response must
// decode either into TotalResults / NextPage so callers need not branch.
func TestResponseDecodesBothEnvelopeSpellings(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"v1", `{"status":"success","totalResults":42,"results":[],"nextPage":"abc"}`},
		{"v2", `{"status":"success","total_results":42,"results":[],"next_page":"abc"}`},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tc.body))
		}))

		c, err := NewClient("key", WithBaseURL(srv.URL))
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		resp, err := c.NewsV2(context.Background(), Params{"q": "x"})
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if resp.TotalResults != 42 {
			t.Errorf("%s: TotalResults = %d, want 42", tc.name, resp.TotalResults)
		}
		if resp.NextPage != "abc" {
			t.Errorf("%s: NextPage = %q, want abc", tc.name, resp.NextPage)
		}
	}
}

func TestScrollAllFollowsV2Cursor(t *testing.T) {
	page := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page++
		if page == 1 {
			_, _ = w.Write([]byte(
				`{"status":"success","total_results":2,` +
					`"results":[{"id":"1"}],"next_page":"p2"}`))
			return
		}
		_, _ = w.Write([]byte(
			`{"status":"success","total_results":2,"results":[{"id":"2"}]}`))
	}))
	defer srv.Close()

	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.ScrollAll(context.Background(), EndpointNewsV2, Params{"q": "x"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	articles, err := resp.ArticlesV2()
	if err != nil {
		t.Fatal(err)
	}
	if len(articles) != 2 || articles[0].ID != "1" || articles[1].ID != "2" {
		t.Fatalf("got articles %+v, want ids 1 and 2", articles)
	}
	if page != 2 {
		t.Errorf("made %d requests, want 2", page)
	}
}

// v2CountServer serves two pages of /2/count/news: three hourly buckets with
// a next_page cursor, then two more without one. Each request's path and page
// parameter are recorded in order.
func v2CountServer(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var requests []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path+"?page="+r.URL.Query().Get("page"))
		if r.URL.Query().Get("page") == "" {
			_, _ = w.Write([]byte(`{"status":"success","total_results":4352,"results":[` +
				`{"date_time":"2026-11-29T15:00:00Z","count":16},` +
				`{"date_time":"2026-11-29T14:00:00Z","count":82},` +
				`{"date_time":"2026-11-29T13:00:00Z","count":74}],` +
				`"next_page":"1795784400000000000"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","total_results":4352,"results":[` +
			`{"date_time":"2026-11-29T12:00:00Z","count":65},` +
			`{"date_time":"2026-11-29T11:00:00Z","count":41}],` +
			`"next_page":null}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

type v2CountBucket struct {
	DateTime string `json:"date_time"`
	Count    int    `json:"count"`
}

func decodeV2CountBuckets(t *testing.T, resp *Response) []v2CountBucket {
	t.Helper()
	var buckets []v2CountBucket
	if err := json.Unmarshal(resp.Results, &buckets); err != nil {
		t.Fatalf("Results is not a list of counts: %v (%s)", err, resp.Results)
	}
	return buckets
}

func TestScrollAllConcatenatesV2CountPages(t *testing.T) {
	srv, requests := v2CountServer(t)
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}

	resp, err := c.ScrollAll(context.Background(), EndpointCountNewsV2, Params{"q": "x"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := []v2CountBucket{
		{"2026-11-29T15:00:00Z", 16},
		{"2026-11-29T14:00:00Z", 82},
		{"2026-11-29T13:00:00Z", 74},
		{"2026-11-29T12:00:00Z", 65},
		{"2026-11-29T11:00:00Z", 41},
	}
	got := decodeV2CountBuckets(t, resp)
	if len(got) != len(want) {
		t.Fatalf("got %d buckets %v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("bucket %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if resp.TotalResults != 4352 {
		t.Errorf("TotalResults = %d, want 4352", resp.TotalResults)
	}
	agg, err := resp.Aggregate()
	if err != nil || agg != nil {
		t.Errorf("Aggregate() = %v, %v; want nil, nil on a v2 count", agg, err)
	}
	wantRequests := []string{
		"/2/count/news?page=",
		"/2/count/news?page=1795784400000000000",
	}
	if strings.Join(*requests, " ") != strings.Join(wantRequests, " ") {
		t.Errorf("requests = %v, want %v", *requests, wantRequests)
	}
}

func TestScrollAllCapsV2CountBuckets(t *testing.T) {
	srv, _ := v2CountServer(t)
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}

	resp, err := c.ScrollAll(context.Background(), EndpointCountNewsV2, Params{"q": "x"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeV2CountBuckets(t, resp)
	var times []string
	for _, b := range got {
		times = append(times, b.DateTime)
	}
	want := "2026-11-29T15:00:00Z,2026-11-29T14:00:00Z," +
		"2026-11-29T13:00:00Z,2026-11-29T12:00:00Z"
	if strings.Join(times, ",") != want {
		t.Errorf("date_times = %v, want the first 4 buckets", times)
	}
}

func TestPaginateYieldsEachV2CountPage(t *testing.T) {
	srv, _ := v2CountServer(t)
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}

	var sizes []int
	err = c.Paginate(context.Background(), EndpointCountNewsV2, Params{"q": "x"},
		func(r *Response, e error) bool {
			if e != nil {
				t.Errorf("yield error: %v", e)
				return false
			}
			sizes = append(sizes, len(decodeV2CountBuckets(t, r)))
			return true
		})
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 2 || sizes[0] != 3 || sizes[1] != 2 {
		t.Errorf("page sizes = %v, want [3 2]", sizes)
	}
}

func TestScrollAllAndPaginateRejectV2Sources(t *testing.T) {
	c, err := NewClient("key")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ScrollAll(context.Background(), EndpointSourcesV2, nil, 0); err == nil {
		t.Error("ScrollAll should reject the v2 sources endpoint")
	}
	err = c.Paginate(context.Background(), EndpointSourcesV2, nil,
		func(*Response, error) bool { return true })
	if err == nil {
		t.Error("Paginate should reject the v2 sources endpoint")
	}
}

// Only the news and count endpoints page. The sources and websocket
// identifiers (and an unknown one) are rejected before any request, and
// Paginate hands the error to yield as well as returning it.
func TestPagingHelpersRejectNonPageableEndpoints(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"status":"success","results":[]}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]Params{
		EndpointWebSocketRegisterNews:   {"q": "x"},
		EndpointWebSocketRegisterMarket: {"market_id": "x"},
		EndpointWebSocketDelete:         {"registration_id": "r1"},
	}
	for _, endpoint := range []string{
		EndpointSources, EndpointSourcesV2, EndpointWebSocketRegisterNews,
		EndpointWebSocketRegisterMarket, EndpointWebSocketFetch,
		EndpointWebSocketDelete, "no_such_endpoint",
	} {
		_, err := c.ScrollAll(context.Background(), endpoint, params[endpoint], 0)
		var ve *NewsdataValidationError
		want := "ScrollAll is not supported for the " + endpoint + " endpoint"
		if !errors.As(err, &ve) || ve.Message != want {
			t.Errorf("ScrollAll(%s) = %v, want %q", endpoint, err, want)
		}

		var yielded []error
		err = c.Paginate(context.Background(), endpoint, params[endpoint],
			func(r *Response, e error) bool {
				yielded = append(yielded, e)
				return true
			})
		want = "Paginate is not supported for the " + endpoint + " endpoint"
		if !errors.As(err, &ve) || ve.Message != want {
			t.Errorf("Paginate(%s) = %v, want %q", endpoint, err, want)
		}
		if len(yielded) != 1 || yielded[0] != err {
			t.Errorf("Paginate(%s) yielded %v, want the returned error once", endpoint, yielded)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("made %d requests, want 0", n)
	}
}

// Every news and count endpoint still pages.
func TestPagingHelpersAcceptEveryNewsAndCountEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","results":[{"id":"1"}]}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{
		EndpointLatest, EndpointArchive, EndpointCrypto, EndpointMarket,
		EndpointCount, EndpointCryptoCount, EndpointMarketCount,
		EndpointNewsV2, EndpointMarketV2, EndpointCryptoV2,
		EndpointCountNewsV2, EndpointCountMarketV2, EndpointCountCryptoV2,
	} {
		params := Params{"q": "x"}
		if requiresDateRange[endpoint] {
			params["from_date"], params["to_date"] = "2026-01-01", "2026-01-02"
		}
		if _, err := c.ScrollAll(context.Background(), endpoint, params, 0); err != nil {
			t.Errorf("ScrollAll(%s): %v", endpoint, err)
		}
		pages := 0
		err := c.Paginate(context.Background(), endpoint, params,
			func(r *Response, e error) bool {
				if e == nil {
					pages++
				}
				return true
			})
		if err != nil || pages != 1 {
			t.Errorf("Paginate(%s): err %v, %d pages, want 1", endpoint, err, pages)
		}
	}
}

// A context cancelled between pages reaches yield too, as the doc promises.
func TestPaginateYieldsContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","results":[{"id":"1"}],"next_page":"more"}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL), WithPaginationDelay(0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var yielded []error
	err = c.Paginate(ctx, EndpointNewsV2, Params{"q": "x"},
		func(r *Response, e error) bool {
			yielded = append(yielded, e)
			cancel()
			return true
		})
	var ne *NewsdataNetworkError
	if !errors.As(err, &ne) || !errors.Is(err, context.Canceled) {
		t.Fatalf("Paginate returned %v, want a network error wrapping context.Canceled", err)
	}
	if len(yielded) != 2 || yielded[0] != nil || yielded[1] != err {
		t.Errorf("yielded %v, want [nil, the returned error]", yielded)
	}
}

// ---- the quota split (one error type per 429 credit code) ----------------

func TestQuotaCodesMapToDistinctErrors(t *testing.T) {
	cases := []struct {
		code string
		want func(error) bool
	}{
		{"ApiLimitExceeded", func(err error) bool {
			var e *NewsdataAPILimitExceededError
			return errors.As(err, &e)
		}},
		{"ApiKeyLimitExceeded", func(err error) bool {
			var e *NewsdataAPIKeyLimitExceededError
			return errors.As(err, &e)
		}},
	}
	for _, tc := range cases {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(
				`{"status":"error","results":{"message":"limit","code":"` + tc.code + `"}}`))
		}))

		c, err := NewClient("key", WithBaseURL(srv.URL), WithMaxRetries(5),
			WithRetryBackoff(time.Millisecond), WithRetryBackoffMax(time.Millisecond))
		if err != nil {
			srv.Close()
			t.Fatal(err)
		}
		_, err = c.NewsV2(context.Background(), Params{"q": "x"})
		srv.Close()

		if !tc.want(err) {
			t.Errorf("%s: got %T (%v), want its own error type", tc.code, err, err)
		}
		// Both must still match the base rate-limit error.
		var rl *NewsdataRateLimitError
		if !errors.As(err, &rl) {
			t.Errorf("%s: should still match NewsdataRateLimitError", tc.code)
		}
		if calls != 1 {
			t.Errorf("%s: made %d requests, want 1 (exhausted quota must not retry)",
				tc.code, calls)
		}
	}
}

func TestTransientQuotaCodeStillRetries(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(
			`{"status":"error","results":{"message":"slow down","code":"RateLimitExceeded"}}`))
	}))
	defer srv.Close()

	c, err := NewClient("key", WithBaseURL(srv.URL), WithMaxRetries(2),
		WithRetryBackoff(time.Millisecond), WithRetryBackoffMax(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.NewsV2(context.Background(), Params{"q": "x"})

	var rl *NewsdataRateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("got %T (%v), want NewsdataRateLimitError", err, err)
	}
	var quota *NewsdataAPILimitExceededError
	if errors.As(err, &quota) {
		t.Error("a transient rate limit must not become a quota-exhausted error")
	}
	if calls != 2 {
		t.Errorf("made %d requests, want 2", calls)
	}
}

// ---- excludedomainurl (v1) ----------------------------------------------

func TestExcludeDomainURLIsAV1Filter(t *testing.T) {
	for _, endpoint := range []string{
		"latest", "archive", "crypto", "market",
		"count", "crypto_count", "market_count",
	} {
		if !filters[endpoint]["excludedomainurl"] {
			t.Errorf("%s should accept excludedomainurl", endpoint)
		}
	}
	if filters["sources"]["excludedomainurl"] {
		t.Error("sources should not accept excludedomainurl")
	}
}

func TestExcludeDomainURLJoinsDomainMutexGroup(t *testing.T) {
	c, err := NewClient("key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Latest(context.Background(), Params{
		"domain":           "a.com",
		"excludedomainurl": "b.com",
	})
	var vErr *NewsdataValidationError
	if !errors.As(err, &vErr) {
		t.Errorf("expected a validation error, got %v", err)
	}
}
