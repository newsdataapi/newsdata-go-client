package newsdataapi

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

// News and market registration: WebSocketRegisterNews and
// WebSocketRegisterMarket each validate against their own allowed names and
// post to their own register endpoint. The deprecated WebSocketRegister /
// WebSocket.Register keep registering news.

type registerCall struct {
	method string
	path   string
	query  url.Values
}

// registerServer starts a server that answers every request with a new
// registration. The returned func lists the requests received so far.
func registerServer(t *testing.T) (*Client, func() []registerCall) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []registerCall
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, registerCall{r.Method, r.URL.Path, r.URL.Query()})
		mu.Unlock()
		_, _ = w.Write([]byte(`{"status":"success","results":{"registration_id":"reg-9"}}`))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	return c, func() []registerCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]registerCall(nil), calls...)
	}
}

type registerFunc func(context.Context, Params) (*Response, error)

// The register paths, as the test server sees them.
const (
	registerNewsPath   = "/2/websocket/register/news"
	registerMarketPath = "/2/websocket/register/market"
)

// onlyRegisterCall checks that exactly one request was sent, as a POST to
// path, and returns its query.
func onlyRegisterCall(t *testing.T, calls []registerCall, path string) url.Values {
	t.Helper()
	if len(calls) != 1 {
		t.Fatalf("%d request(s) sent, want 1", len(calls))
	}
	if calls[0].method != http.MethodPost {
		t.Errorf("method = %s, want POST", calls[0].method)
	}
	if calls[0].path != path {
		t.Errorf("path = %s, want %s", calls[0].path, path)
	}
	return calls[0].query
}

// wantValidationError checks err is a *NewsdataValidationError naming param.
func wantValidationError(t *testing.T, err error, param string) {
	t.Helper()
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error = %v (%T), want *NewsdataValidationError", err, err)
	}
	if ve.Param != param {
		t.Errorf("Param = %q, want %q (%v)", ve.Param, param, err)
	}
}

// The endpoint selects the feed, so no news_type is sent.
func TestWebSocketRegisterNewsPostsToTheNewsEndpoint(t *testing.T) {
	c, calls := registerServer(t)
	if _, err := c.WebSocketRegisterNews(context.Background(), Params{"q": "nvidia", "category": "business"}); err != nil {
		t.Fatal(err)
	}
	q := onlyRegisterCall(t, calls(), registerNewsPath)
	for name, want := range map[string]string{"q": "nvidia", "category": "business"} {
		if got := q.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if _, ok := q["news_type"]; ok {
		t.Errorf("news_type sent: %v", q)
	}
}

func TestWebSocketRegisterMarketPostsToTheMarketEndpoint(t *testing.T) {
	c, calls := registerServer(t)
	resp, err := c.WebSocketRegisterMarket(context.Background(), Params{
		"market_id": []string{"aapl-us-vy", "msft-us-vy"},
	})
	if err != nil {
		t.Fatal(err)
	}
	q := onlyRegisterCall(t, calls(), registerMarketPath)
	if _, ok := q["news_type"]; ok {
		t.Errorf("news_type sent: %v", q)
	}
	if got := q.Get("market_id"); got != "aapl-us-vy,msft-us-vy" {
		t.Errorf("market_id = %q, want aapl-us-vy,msft-us-vy", got)
	}
	agg, err := resp.Aggregate()
	if err != nil {
		t.Fatal(err)
	}
	if agg["registration_id"] != "reg-9" {
		t.Errorf("registration_id = %v, want reg-9", agg["registration_id"])
	}
}

// A success envelope with no results field is accepted, as on the news
// method.
func TestWebSocketRegisterMarketAcceptsResultlessSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success"}`))
	}))
	defer srv.Close()
	c, err := NewClient("key", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.WebSocketRegisterMarket(context.Background(), Params{"market_id": "aapl-us-vy"}); err != nil {
		t.Errorf("resultless success should not error, got %v", err)
	}
}

func TestWebSocketRegisterMarketRejectsNewsOnlyParams(t *testing.T) {
	c, calls := registerServer(t)
	for _, name := range []string{"category", "exclude_category", "region"} {
		_, err := c.WebSocketRegisterMarket(context.Background(), Params{"q": "earnings", name: "x"})
		wantValidationError(t, err, name)

		_, err = c.WebSocketRegisterMarket(context.Background(), Params{"rawQuery": "q=earnings&" + name + "=x"})
		wantValidationError(t, err, name)
	}
	if n := len(calls()); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}

