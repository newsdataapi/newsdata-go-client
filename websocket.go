package newsdataapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/gorilla/websocket"
)

// WebSocket streams the news matching a registered real-time query.
//
// The real-time service is part of API v2, so registrations take the v2 filter
// names and responses carry the v2 envelope and article layout.
//
// Register the query first with Client.WebSocketRegisterNews, or with
// Client.WebSocketRegisterMarket for financial-market news (or list existing
// ones with Client.WebSocketFetch), then pass its registration_id to Stream.
// Streamed articles use the v2 layout, so decode them with ArticlesV2; a
// market registration's articles have MarketID and Ticker set and no Category
// or AI.Region:
//
//	ws := newsdataapi.NewWebSocket(client)
//	err := ws.Stream(ctx, registrationID, func(resp *newsdataapi.Response) error {
//		articles, err := resp.ArticlesV2()
//		if err != nil {
//			return err
//		}
//		for _, a := range articles {
//			fmt.Println(a.Title, "-", a.URL, a.Source.Name)
//		}
//		return nil
//	})
//
// Returning a non-nil error from the handler stops the stream and Stream
// returns that error unchanged; return ErrStopStream to stop without one.
//
// Transient drops (network errors, server restarts, abnormal closes) are
// reconnected automatically with a capped exponential backoff. Pass
// WithWSReconnect(false) to stop on the first disconnect instead. A permanent
// rejection always returns *NewsdataWebSocketAuthError and is never retried.
// The error response the server sends with a refusal never reaches the
// handler: it becomes the returned error's Message, Code and ResponseBody.
//
// A single Stream call must not be shared between goroutines; separate Stream
// calls on the same WebSocket are independent.
type WebSocket struct {
	client            *Client
	baseURL           string
	reconnect         bool
	reconnectDelay    time.Duration
	reconnectDelayMax time.Duration
	handshakeTimeout  time.Duration
	pingInterval      time.Duration
	pongTimeout       time.Duration
	headers           http.Header
	proxy             func(*http.Request) (*url.URL, error)
}

// ErrStopStream stops a Stream cleanly from inside its handler. Stream returns
// nil when the handler returns it.
var ErrStopStream = errors.New("newsdataapi: stop stream")

// WSOption configures a WebSocket. Pass to NewWebSocket.
type WSOption func(*WebSocket)

// WithWSBaseURL overrides the WebSocket endpoint. Defaults to
// wss://ws.newsdata.io/ws/event; override for staging, self-hosted, or
// proxied environments.
func WithWSBaseURL(u string) WSOption {
	return func(w *WebSocket) { w.baseURL = u }
}

// WithWSReconnect enables or disables automatic reconnection on transient
// drops. Default true; when false, Stream returns on the first disconnect.
func WithWSReconnect(on bool) WSOption {
	return func(w *WebSocket) { w.reconnect = on }
}

// WithWSReconnectDelay sets the wait before the first reconnect (it doubles
// after each consecutive failure) and the upper bound on that delay.
func WithWSReconnectDelay(delay, max time.Duration) WSOption {
	return func(w *WebSocket) { w.reconnectDelay, w.reconnectDelayMax = delay, max }
}

// WithWSHandshakeTimeout bounds the opening handshake. Zero disables it.
func WithWSHandshakeTimeout(d time.Duration) WSOption {
	return func(w *WebSocket) { w.handshakeTimeout = d }
}

// WithWSKeepalive sets the interval between keepalive pings and how long to
// wait for the pong reply before treating the connection as dead. A zero
// interval disables keepalive.
func WithWSKeepalive(interval, timeout time.Duration) WSOption {
	return func(w *WebSocket) { w.pingInterval, w.pongTimeout = interval, timeout }
}

// WithWSHeaders adds extra HTTP headers to the opening handshake.
func WithWSHeaders(h http.Header) WSOption {
	return func(w *WebSocket) { w.headers = h }
}

