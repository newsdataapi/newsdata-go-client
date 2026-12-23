package newsdataapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Endpoint name constants. The news and count ones are also the strings
// ScrollAll and Paginate accept for their `endpoint` argument; those helpers
// reject the sources and WebSocket ones.
const (
	EndpointLatest      = "latest"
	EndpointArchive     = "archive"
	EndpointCrypto      = "crypto"
	EndpointSources     = "sources"
	EndpointMarket      = "market"
	EndpointCount       = "count"
	EndpointCryptoCount = "crypto_count"
	EndpointMarketCount = "market_count"

	// v2. The filter vocabulary is snake_case and source_url /
	// exclude_source_url replace the four domain filters; responses carry
	// total_results / next_page, which Response decodes transparently.
	EndpointNewsV2        = "news_v2"
	EndpointMarketV2      = "market_v2"
	EndpointCryptoV2      = "crypto_v2"
	EndpointSourcesV2     = "sources_v2"
	EndpointCountNewsV2   = "count_news_v2"
	EndpointCountMarketV2 = "count_market_v2"
	EndpointCountCryptoV2 = "count_crypto_v2"

	// Real-time WebSocket query management.
	EndpointWebSocketRegisterNews   = "websocket_register_news"
	EndpointWebSocketRegisterMarket = "websocket_register_market"
	EndpointWebSocketFetch          = "websocket_fetch"
	EndpointWebSocketDelete         = "websocket_delete"

	// EndpointWebSocketRegister names the original register endpoint.
	//
	// Deprecated: Use EndpointWebSocketRegisterNews instead.
	// EndpointWebSocketRegister will be removed in a future release.
	EndpointWebSocketRegister = "websocket_register"
)

// Client is the HTTP client for the Newsdata.io API. Construct with NewClient
// and call the per-endpoint methods (NewsV2, MarketV2, CryptoV2, ..., or the
// v1 Latest, Archive, ...) — those return a *Response and any client-side
// validation error or API-mapped error.
//
// Client is safe for concurrent use by multiple goroutines.
type Client struct {
	apiKey           string
	baseURL          string
	httpClient       *http.Client
	userSuppliedHTTP bool
	timeout          time.Duration
	maxRetries       int
	retryBackoff     time.Duration
	retryBackoffMax  time.Duration
	paginationDelay  time.Duration
	includeHeaders   bool
	logger           Logger
}