func TestUnsupportedFilterErrorNamesTheRegisterEndpoint(t *testing.T) {
	c, calls := registerServer(t)
	_, err := c.WebSocketRegisterMarket(context.Background(), Params{"market_id": "aapl-us-vy", "category": "business"})
	if want := `newsdataapi: invalid param "category": unsupported parameter for the websocket_register_market endpoint`; err == nil || err.Error() != want {
		t.Errorf("market error = %v, want %s", err, want)
	}
	_, err = c.WebSocketRegisterNews(context.Background(), Params{"market_id": "aapl-us-vy"})
	if want := `newsdataapi: invalid param "market_id": unsupported parameter for the websocket_register_news endpoint`; err == nil || err.Error() != want {
		t.Errorf("news error = %v, want %s", err, want)
	}
	if n := len(calls()); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}

func TestWebSocketRegisterNewsRejectsMarketID(t *testing.T) {
	c, calls := registerServer(t)
	_, err := c.WebSocketRegisterNews(context.Background(), Params{"q": "x", "market_id": "aapl-us-vy"})
	wantValidationError(t, err, "market_id")

	_, err = c.WebSocketRegisterNews(context.Background(), Params{"rawQuery": "q=x&market_id=aapl-us-vy"})
	wantValidationError(t, err, "market_id")

	if n := len(calls()); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}

// news_type is not a register parameter (the endpoint selects the feed): as a
// parameter or inside rawQuery it is an unknown name on every register method.
func TestEveryRegisterMethodRejectsACallerSuppliedNewsType(t *testing.T) {
	c, calls := registerServer(t)
	ws := NewWebSocket(c)
	methods := map[string]registerFunc{
		"Client.WebSocketRegisterNews":   c.WebSocketRegisterNews,
		"Client.WebSocketRegisterMarket": c.WebSocketRegisterMarket,
		"Client.WebSocketRegister":       c.WebSocketRegister,
		"WebSocket.RegisterNews":         ws.RegisterNews,
		"WebSocket.RegisterMarket":       ws.RegisterMarket,
		"WebSocket.Register":             ws.Register,
	}
	for name, register := range methods {
		for _, params := range []Params{
			{"q": "x", "news_type": "market"},
			{"q": "x", "news_type": "news"},
			{"rawQuery": "q=x&news_type=market"},
			{"rawQuery": "news_type=news&q=x"},
		} {
			_, err := register(context.Background(), params)
			var ve *NewsdataValidationError
			if !errors.As(err, &ve) || ve.Param != "news_type" {
				t.Errorf("%s(%v): error = %v, want a validation error on news_type", name, params, err)
			}
		}
	}
	if n := len(calls()); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}