// WithWSProxy routes the WebSocket connection through a proxy.
func WithWSProxy(f func(*http.Request) (*url.URL, error)) WSOption {
	return func(w *WebSocket) { w.proxy = f }
}

// NewWebSocket constructs a WebSocket bound to client, which supplies the API
// key. client is not closed by the returned WebSocket.
func NewWebSocket(client *Client, opts ...WSOption) *WebSocket {
	w := &WebSocket{
		client:            client,
		baseURL:           wsBaseURL,
		reconnect:         true,
		reconnectDelay:    defaultWSReconnectDelay,
		reconnectDelayMax: defaultWSReconnectDelayMax,
		handshakeTimeout:  defaultWSHandshakeTimeout,
		pingInterval:      defaultWSPingInterval,
		pongTimeout:       defaultWSPongTimeout,
		proxy:             http.ProxyFromEnvironment,
	}
	for _, opt := range opts {
		opt(w)
	}
	return w
}

// RegisterNews registers a real-time news query, delegating to the wrapped
// Client. See Client.WebSocketRegisterNews.
func (w *WebSocket) RegisterNews(ctx context.Context, params Params) (*Response, error) {
	return w.client.WebSocketRegisterNews(ctx, params)
}

// RegisterMarket registers a real-time financial-market query, delegating to
// the wrapped Client; it needs market access on the plan. See
// Client.WebSocketRegisterMarket.
func (w *WebSocket) RegisterMarket(ctx context.Context, params Params) (*Response, error) {
	return w.client.WebSocketRegisterMarket(ctx, params)
}

// Register registers a real-time news query, delegating to the wrapped
// Client. It takes exactly the parameters of RegisterNews.
//
// Deprecated: Use RegisterNews instead, or RegisterMarket for market news.
// Register will be removed in a future release.
func (w *WebSocket) Register(ctx context.Context, params Params) (*Response, error) {
	return w.client.WebSocketRegisterNews(ctx, params)
}

// Fetch lists the account's registered real-time queries, delegating to the
// wrapped Client. See Client.WebSocketFetch.
func (w *WebSocket) Fetch(ctx context.Context) (*Response, error) {
	return w.client.WebSocketFetch(ctx)
}

// Delete removes a registered real-time query, delegating to the wrapped
// Client. See Client.WebSocketDelete.
func (w *WebSocket) Delete(ctx context.Context, registrationID string) (*Response, error) {
	return w.client.WebSocketDelete(ctx, registrationID)
}

func (w *WebSocket) url(registrationID string) string {
	v := url.Values{}
	v.Set("apikey", w.client.apiKey)
	v.Set("registration_id", registrationID)
	return w.baseURL + "?" + v.Encode()
}

// nextDelay doubles delay, capped at reconnectDelayMax.
func (w *WebSocket) nextDelay(delay time.Duration) time.Duration {
	d := delay * 2
	if d > w.reconnectDelayMax || d <= 0 {
		return w.reconnectDelayMax
	}
	return d
}

// refusal is the error response the server sends right before it closes a
// refused connection: {"status":"error","results":{"message":...,"code":...}}.
type refusal struct {
	raw     []byte
	message string
	code    string
}

func newRefusal(data []byte) *refusal {
	r := &refusal{raw: append([]byte(nil), data...)}
	var frame struct {
		Results json.RawMessage `json:"results"`
	}
	if json.Unmarshal(data, &frame) != nil {
		return r
	}
	var text string
	if json.Unmarshal(frame.Results, &text) == nil {
		r.message = text
		return r
	}
	var obj struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if json.Unmarshal(frame.Results, &obj) == nil {
		r.message, r.code = obj.Message, obj.Code
	}
	return r
}