// NewClient constructs a Client. apiKey is required; opts override the
// defaults listed in each WithXxx helper.
func NewClient(apiKey string, opts ...Option) (*Client, error) {
	if apiKey == "" {
		return nil, &NewsdataValidationError{Param: "apiKey", Message: "must be a non-empty string"}
	}
	c := &Client{
		apiKey:          apiKey,
		baseURL:         baseURL,
		timeout:         defaultRequestTimeout,
		maxRetries:      defaultMaxRetries,
		retryBackoff:    defaultRetryBackoff,
		retryBackoffMax: defaultRetryBackoffMax,
		paginationDelay: defaultPaginationDelay,
	}
	for _, opt := range opts {
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	if c.httpClient == nil {
		c.httpClient = &http.Client{Timeout: c.timeout}
	} else if !c.userSuppliedHTTP {
		c.httpClient.Timeout = c.timeout
	}
	return c, nil
}

// do validates and encodes params, then sends the request (see send).
func (c *Client) do(ctx context.Context, endpoint string, params Params) (*Response, error) {
	if _, ok := endpoints[endpoint]; !ok {
		return nil, &NewsdataValidationError{Message: "unknown endpoint: " + endpoint}
	}
	values, err := validateAndEncode(endpoint, params)
	if err != nil {
		return nil, err
	}
	return c.send(ctx, endpoint, values)
}

// send is the workhorse: build the URL with apikey from already-validated
// parameters, execute with retries and backoff, map response → typed error or
// *Response.
func (c *Client) send(ctx context.Context, endpoint string, validated url.Values) (*Response, error) {
	path, ok := endpoints[endpoint]
	if !ok {
		return nil, &NewsdataValidationError{Message: "unknown endpoint: " + endpoint}
	}
	values := make(url.Values, len(validated)+1)
	for k, v := range validated {
		values[k] = append([]string(nil), v...)
	}
	values.Set("apikey", c.apiKey)

	method := http.MethodGet
	if m, ok := endpointMethods[endpoint]; ok {
		method = m
	}

	fullURL := c.baseURL + path + "?" + values.Encode()
	logURL := redactAPIKey(fullURL)

	var lastErr error
	for attempt := 1; attempt <= c.maxRetries; attempt++ {
		c.log("info", fmt.Sprintf("%s %s (attempt %d/%d)", method, logURL, attempt, c.maxRetries))

		req, err := http.NewRequestWithContext(ctx, method, fullURL, nil)
		if err != nil {
			return nil, &NewsdataNetworkError{Err: redactURLError(err)}
		}
		req.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			err = redactURLError(err)
			// Don't retry once the caller's context is done — the caller asked
			// us to stop. The client's own timeout (WithTimeout) is retried.
			if ctx.Err() != nil {
				return nil, &NewsdataNetworkError{Err: err}
			}
			lastErr = &NewsdataNetworkError{Err: err}
			c.log("warn", fmt.Sprintf("network error: %v", err))
			if attempt >= c.maxRetries {
				return nil, lastErr
			}
			if !sleepCtx(ctx, c.backoff(attempt)) {
				return nil, &NewsdataNetworkError{Err: ctx.Err()}
			}
			continue
		}

		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = &NewsdataNetworkError{Err: readErr}
			if attempt >= c.maxRetries {
				return nil, lastErr
			}
			if !sleepCtx(ctx, c.backoff(attempt)) {
				return nil, &NewsdataNetworkError{Err: ctx.Err()}
			}
			continue
		}

		status := resp.StatusCode

		// Try to decode the body as JSON. If it isn't JSON and the status is
		// 5xx, retry; otherwise wrap as an API error.
		isJSON := len(body) > 0 && (body[0] == '{' || body[0] == '[')
		if !isJSON {
			if status >= 500 && attempt < c.maxRetries {
				c.log("warn", fmt.Sprintf("non-JSON response (status %d)", status))
				if !sleepCtx(ctx, c.backoff(attempt)) {
					return nil, &NewsdataNetworkError{Err: ctx.Err()}
				}
				continue
			}
			return nil, &NewsdataAPIError{
				StatusCode:   status,
				Message:      fmt.Sprintf("non-JSON response from API (status %d)", status),
				ResponseBody: body,
			}
		}

		var parsed Response
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, &NewsdataAPIError{
				StatusCode:   status,
				Message:      "could not decode response: " + err.Error(),
				ResponseBody: body,
			}
		}

		if status == http.StatusOK && parsed.Status == "success" &&
			(hasResults(parsed.Results) || resultsOptional[endpoint]) {
			if c.includeHeaders {
				parsed.ResponseHeaders = resp.Header.Clone()
			}
			return &parsed, nil
		}

		// Pull a human-readable message out of the body when present.
		message := extractErrorMessage(body, status)

		if status == 429 {
			retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
			if remaining := resp.Header.Get("X-APIKEY-Limit-Remaining"); remaining != "" {
				c.log("warn", "X-APIKEY-Limit-Remaining: "+remaining)
			}
			// A 429 covers three cases: a burst limit, a rate limit, and
			// exhausted API credits. Only the first two are worth retrying —
			// waiting out the backoff cannot conjure more credits.
			quotaError := quotaExhaustedError(body)
			// A Retry-After longer than the backoff cap is left to the caller.
			waitTooLong := time.Duration(retryAfter)*time.Second > c.retryBackoffMax
			if quotaError != nil || attempt >= c.maxRetries || waitTooLong {
				rateLimitErr := &NewsdataRateLimitError{
					NewsdataAPIError: &NewsdataAPIError{
						StatusCode: 429, Message: message, ResponseBody: body,
					},
					RetryAfter: retryAfter,
				}
				if quotaError != nil {
					return nil, quotaError(rateLimitErr)
				}
				return nil, rateLimitErr
			}
			// Retry-After is in whole seconds: one second more keeps the retry
			// from arriving just before the limit resets. Without a usable
			// header, the exponential backoff applies.
			wait := c.backoff(attempt)
			if retryAfter > 0 || strings.TrimSpace(resp.Header.Get("Retry-After")) == "0" {
				wait = time.Duration(retryAfter+1) * time.Second
			}
			c.log("warn", fmt.Sprintf("429 rate limit (attempt %d/%d); sleeping %s", attempt, c.maxRetries, wait))
			if !sleepCtx(ctx, wait) {
				return nil, &NewsdataNetworkError{Err: ctx.Err()}
			}
			continue
		}

		if status >= 500 {
			lastErr = &NewsdataServerError{
				NewsdataAPIError: &NewsdataAPIError{
					StatusCode: status, Message: message, ResponseBody: body,
				},
			}
			if attempt >= c.maxRetries {
				return nil, lastErr
			}
			c.log("warn", fmt.Sprintf("%d server error", status))
			if !sleepCtx(ctx, c.backoff(attempt)) {
				return nil, &NewsdataNetworkError{Err: ctx.Err()}
			}
			continue
		}

		if status == 401 || status == 403 {
			return nil, &NewsdataAuthError{
				NewsdataAPIError: &NewsdataAPIError{
					StatusCode: status, Message: message, ResponseBody: body,
				},
			}
		}

		// Other 4xx — never retried.
		return nil, &NewsdataAPIError{
			StatusCode: status, Message: message, ResponseBody: body,
		}
	}

	// Defensive: the loop always returns or continues above.
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, newError(endpoint, fmt.Sprintf("did not complete (maxRetries=%d)", c.maxRetries), nil)
}

