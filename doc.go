// Package newsdataapi is the official Go client for the Newsdata.io REST API.
//
// It wraps every endpoint of both API versions with client-side parameter
// validation, retries with exponential backoff, scroll/paginate helpers, and a
// typed error hierarchy:
//
//   - v2: NewsV2, MarketV2, CryptoV2, SourcesV2, CountNewsV2, CountMarketV2,
//     CountCryptoV2, plus the real-time service (WebSocketRegisterNews,
//     WebSocketRegisterMarket, WebSocketFetch, WebSocketDelete and
//     WebSocket.Stream), which is v2 only;
//   - v1: Latest, Archive, Sources, Crypto, Market, Count, CryptoCount,
//     MarketCount.
//
// v2 takes the snake_case filter vocabulary (q_in_title, exclude_country,
// source_url, source_priority, content, remove_duplicate, ...) and answers
// with total_results / next_page, which Response decodes into TotalResults /
// NextPage so callers need not branch on the version.
//
// Quickstart:
//
//	client, err := newsdataapi.NewClient("YOUR_API_KEY")
//	if err != nil {
//	    log.Fatal(err)
//	}
//	resp, err := client.NewsV2(context.Background(), newsdataapi.Params{
//	    "q":        "bitcoin",
//	    "country":  []string{"us", "gb"},
//	    "language": "en",
//	})
//	if err != nil {
//	    log.Fatal(err)
//	}
//	articles, _ := resp.ArticlesV2()
//	for _, a := range articles {
//	    fmt.Println(a.Title, "-", a.URL)
//	}
//
// All methods accept a context.Context for cancellation and deadlines. Errors
// are typed (NewsdataValidationError, NewsdataAuthError, NewsdataRateLimitError
// and its quota subtypes NewsdataAPILimitExceededError and
// NewsdataAPIKeyLimitExceededError, NewsdataServerError, NewsdataAPIError,
// NewsdataNetworkError, and for the stream NewsdataWebSocketError and
// NewsdataWebSocketAuthError) and can be inspected with errors.As; every one of
// them also matches *NewsdataError, the catch-all.
package newsdataapi