// permanentAuthError returns the error to surface if err is a permanent
// rejection, else nil (the caller then treats it as transient and reconnects).
//
// On a refusal the server accepts the handshake, sends one error response and
// closes with code 1008: a bad apikey, an unknown registration_id or a market
// registration on a plan without market access (Unauthorized,
// InvalidRequest), exhausted credits (ApiLimitExceeded, ApiKeyLimitExceeded),
// or too many devices on one registration_id (DeviceLimitExceeded); the close
// reason is that bare code. Every other close code — 1011 (server error), 1013
// (this client read too slowly) — is transient and reconnects.
//
// The handshake-status check below is defensive: the server never rejects the
// handshake itself, but a proxy in front of it might.
//
// resp is the handshake response, non-nil only for websocket.ErrBadHandshake;
// ref is the error response received before the close, if any.
func permanentAuthError(err error, resp *http.Response, ref *refusal) *NewsdataWebSocketAuthError {
	if errors.Is(err, websocket.ErrBadHandshake) {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden) {
			return &NewsdataWebSocketAuthError{
				&NewsdataWebSocketError{Message: "connection rejected", Err: err},
			}
		}
		return nil
	}
	var ce *websocket.CloseError
	if errors.As(err, &ce) && ce.Code == wsPolicyViolation {
		e := &NewsdataWebSocketError{Message: ce.Text, Code: ce.Text, Err: err}
		if e.Message == "" {
			e.Message = "connection rejected"
		}
		if ref != nil {
			e.ResponseBody = ref.raw
			if ref.message != "" {
				e.Message = ref.message
			}
			if ref.code != "" {
				e.Code = ref.code
			}
		}
		return &NewsdataWebSocketAuthError{e}
	}
	return nil
}

// transientError wraps a transient failure, used only when reconnect is off so
// the caller stops instead of retrying. An error response received before the
// close supplies the message.
func transientError(err error, resp *http.Response, ref *refusal) *NewsdataWebSocketError {
	if ref != nil {
		msg := ref.message
		if msg == "" {
			msg = "connection closed"
		}
		return &NewsdataWebSocketError{Message: msg, Code: ref.code, ResponseBody: ref.raw, Err: err}
	}
	if errors.Is(err, websocket.ErrBadHandshake) && resp != nil {
		return &NewsdataWebSocketError{
			Message: fmt.Sprintf("handshake failed (HTTP %d)", resp.StatusCode),
			Err:     err,
		}
	}
	var ce *websocket.CloseError
	if errors.As(err, &ce) {
		return &NewsdataWebSocketError{Message: "connection closed", Err: err}
	}
	return &NewsdataWebSocketError{Message: "connection error: " + err.Error(), Err: err}
}

// Stream connects and calls fn with each response as it arrives. Responses
// carry status, total_results and results — decoded into Status, TotalResults
// and Results — and their articles use the v2 layout (the MarketV2 one, with
// MarketID and Ticker, for a market registration).
//
// Stream blocks until ctx is cancelled, fn returns an error, or — with
// reconnect disabled — the connection drops. Cancelling ctx returns
// ctx.Err(); a handler error is returned unchanged, except ErrStopStream
// which returns nil.
func (w *WebSocket) Stream(ctx context.Context, registrationID string, fn func(*Response) error) error {
	if registrationID == "" {
		return &NewsdataValidationError{
			Param: "registration_id", Message: "must be a non-empty string",
		}
	}
	if fn == nil {
		return &NewsdataValidationError{Param: "fn", Message: "must not be nil"}
	}

	rawURL := w.url(registrationID)
	logURL := redactAPIKey(rawURL)
	delay := w.reconnectDelay

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		closedNormally, err := w.runOnce(ctx, rawURL, logURL, fn, &delay)
		if err != nil {
			if errors.Is(err, ErrStopStream) {
				return nil
			}
			return err
		}
		if closedNormally && !w.reconnect {
			return nil
		}

		// Transient failure, or a normal close with reconnect enabled: wait
		// (capped exponential backoff) and reconnect.
		if !sleepCtx(ctx, delay) {
			return ctx.Err()
		}
		delay = w.nextDelay(delay)
	}
}