func TestWebSocketRegisterWithOnlyRawQuerySendsItsParameters(t *testing.T) {
	cases := []struct {
		name     string
		register func(*Client) registerFunc
		raw      string
		path     string
		want     map[string]string
	}{
		{
			"news",
			func(c *Client) registerFunc { return c.WebSocketRegisterNews },
			"q=bitcoin&language=en",
			registerNewsPath,
			map[string]string{"q": "bitcoin", "language": "en"},
		},
		{
			"market",
			func(c *Client) registerFunc { return c.WebSocketRegisterMarket },
			"market_id=aapl-us-vy&language=en",
			registerMarketPath,
			map[string]string{"market_id": "aapl-us-vy", "language": "en"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := registerServer(t)
			if _, err := tc.register(c)(context.Background(), Params{"rawQuery": tc.raw}); err != nil {
				t.Fatal(err)
			}
			q := onlyRegisterCall(t, calls(), tc.path)
			for name, want := range tc.want {
				if got := q.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// The market list is exactly the server's: the news list minus category,
// exclude_category and region, plus market_id (23 names).
func TestWebSocketRegisterMarketAllowlistIsTheNewsListMinusThreePlusMarketID(t *testing.T) {
	want := map[string]bool{"market_id": true}
	for name := range filters[EndpointWebSocketRegisterNews] {
		switch name {
		case "category", "exclude_category", "region":
		default:
			want[name] = true
		}
	}
	got := filters[EndpointWebSocketRegisterMarket]
	if len(got) != 23 || !reflect.DeepEqual(got, want) {
		t.Errorf("market allowlist = %v, want %v", sortedNames(got), sortedNames(want))
	}
	if len(filters[EndpointWebSocketRegisterNews]) != 25 {
		t.Errorf("news allowlist has %d names, want 25", len(filters[EndpointWebSocketRegisterNews]))
	}
}

func sortedNames(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func TestWebSocketRegisterMarketKeepsTheSharedValidation(t *testing.T) {
	c, calls := registerServer(t)
	var ve *NewsdataValidationError

	_, err := c.WebSocketRegisterMarket(context.Background(), Params{"q": "x", "q_in_title": "y"})
	if !errors.As(err, &ve) || !strings.Contains(ve.Message, "mutually exclusive") {
		t.Errorf("q + q_in_title: error = %v, want the mutually-exclusive error", err)
	}
	_, err = c.WebSocketRegisterMarket(context.Background(), Params{"market_id": "aapl-us-vy", "sentiment_score": 0.5})
	wantValidationError(t, err, "sentiment_score")

	if n := len(calls()); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}

func TestWebSocketRegisterMarketDoesNotMutateCallerParams(t *testing.T) {
	c, _ := registerServer(t)
	params := Params{"market_id": "aapl-us-vy"}
	if _, err := c.WebSocketRegisterMarket(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	if len(params) != 1 || params["market_id"] != "aapl-us-vy" {
		t.Errorf("WebSocketRegisterMarket changed the caller's Params: %v", params)
	}
}

// The deprecated method still registers news and takes exactly the news
// method's parameters.
func TestDeprecatedWebSocketRegisterStillRegistersNews(t *testing.T) {
	c, calls := registerServer(t)
	if _, err := c.WebSocketRegister(context.Background(), Params{"q": "pizza", "region": "london"}); err != nil {
		t.Fatal(err)
	}
	q := onlyRegisterCall(t, calls(), registerNewsPath)
	for name, want := range map[string]string{"q": "pizza", "region": "london"} {
		if got := q.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	_, err := c.WebSocketRegister(context.Background(), Params{"q": "x", "market_id": "aapl-us-vy"})
	wantValidationError(t, err, "market_id")
	if n := len(calls()); n != 1 {
		t.Errorf("%d request(s) sent, want only the first", n)
	}
}

func TestWebSocketRegisterWrappersDelegate(t *testing.T) {
	cases := []struct {
		name     string
		register func(*WebSocket) registerFunc
		params   Params
		path     string
		want     map[string]string
	}{
		{
			"RegisterNews",
			func(w *WebSocket) registerFunc { return w.RegisterNews },
			Params{"q": "pizza", "category": "food"},
			registerNewsPath,
			map[string]string{"q": "pizza", "category": "food"},
		},
		{
			"RegisterMarket",
			func(w *WebSocket) registerFunc { return w.RegisterMarket },
			Params{"market_id": []string{"aapl-us-vy", "msft-us-vy"}},
			registerMarketPath,
			map[string]string{"market_id": "aapl-us-vy,msft-us-vy"},
		},
		{
			"Register (deprecated)",
			func(w *WebSocket) registerFunc { return w.Register },
			Params{"q": "pizza", "region": "london"},
			registerNewsPath,
			map[string]string{"q": "pizza", "region": "london"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := registerServer(t)
			if _, err := tc.register(NewWebSocket(c))(context.Background(), tc.params); err != nil {
				t.Fatal(err)
			}
			q := onlyRegisterCall(t, calls(), tc.path)
			for name, want := range tc.want {
				if got := q.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}

	// Each wrapper validates with its own method's allowed names.
	c, calls := registerServer(t)
	ws := NewWebSocket(c)
	_, err := ws.RegisterNews(context.Background(), Params{"q": "x", "market_id": "aapl-us-vy"})
	wantValidationError(t, err, "market_id")
	_, err = ws.Register(context.Background(), Params{"q": "x", "market_id": "aapl-us-vy"})
	wantValidationError(t, err, "market_id")
	_, err = ws.RegisterMarket(context.Background(), Params{"q": "x", "category": "business"})
	wantValidationError(t, err, "category")
	if n := len(calls()); n != 0 {
		t.Errorf("%d request(s) sent, want none", n)
	}
}

func TestDeprecatedRegisterMethodsKeepTheNewsSignature(t *testing.T) {
	c, err := NewClient("key")
	if err != nil {
		t.Fatal(err)
	}
	ws := NewWebSocket(c)
	if a, b := reflect.TypeOf(c.WebSocketRegister), reflect.TypeOf(c.WebSocketRegisterNews); a != b {
		t.Errorf("Client.WebSocketRegister is %v, want %v like WebSocketRegisterNews", a, b)
	}
	if a, b := reflect.TypeOf(ws.Register), reflect.TypeOf(ws.RegisterNews); a != b {
		t.Errorf("WebSocket.Register is %v, want %v like RegisterNews", a, b)
	}
}

// Go marks a deprecated identifier with a doc paragraph that starts with
// "Deprecated: ". The old register methods carry one naming their
// replacements; the new ones carry none.
func TestDeprecatedRegisterMethodsAreMarkedDeprecated(t *testing.T) {
	docs := map[string]string{} // "Recv.Method" -> doc text
	fset := token.NewFileSet()
	for _, file := range []string{"endpoints.go", "websocket.go"} {
		f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
				continue
			}
			star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
			if !ok {
				continue
			}
			recv, ok := star.X.(*ast.Ident)
			if !ok {
				continue
			}
			docs[recv.Name+"."+fn.Name.Name] = fn.Doc.Text()
		}
	}

	deprecated := func(key string) (string, bool) {
		text, ok := docs[key]
		if !ok {
			t.Fatalf("%s not found", key)
		}
		for _, para := range strings.Split(text, "\n\n") {
			if strings.HasPrefix(para, "Deprecated: ") {
				return strings.Join(strings.Fields(para), " "), true
			}
		}
		return "", false
	}

	for key, want := range map[string]string{
		"Client.WebSocketRegister": "Deprecated: Use WebSocketRegisterNews instead, or WebSocketRegisterMarket" +
			" for market news. WebSocketRegister will be removed in a future release.",
		"WebSocket.Register": "Deprecated: Use RegisterNews instead, or RegisterMarket for market news." +
			" Register will be removed in a future release.",
	} {
		got, ok := deprecated(key)
		if !ok {
			t.Errorf("%s has no Deprecated paragraph", key)
		} else if got != want {
			t.Errorf("%s deprecation = %q, want %q", key, got, want)
		}
	}
	for _, key := range []string{
		"Client.WebSocketRegisterNews", "Client.WebSocketRegisterMarket",
		"WebSocket.RegisterNews", "WebSocket.RegisterMarket",
	} {
		if got, ok := deprecated(key); ok {
			t.Errorf("%s should not be deprecated, has %q", key, got)
		}
	}
}

// The released EndpointWebSocketRegister keeps its value and is marked
// deprecated in favour of EndpointWebSocketRegisterNews.
func TestEndpointWebSocketRegisterIsDeprecated(t *testing.T) {
	if EndpointWebSocketRegister != "websocket_register" {
		t.Errorf("EndpointWebSocketRegister = %q, want websocket_register", EndpointWebSocketRegister)
	}
	f, err := parser.ParseFile(token.NewFileSet(), "client.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var doc *ast.CommentGroup
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			for _, name := range spec.(*ast.ValueSpec).Names {
				if name.Name == "EndpointWebSocketRegister" {
					doc = spec.(*ast.ValueSpec).Doc
				}
			}
		}
	}
	if doc == nil {
		t.Fatal("EndpointWebSocketRegister has no doc comment")
	}
	want := "Deprecated: Use EndpointWebSocketRegisterNews instead." +
		" EndpointWebSocketRegister will be removed in a future release."
	for _, para := range strings.Split(doc.Text(), "\n\n") {
		if strings.HasPrefix(para, "Deprecated: ") {
			if got := strings.Join(strings.Fields(para), " "); got != want {
				t.Errorf("deprecation = %q, want %q", got, want)
			}
			return
		}
	}
	t.Errorf("EndpointWebSocketRegister has no Deprecated paragraph: %q", doc.Text())
}
