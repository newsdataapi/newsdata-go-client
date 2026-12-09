package newsdataapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// On a refusal the server accepts the handshake, sends ONE error frame and
// closes. The frame never reaches the callback; it is returned with the close.

func errorFrame(code, message string) []byte {
	return []byte(`{"status":"error","results":{"message":"` + message + `","code":"` + code + `"}}`)
}

func closeWith(conn *websocket.Conn, code int, reason string) {
	_ = conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
}

func TestWebSocketRefusalReturnsTheServerMessageAndSkipsTheCallback(t *testing.T) {
	const message = "Your API key is invalid or the registration was not found."
	var attempts int32
	url, stop := wsServer(t, func(conn *websocket.Conn, _ *http.Request) {
		atomic.AddInt32(&attempts, 1)
		_ = conn.WriteMessage(websocket.TextMessage, errorFrame("Unauthorized", message))
		closeWith(conn, websocket.ClosePolicyViolation, "Unauthorized")
	})
	defer stop()

	// Reconnect stays on: a permanent rejection must not be retried.
	ws := NewWebSocket(wsTestClient(t), WithWSBaseURL(url), WithWSReconnectDelay(time.Millisecond, 5*time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var calls int32
	err := ws.Stream(ctx, "reg-1", func(*Response) error {
		atomic.AddInt32(&calls, 1)
		return nil
	})

	var authErr *NewsdataWebSocketAuthError
	if !errors.As(err, &authErr) {
		t.Fatalf("error = %v (%T), want *NewsdataWebSocketAuthError", err, err)
	}
	if authErr.Message != message {
		t.Errorf("Message = %q, want the server's explanation", authErr.Message)
	}
	if authErr.Code != "Unauthorized" {
		t.Errorf("Code = %q, want Unauthorized", authErr.Code)
	}
	if !strings.Contains(string(authErr.ResponseBody), `"Unauthorized"`) {
		t.Errorf("ResponseBody = %s", authErr.ResponseBody)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("callback ran %d times; the error frame must not be handed over as news", n)
	}
	if n := atomic.LoadInt32(&attempts); n != 1 {
		t.Errorf("connected %d times, want 1", n)
	}
}

func TestWebSocketErrorFrameThenClose1011WithReconnectOffReturnsAStreamError(t *testing.T) {
	url, stop := wsServer(t, func(conn *websocket.Conn, _ *http.Request) {
		_ = conn.WriteMessage(websocket.TextMessage, errorFrame("ServerError", "Something went wrong on our side."))
		closeWith(conn, websocket.CloseInternalServerErr, "ServerError")
	})
	defer stop()

	ws := NewWebSocket(wsTestClient(t), WithWSBaseURL(url), WithWSReconnect(false))
	var calls int32
	err := ws.Stream(context.Background(), "reg-1", func(*Response) error {
		atomic.AddInt32(&calls, 1)
		return nil
	})

	var authErr *NewsdataWebSocketAuthError
	if errors.As(err, &authErr) {
		t.Fatalf("1011 is transient, got auth error %v", err)
	}
	var wsErr *NewsdataWebSocketError
	if !errors.As(err, &wsErr) {
		t.Fatalf("error = %v (%T), want *NewsdataWebSocketError", err, err)
	}
	if wsErr.Message != "Something went wrong on our side." || wsErr.Code != "ServerError" {
		t.Errorf("Message = %q, Code = %q", wsErr.Message, wsErr.Code)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("callback ran %d times", n)
	}
}

func TestWebSocketErrorFrameThenANormalCloseEndsQuietlyWithReconnectOff(t *testing.T) {
	// A clean close is not an error, even after an error frame.
	url, stop := wsServer(t, func(conn *websocket.Conn, _ *http.Request) {
		_ = conn.WriteMessage(websocket.TextMessage, errorFrame("ServerError", "closing"))
		closeWith(conn, websocket.CloseNormalClosure, "")
	})
	defer stop()

	ws := NewWebSocket(wsTestClient(t), WithWSBaseURL(url), WithWSReconnect(false))
	var calls int32
	err := ws.Stream(context.Background(), "reg-1", func(*Response) error {
		atomic.AddInt32(&calls, 1)
		return nil
	})
	if err != nil {
		t.Fatalf("Stream returned %v, want nil", err)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("callback ran %d times", n)
	}
}

// ---- reconnect delay ---------------------------------------------------

type recordingLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *recordingLogger) Info(msg string) { l.add(msg) }
func (l *recordingLogger) Warn(msg string) { l.add(msg) }
func (l *recordingLogger) add(msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, msg)
}
func (l *recordingLogger) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