// runOnce holds a single connection open until it drops or fn stops it. It
// reports whether the connection closed normally, and returns a non-nil error
// only when Stream must stop.
func (w *WebSocket) runOnce(
	ctx context.Context,
	rawURL, logURL string,
	fn func(*Response) error,
	delay *time.Duration,
) (closedNormally bool, stop error) {
	dialer := &websocket.Dialer{
		HandshakeTimeout: w.handshakeTimeout,
		Proxy:            w.proxy,
	}
	conn, resp, err := dialer.DialContext(ctx, rawURL, w.headers)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		return false, w.handleFailure(ctx, err, resp, *delay, logURL, nil)
	}
	defer conn.Close()

	w.client.log("info", "connected to "+logURL)
	// Reset after a successful connect, unless the server refuses it.
	refusedDelay := *delay
	*delay = w.reconnectDelay
	// The error response the server sends right before it closes a refused
	// connection. Never handed to fn: returned with that close.
	var ref *refusal

	// No read limit: a single response can carry a full page of articles.
	conn.SetReadLimit(0)

	// Close the connection when ctx is cancelled so the blocking ReadMessage
	// below returns instead of hanging.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-done:
		}
	}()

	w.startKeepalive(conn, done)

	for {
		// Re-armed before every read, so time spent in fn is not counted.
		w.armReadDeadline(conn)
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return false, ctxErr
			}
			if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
				return true, nil
			}
			return false, w.handleFailure(ctx, err, nil, *delay, logURL, ref)
		}

		var parsed Response
		if err := json.Unmarshal(data, &parsed); err != nil {
			continue // skip malformed frames
		}
		if parsed.Status == "error" {
			// Sent right before the server closes the connection: return it
			// with that close, and keep backing off.
			ref = newRefusal(data)
			*delay = refusedDelay
			continue
		}
		if err := fn(&parsed); err != nil {
			return false, err
		}
	}
}

// armReadDeadline gives the next read pingInterval+pongTimeout to see data (a
// pong included) before the connection counts as dead. No-op when keepalive
// is off.
func (w *WebSocket) armReadDeadline(conn *websocket.Conn) {
	if w.pingInterval > 0 && w.pongTimeout > 0 {
		_ = conn.SetReadDeadline(time.Now().Add(w.pingInterval + w.pongTimeout))
	}
}

// startKeepalive pings on an interval and fails the read loop if a pong does
// not arrive within pongTimeout. A zero pingInterval disables keepalive (and
// with it the read deadline).
func (w *WebSocket) startKeepalive(conn *websocket.Conn, done <-chan struct{}) {
	if w.pingInterval <= 0 {
		return
	}
	conn.SetPongHandler(func(string) error {
		w.armReadDeadline(conn)
		return nil
	})
	go func() {
		ticker := time.NewTicker(w.pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				deadline := time.Now().Add(w.pongTimeout)
				if w.pongTimeout <= 0 {
					deadline = time.Now().Add(w.pingInterval)
				}
				if err := conn.WriteControl(websocket.PingMessage, nil, deadline); err != nil {
					// The read loop will observe the same failure and reconnect.
					return
				}
			}
		}
	}()
}

// handleFailure classifies a connection failure: permanent rejections and
// (when reconnect is off) transient ones stop the stream; otherwise it logs
// and returns nil so Stream backs off and retries.
func (w *WebSocket) handleFailure(
	ctx context.Context, err error, resp *http.Response, delay time.Duration, logURL string, ref *refusal,
) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if auth := permanentAuthError(err, resp, ref); auth != nil {
		return auth
	}
	if !w.reconnect {
		return transientError(err, resp, ref)
	}
	reason := redactAPIKey(err.Error())
	if ref != nil && ref.message != "" {
		reason = ref.message
	}
	w.client.log("warn", fmt.Sprintf(
		"connection to %s failed (%s); reconnecting in %s", logURL, reason, delay))
	return nil
}
