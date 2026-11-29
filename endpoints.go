package newsdataapi

import (
	"context"
	"encoding/json"
)

// Latest fetches real-time news. GET /1/latest.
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

// Count fetches aggregate news counts for a date range. GET /1/count.
// Requires "from_date" and "to_date" in params.
func (c *Client) Count(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCount, params)
}

// CryptoCount fetches aggregate crypto counts. GET /1/crypto/count.
// Requires "from_date" and "to_date" in params.
func (c *Client) CryptoCount(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCryptoCount, params)
}

// MarketCount fetches aggregate market counts. GET /1/market/count.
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

// CountNewsV2 fetches aggregate news counts. GET /2/count/news.
func (c *Client) CountNewsV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCountNewsV2, params)
}

// CountMarketV2 fetches aggregate market counts. GET /2/count/market.
func (c *Client) CountMarketV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCountMarketV2, params)
}

// CountCryptoV2 fetches aggregate crypto counts. GET /2/count/crypto.
func (c *Client) CountCryptoV2(ctx context.Context, params Params) (*Response, error) {
	return c.do(ctx, EndpointCountCryptoV2, params)
}

// WebSocketRegister registers a real-time query. POST /2/websocket/register.
//
// The real-time service is v2 only, so params takes the same filter names as
// NewsV2 (q, q_in_title, country, exclude_country, source_url, content,
// exclude_field, timezone, ...); the date, paging and sorting filters, id and
// url do not apply to a standing query. The new query's registration_id is in
// the response results — pass it to WebSocket.Stream to receive the matching
// articles.
//
// Registering an identical query twice answers HTTP 409; the existing id is in
// the NewsdataAPIError's ResponseBody.
func (c *Client) WebSocketRegister(ctx context.Context, params Params) (*Response, error) {
	// news_type names the feed; it is added after validation, so a rawQuery
	// (which must be the only caller parameter) works too.
	values, err := validateAndEncode(EndpointWebSocketRegister, params)
	if err != nil {
		return nil, err
	}
	values.Set("news_type", wsNewsType)
	return c.send(ctx, EndpointWebSocketRegister, values)
}

// WebSocketFetch lists the account's registered real-time queries.
// GET /2/websocket/fetch.
//
// Results is a JSON array with one entry per query, each carrying its
// registration_id, the filters it was registered with (query), how many
// devices are streaming it now (active_clients) and when one last connected
// (last_used, UTC). Unmarshal Results into your own type — Articles() is for
// the news endpoints.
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

// ScrollAll follows nextPage cursors and returns one merged Response, capped
// at maxResults articles (0 = no cap, follow until exhaustion).
//
// For news endpoints, Results is the concatenation of every page's results.
// For count endpoints (where the final page returns an aggregate object), the
// aggregate is placed in the returned Response as Results and the article
// arrays are concatenated separately (see Articles() / Aggregate()).
//
// endpoint must be one of the Endpoint* constants. Sources is not supported.
func (c *Client) ScrollAll(ctx context.Context, endpoint string, params Params, maxResults int) (*Response, error) {
	if endpoint == EndpointSources || endpoint == EndpointSourcesV2 {
		return nil, &NewsdataValidationError{
			Message: "ScrollAll is not supported for the sources endpoint",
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
		// Count final page: Results is an object → keep as-is in lastResp.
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
		// No array results were accumulated — e.g. count endpoint's aggregate.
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
// endpoint must be one of the Endpoint* constants. Sources is not supported.
func (c *Client) Paginate(
	ctx context.Context,
	endpoint string,
	params Params,
	yield func(*Response, error) bool,
) error {
	if endpoint == EndpointSources || endpoint == EndpointSourcesV2 {
		return &NewsdataValidationError{
			Message: "Paginate is not supported for the sources endpoint",
		}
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
		// On count endpoints the final page returns an object (not an array).
		// Stop after yielding it.
		if resp.Results != nil && len(resp.Results) > 0 && resp.Results[0] == '{' {
			return nil
		}
		if resp.NextPage == "" {
			return nil
		}
		req.Set("page", resp.NextPage)
		if !sleepCtx(ctx, c.paginationDelay) {
			return &NewsdataNetworkError{Err: ctx.Err()}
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
