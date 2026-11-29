package newsdataapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The documented catch-all: every error the SDK returns matches
//
//	var nd *NewsdataError
//	errors.As(err, &nd)
func TestEveryErrorTypeMatchesTheCatchAll(t *testing.T) {
	api := &NewsdataAPIError{StatusCode: 404, Message: "not found"}
	rate := &NewsdataRateLimitError{NewsdataAPIError: &NewsdataAPIError{StatusCode: 429, Message: "slow"}, RetryAfter: 3}
	wsErr := &NewsdataWebSocketError{Message: "connection closed"}
	all := map[string]error{
		"validation":     &NewsdataValidationError{Param: "size", Message: "bad"},
		"api":            api,
		"auth":           &NewsdataAuthError{NewsdataAPIError: &NewsdataAPIError{StatusCode: 401, Message: "bad key"}},
		"rate limit":     rate,
		"credits":        &NewsdataAPILimitExceededError{NewsdataRateLimitError: rate},
		"key credits":    &NewsdataAPIKeyLimitExceededError{NewsdataRateLimitError: rate},
		"server":         &NewsdataServerError{NewsdataAPIError: &NewsdataAPIError{StatusCode: 500, Message: "boom"}},
		"network":        &NewsdataNetworkError{Err: errors.New("connection refused")},
		"websocket":      wsErr,
		"websocket auth": &NewsdataWebSocketAuthError{NewsdataWebSocketError: &NewsdataWebSocketError{Message: "Unauthorized"}},
	}
	for name, err := range all {
		var nd *NewsdataError
		if !errors.As(err, &nd) {
			t.Errorf("%s: errors.As(err, &nd) = false", name)
			continue
		}
		if nd.Error() != err.Error() {
			t.Errorf("%s: nd.Error() = %q, want %q", name, nd.Error(), err.Error())
		}
		if !errors.Is(nd, err) {
			t.Errorf("%s: the matched NewsdataError must wrap the original error", name)
		}
	}
	// The sentinels keep working.
	if !errors.Is(all["auth"], ErrAPI) || !errors.Is(all["network"], ErrNetwork) || !errors.Is(all["websocket auth"], ErrWebSocket) {
		t.Error("errors.Is with the sentinels must keep working")
	}
}

func TestARealAuthFailureMatchesTheCatchAll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":"error","results":{"message":"bad key","code":"Unauthorized"}}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}

	_, err = c.Latest(context.Background(), Params{"q": "x"})
	var nd *NewsdataError
	if !errors.As(err, &nd) {
		t.Fatalf("errors.As(%v, *NewsdataError) = false", err)
	}
	var authErr *NewsdataAuthError
	if !errors.As(nd, &authErr) {
		t.Error("the specific error must stay reachable through the catch-all")
	}
}
