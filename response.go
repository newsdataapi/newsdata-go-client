package newsdataapi

import (
	"bytes"
	"encoding/json"
	"net/http"
)

// Response is the top-level JSON envelope returned by every endpoint.
//
// `Results` is held as raw JSON because its type varies by endpoint:
//   - news endpoints (v2 news, market, crypto; v1 latest, archive, crypto,
//     market) return an array of articles;
//   - the v2 count endpoints return an array of per-interval counts, each
//     with date_time and count, and the overall count in TotalResults;
//   - the v1 count endpoints return one aggregate object when called without
//     an interval, and an array of per-interval counts with one.
//
// Use the ArticlesV2() / Articles() / Aggregate() helpers to decode it into a
// typed shape. ArticlesV2() decodes the v2 article layout, Articles() the v1
// one; the real-time stream carries v2 articles. An array of per-interval
// counts has no helper: unmarshal Results into your own type.
//
// v2 and v1 spell the envelope's total and cursor differently
// (total_results / next_page vs totalResults / nextPage). UnmarshalJSON
// accepts either, so TotalResults and NextPage are populated whichever
// version answered and callers need not branch on it.
type Response struct {
	Status          string          `json:"status,omitempty"`
	TotalResults    int             `json:"totalResults,omitempty"`
	Results         json.RawMessage `json:"results,omitempty"`
	NextPage        string          `json:"nextPage,omitempty"`
	ResponseHeaders http.Header     `json:"-"`
}

// UnmarshalJSON decodes either the v1 or the v2 envelope spelling. The v2
// keys win when both are present, which the API never does.
func (r *Response) UnmarshalJSON(data []byte) error {
	var raw struct {
		Status         string          `json:"status"`
		TotalResults   *int            `json:"totalResults"`
		TotalResultsV2 *int            `json:"total_results"`
		Results        json.RawMessage `json:"results"`
		NextPage       *string         `json:"nextPage"`
		NextPageV2     *string         `json:"next_page"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	r.Status = raw.Status
	r.Results = raw.Results

	r.TotalResults = 0
	if raw.TotalResults != nil {
		r.TotalResults = *raw.TotalResults
	}
	if raw.TotalResultsV2 != nil {
		r.TotalResults = *raw.TotalResultsV2
	}

	r.NextPage = ""
	if raw.NextPage != nil {
		r.NextPage = *raw.NextPage
	}
	if raw.NextPageV2 != nil {
		r.NextPage = *raw.NextPageV2
	}

	return nil
}

// Articles decodes Results as []Article. Returns nil, nil when Results is
// empty or not an array (e.g. a v1 count called without an interval). A count
// response's per-interval list is not articles: read it through Results, as
// decoding it here yields one zero-valued Article per interval.
func (r *Response) Articles() ([]Article, error) {
	if len(r.Results) == 0 || r.Results[0] != '[' {
		return nil, nil
	}
	var out []Article
	if err := json.Unmarshal(r.Results, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ArticlesV2 decodes Results as []ArticleV2, the article layout of API v2 and
// of the real-time stream. Returns nil, nil when Results is empty or not an
// array (e.g. a v1 count called without an interval). A count response's
// per-interval list is not articles: read it through Results, as decoding it
// here yields one zero-valued ArticleV2 per interval.
//
// Use Articles() instead for the v1 endpoints, whose articles spell the same
// data differently (link, pubDate, article_id).
func (r *Response) ArticlesV2() ([]ArticleV2, error) {
	if len(r.Results) == 0 || r.Results[0] != '[' {
		return nil, nil
	}
	var out []ArticleV2
	if err := json.Unmarshal(r.Results, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Aggregate decodes Results as a map: the shape the v1 count endpoints return
// without an interval, and the shape of the WebSocketRegisterNews and
// WebSocketRegisterMarket responses.
// Returns nil, nil when Results is empty or not a JSON object, as on every v2
// count response; read those through TotalResults and Results.
func (r *Response) Aggregate() (map[string]any, error) {
	if len(r.Results) == 0 || r.Results[0] != '{' {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal(r.Results, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Article is the typed shape of a single news result from API v1. Fields use
// snake_case JSON tags to match the API; AI-enriched fields (ai_*) are set on
// articles where the platform produced them and are otherwise empty.
//
// The API sends a plain notice string in place of a field the plan does not
// include: ai_region and ai_org outside the Corporate plan, ai_summary and
// content on plans without them. A list field then holds that one notice
// (IsPlanNotice recognises it). List fields are StringList, which also accepts
// such a single string; a field the API does not send is nil.
//
// v2 renamed and regrouped these fields; see ArticleV2.
type Article struct {
	ArticleID      string     `json:"article_id"`
	Title          string     `json:"title"`
	Link           string     `json:"link"`
	Description    string     `json:"description,omitempty"`
	Content        string     `json:"content,omitempty"`
	Keywords       StringList `json:"keywords,omitempty"`
	Creator        StringList `json:"creator,omitempty"`
	VideoURL       string     `json:"video_url,omitempty"`
	ImageURL       string     `json:"image_url,omitempty"`
	PubDate        string     `json:"pubDate,omitempty"`
	PubDateTZ      string     `json:"pubDateTZ,omitempty"`
	SourceID       string     `json:"source_id,omitempty"`
	SourcePriority int        `json:"source_priority,omitempty"`
	SourceURL      string     `json:"source_url,omitempty"`
	SourceIcon     string     `json:"source_icon,omitempty"`
	SourceName     string     `json:"source_name,omitempty"`
	Language       string     `json:"language,omitempty"`
	Country        StringList `json:"country,omitempty"`
	Category       StringList `json:"category,omitempty"`
	AITag          StringList `json:"ai_tag,omitempty"`
	AIRegion       StringList `json:"ai_region,omitempty"`
	AIOrg          StringList `json:"ai_org,omitempty"`
	Sentiment      string     `json:"sentiment,omitempty"`
	SentimentStats JSONObject `json:"sentiment_stats,omitempty"`
	DataType       string     `json:"datatype,omitempty"`
	Symbol         StringList `json:"symbol,omitempty"`    // market endpoint
	MarketID       StringList `json:"market_id,omitempty"` // market endpoint
	FetchedAt      string     `json:"fetched_at,omitempty"`
	AISummary      string     `json:"ai_summary,omitempty"`
	Duplicate      bool       `json:"duplicate,omitempty"`
	Coin           StringList `json:"coin,omitempty"` // crypto endpoint
}

// JSONObject is a JSON object decoded into a map. Anything other than an
// object — such as the notice string the API sends in place of a field your
// plan does not include, or null — decodes as nil, so one such field cannot
// fail the whole page.
type JSONObject map[string]any

// UnmarshalJSON decodes a JSON object; any other JSON value decodes as nil.
func (o *JSONObject) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		*o = nil
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil {
		return err
	}
	*o = m
	return nil
}
