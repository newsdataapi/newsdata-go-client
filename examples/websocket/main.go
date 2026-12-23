// Real-time news streaming.
//
//	NEWSDATA_API_KEY=<your key> go run ./examples/websocket
//
// Articles are matched by a registered query. If NEWSDATA_REGISTRATION_ID is
// set, that query is streamed directly; otherwise the example registers a demo
// query first and prints the resulting registration_id so you can reuse it on
// the next run — or remove it later with WebSocketDelete. The demo query is a
// news query (q="pizza"); set NEWSDATA_WS_TYPE=market for a financial-market
// query instead (market_id aapl-us-vy and msft-us-vy, which needs market
// access on your plan). Market articles also carry the tickers they mention.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/newsdataapi/newsdata-go-client"
)

// demoMarketIDs are the Apple and Microsoft listings the market demo query
// follows.
var demoMarketIDs = []string{"aapl-us-vy", "msft-us-vy"}

func main() {
	apiKey := os.Getenv("NEWSDATA_API_KEY")
	if apiKey == "" {
		log.Fatal("set NEWSDATA_API_KEY in your env")
	}

	client, err := newsdataapi.NewClient(apiKey)
	if err != nil {
		log.Fatal(err)
	}

	// Stop cleanly on Ctrl-C.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	registrationID := os.Getenv("NEWSDATA_REGISTRATION_ID")
	if registrationID == "" {
		if registrationID, err = registerDemoQuery(ctx, client); err != nil {
			log.Fatal(err)
		}
	}

	fmt.Printf("streaming %s — Ctrl-C to stop\n", registrationID)

	ws := newsdataapi.NewWebSocket(client)
	err = ws.Stream(ctx, registrationID, func(resp *newsdataapi.Response) error {
		// The real-time feed is API v2, whose articles carry `url` and
		// `published_at` and group the source, media and AI fields.
		articles, err := resp.ArticlesV2()
		if err != nil {
			return err
		}
		for _, a := range articles {
			// market articles also list the tickers they mention
			tickers := ""
			if len(a.Ticker) > 0 {
				tickers = "[" + strings.Join(a.Ticker, ", ") + "] "
			}
			fmt.Printf("%s%s - %s (%s)\n", tickers, a.Title, a.URL, a.Source.Name)
		}
		return nil
	})

	var authErr *newsdataapi.NewsdataWebSocketAuthError
	switch {
	case err == nil, errors.Is(err, context.Canceled):
		fmt.Println("stopped")
	case errors.As(err, &authErr):
		// Also returned when a market query's plan has no market access.
		log.Fatalf("rejected: %v", err)
	default:
		log.Fatalf("stream error: %v", err)
	}
}

// registerDemoQuery registers the demo query — a market query when
// NEWSDATA_WS_TYPE=market, otherwise q="pizza" — and returns its
// registration_id. Registering an identical query again answers HTTP 409 with
// the existing id in the response body — reuse it instead of failing.
func registerDemoQuery(ctx context.Context, c *newsdataapi.Client) (string, error) {
	var (
		query string
		resp  *newsdataapi.Response
		err   error
	)
	if os.Getenv("NEWSDATA_WS_TYPE") == "market" {
		query = "market_id=" + strings.Join(demoMarketIDs, ",")
		resp, err = c.WebSocketRegisterMarket(ctx, newsdataapi.Params{"market_id": demoMarketIDs})
	} else {
		query = `q="pizza"`
		resp, err = c.WebSocketRegisterNews(ctx, newsdataapi.Params{"q": "pizza"})
	}
	if err != nil {
		var apiErr *newsdataapi.NewsdataAPIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == 409 {
			if id := registrationIDFrom(apiErr.ResponseBody); id != "" {
				fmt.Printf("query already registered; reusing %s\n", id)
				return id, nil
			}
		}
		return "", err
	}
	agg, err := resp.Aggregate()
	if err != nil {
		return "", err
	}
	id, _ := agg["registration_id"].(string)
	fmt.Printf("registered demo query %s -> %s\n", query, id)
	return id, nil
}

func registrationIDFrom(body []byte) string {
	var parsed struct {
		Results struct {
			RegistrationID string `json:"registration_id"`
		} `json:"results"`
	}
	if json.Unmarshal(body, &parsed) != nil {
		return ""
	}
	return parsed.Results.RegistrationID
}