// backoff returns the wait duration for the given attempt (1-indexed),
// capped at retryBackoffMax. A zero retryBackoff means no wait.
func (c *Client) backoff(attempt int) time.Duration {
	if c.retryBackoff <= 0 {
		return 0
	}
	d := c.retryBackoff << (attempt - 1) // doubles each attempt
	if d > c.retryBackoffMax || d <= 0 { // d <= 0: the shift overflowed
		return c.retryBackoffMax
	}
	return d
}

// hasResults reports whether a success envelope carries results: present and
// not JSON null (the API answers "results": null when its search fails).
func hasResults(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// redactURLError removes the API key from the request URL that net/http
// quotes in its errors (*url.Error), before the error is wrapped or logged.
func redactURLError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		urlErr.URL = redactAPIKey(urlErr.URL)
	}
	return err
}

func (c *Client) log(level, msg string) {
	if c.logger == nil {
		return
	}
	switch level {
	case "warn":
		c.logger.Warn("[newsdataapi] " + msg)
	default:
		c.logger.Info("[newsdataapi] " + msg)
	}
}

// sleepCtx waits for d, returning false if the context is cancelled first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// parseRetryAfter parses a Retry-After header (integer seconds or HTTP-date)
// into seconds. Returns 0 when the value can't be parsed.
func parseRetryAfter(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if n, err := strconv.Atoi(value); err == nil {
		if n < 0 {
			return 0
		}
		return n
	}
	if t, err := http.ParseTime(value); err == nil {
		secs := int(time.Until(t).Seconds())
		if secs < 0 {
			return 0
		}
		return secs
	}
	return 0
}

var apiKeyRegexp = regexp.MustCompile(`(?i)(apikey=)[^&]*`)

// redactAPIKey replaces the apikey query parameter's value with REDACTED so
// the URL is safe to log.
func redactAPIKey(rawURL string) string {
	return apiKeyRegexp.ReplaceAllString(rawURL, "${1}REDACTED")
}

// extractErrorMessage pulls a useful "what went wrong" string out of an API
// error body. Falls back to a generic "HTTP <status>" message.
// quotaExhausted reports whether a 429 body carries an error code meaning the
// account is out of API credits, as opposed to a transient rate limit.
// quotaExhaustedError returns a constructor for the error a 429 whose body
// says the API credits are exhausted should become, or nil when the 429 is a
// transient rate limit worth retrying.
func quotaExhaustedError(body []byte) func(*NewsdataRateLimitError) error {
	var envelope struct {
		Results struct {
			Code string `json:"code"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil
	}
	if !quotaExhaustedCodes[envelope.Results.Code] {
		return nil
	}
	return quotaExhaustedErrors[envelope.Results.Code]
}

func extractErrorMessage(body []byte, status int) string {
	var envelope struct {
		Results struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"results"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &envelope); err == nil {
		if envelope.Results.Message != "" {
			return envelope.Results.Message
		}
		if envelope.Message != "" {
			return envelope.Message
		}
	}
	return fmt.Sprintf("API request failed with HTTP %d", status)
}
