package newsdataapi

import (
	"errors"
	"fmt"
	"strings"
)

// Every error returned by the SDK matches NewsdataError, so callers can use
//
//	var ndErr *newsdataapi.NewsdataError
//	if errors.As(err, &ndErr) { ... }
//
// as a catch-all: the matched NewsdataError carries the same message and wraps
// the specific error, which errors.As can still reach. More specific types are
// provided for cases where callers want to react differently (validation,
// auth, rate limiting, etc.).

// NewsdataError is the base type wrapping every SDK-originated error.
type NewsdataError struct {
	Op  string // optional: the API operation, e.g. "latest"
	Msg string
	Err error
}

func (e *NewsdataError) Error() string {
	if e.Op != "" {
		return fmt.Sprintf("newsdataapi: %s: %s", e.Op, e.Msg)
	}
	return "newsdataapi: " + e.Msg
}

func (e *NewsdataError) Unwrap() error { return e.Err }

// newError constructs a NewsdataError.
func newError(op, msg string, err error) *NewsdataError {
	return &NewsdataError{Op: op, Msg: msg, Err: err}
}

// NewsdataValidationError indicates a parameter failed client-side validation.
// No request was sent.
type NewsdataValidationError struct {
	Param   string // The offending parameter name, when known.
	Message string
}

func (e *NewsdataValidationError) Error() string {
	if e.Param != "" {
		return fmt.Sprintf("newsdataapi: invalid param %q: %s", e.Param, e.Message)
	}
	return "newsdataapi: " + e.Message
}

// NewsdataAPIError indicates the API returned a structured error response.
type NewsdataAPIError struct {
	StatusCode   int
	Message      string
	ResponseBody []byte
}

func (e *NewsdataAPIError) Error() string {
	return fmt.Sprintf("newsdataapi: API error %d: %s", e.StatusCode, e.Message)
}

// NewsdataAuthError is raised on 401 / 403 responses.
type NewsdataAuthError struct{ *NewsdataAPIError }

func (e *NewsdataAuthError) Error() string {
	return fmt.Sprintf("newsdataapi: auth error %d: %s", e.StatusCode, e.Message)
}

// Unwrap allows `errors.As` to also match NewsdataAPIError on this type.
func (e *NewsdataAuthError) Unwrap() error { return e.NewsdataAPIError }

// NewsdataRateLimitError is raised on 429 responses once retries are exhausted.
type NewsdataRateLimitError struct {
	*NewsdataAPIError
	RetryAfter int // seconds, when the Retry-After header was parseable; 0 otherwise
}

func (e *NewsdataRateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("newsdataapi: rate limited (retry after %ds): %s", e.RetryAfter, e.Message)
	}
	return fmt.Sprintf("newsdataapi: rate limited: %s", e.Message)
}

func (e *NewsdataRateLimitError) Unwrap() error { return e.NewsdataAPIError }

// NewsdataAPILimitExceededError is raised on 429 when the account's pool of
// API credits is exhausted, rather than a transient rate limit having been
// hit. Never retried — waiting out the backoff cannot conjure more credits.
type NewsdataAPILimitExceededError struct {
	*NewsdataRateLimitError
}

func (e *NewsdataAPILimitExceededError) Error() string {
	return "newsdataapi: API credits exhausted: " + e.Message
}

// Unwrap allows `errors.As` to also match NewsdataRateLimitError on this type.
func (e *NewsdataAPILimitExceededError) Unwrap() error { return e.NewsdataRateLimitError }

// NewsdataAPIKeyLimitExceededError is raised on 429 when this specific API
// key's own credit cap is exhausted, even though the account's overall pool
// may still have credits left. Never retried.
type NewsdataAPIKeyLimitExceededError struct {
	*NewsdataRateLimitError
}

func (e *NewsdataAPIKeyLimitExceededError) Error() string {
	return "newsdataapi: API key credit limit exhausted: " + e.Message
}

// Unwrap allows `errors.As` to also match NewsdataRateLimitError on this type.
func (e *NewsdataAPIKeyLimitExceededError) Unwrap() error { return e.NewsdataRateLimitError }

// NewsdataServerError is raised on 5xx responses once retries are exhausted.
type NewsdataServerError struct{ *NewsdataAPIError }

