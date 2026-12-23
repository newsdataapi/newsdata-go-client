package newsdataapi

import (
	"context"
	"encoding/json"
)

// Latest fetches the latest news. GET /1/latest.
func (c *Client) Latest(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointLatest, params)
}

// Archive fetches historical news. GET /1/archive.
func (c *Client) Archive(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointArchive, params)
}

// Crypto fetches cryptocurrency news. GET /1/crypto.
func (c *Client) Crypto(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCrypto, params)
}

// Sources lists available news sources. GET /1/sources. Single-page endpoint;
// ScrollAll and Paginate are not supported for this one.
func (c *Client) Sources(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointSources, params)
}

// Market fetches market / financial news. GET /1/market.
func (c *Client) Market(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointMarket, params)
}

// Count fetches news counts for a date range: one total, or one count per
// time interval when params sets "interval". GET /1/count.
// Requires "from_date" and "to_date" in params.
func (c *Client) Count(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCount, params)
}

// CryptoCount fetches crypto news counts: one total, or one count per time
// interval when params sets "interval". GET /1/crypto/count.
// Requires "from_date" and "to_date" in params.
func (c *Client) CryptoCount(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCryptoCount, params)
}

// MarketCount fetches market news counts: one total, or one count per time
// interval when params sets "interval". GET /1/market/count.
// Requires "from_date" and "to_date" in params.
func (c *Client) MarketCount(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointMarketCount, params)
}

// ---- v2 endpoints ---------------------------------------------------------
//
// v2 renames the filter vocabulary to snake_case (q_in_title, exclude_country,
// source_priority, content, remove_duplicate, ...) and folds
// domain/domainurl/excludedomain/excludedomainurl into source_url /
// exclude_source_url. Responses carry total_results / next_page, which
// Response decodes into TotalResults / NextPage transparently.

// NewsV2 fetches the latest news, or historical news when params carries
// "from_date" / "to_date". GET /2/news.
//
// There is no /2/archive; this endpoint covers both.
func (c *Client) NewsV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointNewsV2, params)
}

// MarketV2 fetches market / financial news. GET /2/market.
func (c *Client) MarketV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointMarketV2, params)
}

// CryptoV2 fetches cryptocurrency news. GET /2/crypto.
func (c *Client) CryptoV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCryptoV2, params)
}

// SourcesV2 lists available news sources. GET /2/sources. Single-page
// endpoint; ScrollAll and Paginate are not supported for this one.
func (c *Client) SourcesV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointSourcesV2, params)
}

// CountNewsV2 fetches news counts per time interval. GET /2/count/news.
func (c *Client) CountNewsV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCountNewsV2, params)
}

// CountMarketV2 fetches market news counts per time interval.
// GET /2/count/market.
func (c *Client) CountMarketV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCountMarketV2, params)
}

// CountCryptoV2 fetches crypto news counts per time interval.
// GET /2/count/crypto.
func (c *Client) CountCryptoV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCountCryptoV2, params)
}

// WebSocketRegisterNews registers a real-time news query.
// POST /2/websocket/register/news.
//
// The real-time service is v2 only, so params takes the same filter names as
// NewsV2 (q, q_in_title, country, exclude_country, source_url, content,
// exclude_field, timezone, ...); the date, paging and sorting filters, id and
// url do not apply to a standing query. The streamed articles use the NewsV2
// layout. The new query's registration_id is in the response results — pass
// it to WebSocket.Stream to receive the matching articles.
//
// Registering an identical query twice answers HTTP 409; the existing id is in
// the NewsdataAPIError's ResponseBody.
//
// Replaces the deprecated WebSocketRegister.
func (c *Client) WebSocketRegisterNews(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointWebSocketRegisterNews, params)
}

// WebSocketRegisterMarket registers a real-time query for financial-market
// news. POST /2/websocket/register/market.
//
// It needs market access on the plan; without it the server answers HTTP 403,
// returned as *NewsdataAuthError. params takes the MarketV2 filter names that
// apply to a standing query, market_id included (listing ids such as
// "aapl-us-vy"); category, exclude_category and region are not accepted and
// return a *NewsdataValidationError before any request. The streamed articles
// use the MarketV2 layout: ArticleV2.MarketID and ArticleV2.Ticker are set,
// Category and AI.Region are empty. The new query's registration_id is in the
// response results; an identical query answers HTTP 409 as on
// WebSocketRegisterNews.
func (c *Client) WebSocketRegisterMarket(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointWebSocketRegisterMarket, params)
}

// WebSocketRegister registers a real-time news query.
// POST /2/websocket/register/news.
//
// It takes exactly the parameters of WebSocketRegisterNews and registers the
// same news query.
//
// Deprecated: Use WebSocketRegisterNews instead, or WebSocketRegisterMarket
// for market news. WebSocketRegister will be removed in a future release.
func (c *Client) WebSocketRegister(ctx context.Context, params Params) (*Response, error) {
	return c.WebSocketRegisterNews(ctx, params)
}

// WebSocketFetch lists the account's registered real-time queries.
// GET /2/websocket/fetch.
//
// Results is a JSON array with one entry per query, each carrying its
// registration_id, its stream_type ("news" or "market"), the filters it was
// registered with (query), how many devices are streaming it now
// (active_clients) and when one last connected (last_used, UTC). Unmarshal
// Results into your own type — ArticlesV2() and Articles() are for the news
// endpoints.
func (c *Client) WebSocketFetch(ctx context.Context) (*Response, error) {
	return c.do(ctx, EndpointWebSocketFetch, nil)
}