func TestWebSocketReconnectDelayResetsOnConnectButGrowsWhileTheServerRefuses(t *testing.T) {
	var attempts int32
	url, stop := wsServer(t, func(conn *websocket.Conn, _ *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		switch {
		case n <= 3: // accept, refuse, close 1011
			_ = conn.WriteMessage(websocket.TextMessage, errorFrame("ServerError", "temporarily unavailable"))
			closeWith(conn, websocket.CloseInternalServerErr, "ServerError")
		case n == 4: // a healthy connection that drops
			closeWith(conn, websocket.CloseInternalServerErr, "restart")
		default:
			_ = conn.WriteMessage(websocket.TextMessage,
				[]byte(`{"status":"success","results":[{"id":"a1","title":"finally"}]}`))
			time.Sleep(100 * time.Millisecond)
		}
	})
	defer stop()

	logger := &recordingLogger{}
	client, err := NewClient("key", WithLogger(logger))
	if err != nil {
		t.Fatal(err)
	}
	ws := NewWebSocket(client, WithWSBaseURL(url), WithWSReconnectDelay(20*time.Millisecond, 5*time.Second))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = ws.Stream(ctx, "reg-1", func(r *Response) error {
		if r.Status == "success" {
			return ErrStopStream
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Stream returned %v", err)
	}

	reconnecting := regexp.MustCompile(`reconnecting in (\S+)$`)
	var delays []string
	for _, line := range logger.all() {
		if m := reconnecting.FindStringSubmatch(line); m != nil {
			delays = append(delays, m[1])
		}
	}
	// 20, 40, 80: refused connections keep backing off. 20: a connection the
	// server did not refuse resets the delay.
	if got := strings.Join(delays, ","); got != "20ms,40ms,80ms,20ms" {
		t.Errorf("reconnect delays = %s, want 20ms,40ms,80ms,20ms", got)
	}
}

// ---- keepalive with a slow callback ---------------------------------------

func TestWebSocketASlowCallbackDoesNotDropAHealthyConnection(t *testing.T) {
	var attempts int32
	url, stop := wsServer(t, func(conn *websocket.Conn, _ *http.Request) {
		n := atomic.AddInt32(&attempts, 1)
		go func() { // read, so the client's pings are answered
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()
		_ = conn.WriteMessage(websocket.TextMessage,
			[]byte(`{"status":"success","results":[{"id":"a1","title":"first"}]}`))
		time.Sleep(600 * time.Millisecond)
		_ = conn.WriteMessage(websocket.TextMessage,
			[]byte(`{"status":"success","results":[{"id":"a2","title":"second"}]}`))
		time.Sleep(300 * time.Millisecond)
		_ = n
	})
	defer stop()

	ws := NewWebSocket(wsTestClient(t), WithWSBaseURL(url),
		WithWSKeepalive(100*time.Millisecond, 100*time.Millisecond),
		WithWSReconnectDelay(time.Millisecond, 5*time.Millisecond))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var titles, ids []string
	err := ws.Stream(ctx, "reg-1", func(r *Response) error {
		arts, err := r.ArticlesV2()
		if err != nil {
			return err
		}
		titles = append(titles, arts[0].Title)
		ids = append(ids, arts[0].ID)
		if arts[0].Title == "first" {
			time.Sleep(500 * time.Millisecond) // longer than ping interval + pong timeout
			return nil
		}
		return ErrStopStream
	})
	if err != nil {
		t.Fatalf("Stream returned %v", err)
	}
	if got := strings.Join(titles, ","); got != "first,second" {
		t.Errorf("titles = %s, want first,second", got)
	}
	if got := strings.Join(ids, ","); got != "a1,a2" {
		t.Errorf("ids = %s, want a1,a2", got)
	}
	if n := atomic.LoadInt32(&attempts); n != 1 {
		t.Errorf("connected %d times; a slow callback must not cause a reconnect", n)
	}
}

// ---- registration: rawQuery and news_type ----------------------------------

func TestWebSocketRegisterWithRawQuerySendsItsParametersPlusNewsType(t *testing.T) {
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"status":"success","results":{"registration_id":"reg-9"}}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.WebSocketRegister(context.Background(), Params{"rawQuery": "q=bitcoin&language=en"}); err != nil {
		t.Fatalf("register returned %v", err)
	}
	for _, want := range []string{"q=bitcoin", "language=en", "news_type=news"} {
		if !strings.Contains(query, want) {
			t.Errorf("query %q lacks %s", query, want)
		}
	}
}

func TestWebSocketRegisterRejectsACallerSuppliedNewsType(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"status":"success","results":{}}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.WebSocketRegister(context.Background(), Params{"q": "x", "news_type": "market"})
	var vErr *NewsdataValidationError
	if !errors.As(err, &vErr) {
		t.Fatalf("error = %v, want *NewsdataValidationError", err)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}