func (e *NewsdataServerError) Error() string {
	return fmt.Sprintf("newsdataapi: server error %d: %s", e.StatusCode, e.Message)
}

func (e *NewsdataServerError) Unwrap() error { return e.NewsdataAPIError }

// NewsdataNetworkError indicates a transport-level failure (DNS, TLS, timeout,
// context cancellation) prevented the request from completing.
type NewsdataNetworkError struct {
	Err error
}

func (e *NewsdataNetworkError) Error() string {
	// net/http quotes the request URL in its errors; never show the API key.
	return "newsdataapi: network error: " + redactAPIKey(e.Err.Error())
}

func (e *NewsdataNetworkError) Unwrap() error { return e.Err }

// NewsdataWebSocketError indicates a real-time stream failure (see WebSocket).
//
// When the server explained the failure in an error response before closing
// ({"status":"error","results":{"message":...,"code":...}}), Message is the
// server's explanation, Code its error code (for example "Unauthorized" or
// "ServerError") and ResponseBody the raw response.
type NewsdataWebSocketError struct {
	Message      string
	Code         string // the server's error code, when it sent one
	ResponseBody []byte // the server's raw error response, when it sent one
	Err          error
}

func (e *NewsdataWebSocketError) Error() string {
	return "newsdataapi: websocket error: " + e.Message
}

func (e *NewsdataWebSocketError) Unwrap() error { return e.Err }

// NewsdataWebSocketAuthError indicates the server rejected the connection —
// bad API key, missing WebSocket entitlement (or market access, for a market
// registration), unknown registration_id, device limit reached, or exhausted
// quota. It is never retried, regardless of the reconnect setting.
type NewsdataWebSocketAuthError struct {
	*NewsdataWebSocketError
}

func (e *NewsdataWebSocketAuthError) Error() string {
	return "newsdataapi: websocket rejected: " + e.Message
}

func (e *NewsdataWebSocketAuthError) Unwrap() error { return e.NewsdataWebSocketError }

// Sentinel for callers that want a single error.Is check.
var (
	ErrValidation = errors.New("newsdataapi: validation error")
	ErrAPI        = errors.New("newsdataapi: API error")
	ErrNetwork    = errors.New("newsdataapi: network error")
	ErrWebSocket  = errors.New("newsdataapi: websocket error")
)

// asNewsdataError implements the catch-all for errors.As: it fills a
// **NewsdataError target with a NewsdataError that has err's message and
// wraps err.
func asNewsdataError(err error, target any) bool {
	t, ok := target.(**NewsdataError)
	if !ok {
		return false
	}
	*t = &NewsdataError{Msg: strings.TrimPrefix(err.Error(), "newsdataapi: "), Err: err}
	return true
}

// As hooks so errors.As(err, &ndErr) with ndErr *NewsdataError matches every
// SDK error. Each type has its own method, so the match wraps that type and
// not an embedded one.
func (e *NewsdataValidationError) As(target any) bool          { return asNewsdataError(e, target) }
func (e *NewsdataAPIError) As(target any) bool                 { return asNewsdataError(e, target) }
func (e *NewsdataAuthError) As(target any) bool                { return asNewsdataError(e, target) }
func (e *NewsdataRateLimitError) As(target any) bool           { return asNewsdataError(e, target) }
func (e *NewsdataAPILimitExceededError) As(target any) bool    { return asNewsdataError(e, target) }
func (e *NewsdataAPIKeyLimitExceededError) As(target any) bool { return asNewsdataError(e, target) }
func (e *NewsdataServerError) As(target any) bool              { return asNewsdataError(e, target) }
func (e *NewsdataNetworkError) As(target any) bool             { return asNewsdataError(e, target) }
func (e *NewsdataWebSocketError) As(target any) bool           { return asNewsdataError(e, target) }
func (e *NewsdataWebSocketAuthError) As(target any) bool       { return asNewsdataError(e, target) }

// Is hooks so callers can use errors.Is(err, ErrValidation) etc.
func (e *NewsdataValidationError) Is(target error) bool { return target == ErrValidation }
func (e *NewsdataAPIError) Is(target error) bool        { return target == ErrAPI }
func (e *NewsdataNetworkError) Is(target error) bool    { return target == ErrNetwork }
func (e *NewsdataWebSocketError) Is(target error) bool  { return target == ErrWebSocket }