// WebSocketDelete removes the registered real-time query identified by
// registrationID. DELETE /2/websocket/delete.
func (c *Client) WebSocketDelete(ctx context.Context, registrationID string) (*Response, error) {
	if registrationID == "" {
		return nil, &NewsdataValidationError{
			Param: "registration_id", Message: "must be a non-empty string",
		}
	}
	return c.do(ctx, EndpointWebSocketDelete, Params{"registration_id": registrationID})
}

// ScrollAll follows next_page cursors (nextPage in v1) and returns one merged
// Response, capped at maxResults results (0 = no cap, follow until
// exhaustion; a negative maxResults is a *NewsdataValidationError before any
// request).
//
// On the news endpoints, Results is every page's articles concatenated. On
// the count endpoints that answer with per-interval counts (every v2 count,
// and a v1 count called with an interval), Results is every page's counts
// concatenated and maxResults caps their number; on a v2 count, TotalResults
// is the overall count. A v1 count called without an interval answers with
// one object, returned as Results (see Aggregate()).
//
// endpoint must be one of the news or count Endpoint* constants
// (EndpointLatest, EndpointNewsV2, EndpointCountNewsV2, ...). Any other
// endpoint, sources and WebSocket included, is a *NewsdataValidationError
// before any request.
func (c *Client) ScrollAll(ctx context.Context, endpoint string, params Params, maxResults int) (*Response, error) {
	if !pageableEndpoints[endpoint] {
		return nil, &NewsdataValidationError{
			Message: "ScrollAll is not supported for the " + endpoint + " endpoint",
		}
	}
	if maxResults < 0 {
		return nil, &NewsdataValidationError{
			Param: "maxResults", Message: "must not be negative (0 means no cap)",
		}
	}

	// Validated once: later pages only add the cursor (a rawQuery must stay the
	// only caller parameter, so it cannot be validated again with it). The
	// encoded copy leaves the caller's map untouched.
	req, err := validateAndEncode(endpoint, params)
	if err != nil {
		return nil, err
	}

	var (
		merged   = []json.RawMessage{}
		total    int
		nextPage string
		lastResp *Response
	)

	for {
		resp, err := c.send(ctx, endpoint, req)
		if err != nil {
			return nil, err
		}
		lastResp = resp
		total = resp.TotalResults

		// News pages: Results is an array → split and append items.
		// Object results (a v1 count without interval) stay as-is in lastResp.
		if items, err := splitJSONArray(resp.Results); err == nil && items != nil {
			merged = append(merged, items...)
		}

		nextPage = resp.NextPage
		if maxResults > 0 && len(merged) >= maxResults {
			merged = merged[:maxResults]
			nextPage = ""
		}
		if nextPage == "" {
			break
		}
		req.Set("page", nextPage)
		if !sleepCtx(ctx, c.paginationDelay) {
			return nil, &NewsdataNetworkError{Err: ctx.Err()}
		}
	}

	out := &Response{
		Status:       "success",
		TotalResults: total,
		NextPage:     "",
	}
	if len(merged) > 0 {
		// Re-assemble as a JSON array.
		joined, err := joinJSONArray(merged)
		if err != nil {
			return nil, &NewsdataAPIError{Message: "could not merge pages: " + err.Error()}
		}
		out.Results = joined
	} else if lastResp != nil {
		// No array items were accumulated, e.g. a v1 count without interval.
		out.Results = lastResp.Results
	}
	if c.includeHeaders && lastResp != nil {
		out.ResponseHeaders = lastResp.ResponseHeaders
	}
	return out, nil
}

// Paginate calls the endpoint once per page, invoking yield on each. Return
// false from yield to stop early; the function returns the error yield was
// called with (if any) or nil on clean completion.
//
// endpoint must be one of the news or count Endpoint* constants
// (EndpointLatest, EndpointNewsV2, EndpointCountNewsV2, ...). Any other
// endpoint, sources and WebSocket included, is a *NewsdataValidationError
// before any request.
func (c *Client) Paginate(
	ctx context.Context,
	endpoint string,
	params Params,
	yield func(*Response, error) bool,
) error {
	if !pageableEndpoints[endpoint] {
		err := &NewsdataValidationError{
			Message: "Paginate is not supported for the " + endpoint + " endpoint",
		}
		yield(nil, err)
		return err
	}

	// Validated once, before the first page; later pages only add the cursor.
	req, err := validateAndEncode(endpoint, params)
	if err != nil {
		yield(nil, err)
		return err
	}

	for {
		resp, err := c.send(ctx, endpoint, req)
		cont := yield(resp, err)
		if err != nil {
			return err
		}
		if !cont {
			return nil
		}
		// A v1 count without interval returns an object (not an array) and has
		// no further page. Stop after yielding it.
		if resp.Results != nil && len(resp.Results) > 0 && resp.Results[0] == '{' {
			return nil
		}
		if resp.NextPage == "" {
			return nil
		}
		req.Set("page", resp.NextPage)
		if !sleepCtx(ctx, c.paginationDelay) {
			err := &NewsdataNetworkError{Err: ctx.Err()}
			yield(nil, err)
			return err
		}
	}
}

// splitJSONArray decodes a top-level JSON array into its element RawMessages.
// Returns (nil, nil) if data is empty or not an array.
func splitJSONArray(data json.RawMessage) ([]json.RawMessage, error) {
	if len(data) == 0 || data[0] != '[' {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// joinJSONArray re-serializes a slice of RawMessages as a JSON array.
func joinJSONArray(items []json.RawMessage) (json.RawMessage, error) {
	return json.Marshal(items)
}
