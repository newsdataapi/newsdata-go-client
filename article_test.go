package newsdataapi

import (
	"encoding/json"
	"fmt"
	"testing"
)

// On plans without the AI add-ons the API sends a plain notice string in
// place of ai_tag, ai_region, ai_org (normally lists) and sentiment_stats
// (normally an object). One such field must not fail the whole page.

const planNotice = "ONLY AVAILABLE IN PROFESSIONAL AND CORPORATE PLANS"

func v1Response(results string) *Response {
	return &Response{Status: "success", Results: json.RawMessage(results)}
}

func TestPlanGatedFieldsSentAsStringsStillDecodeEveryArticle(t *testing.T) {
	gated := `{"article_id":"%s","title":"t","ai_tag":"` + planNotice + `","ai_region":"` + planNotice +
		`","ai_org":"` + planNotice + `","sentiment_stats":"` + planNotice + `"}`
	resp := v1Response(`[` + fmt.Sprintf(gated, "a1") + `,` + fmt.Sprintf(gated, "a2") + `]`)

	articles, err := resp.Articles()
	if err != nil {
		t.Fatalf("Articles returned %v", err)
	}
	if len(articles) != 2 {
		t.Fatalf("decoded %d articles, want 2", len(articles))
	}
	a := articles[0]
	for name, list := range map[string][]string{"AITag": a.AITag, "AIRegion": a.AIRegion, "AIOrg": a.AIOrg} {
		if len(list) != 1 || list[0] != planNotice {
			t.Errorf("%s = %v, want the one notice", name, list)
		}
	}
	if a.SentimentStats != nil {
		t.Errorf("SentimentStats = %v, want nil for a notice string", a.SentimentStats)
	}
}

func TestTheNormalShapesStillDecode(t *testing.T) {
	resp := v1Response(`[{"article_id":"a1","ai_tag":["politics","economy"],` +
		`"sentiment_stats":{"positive":0.2,"neutral":0.7,"negative":0.1}}]`)

	articles, err := resp.Articles()
	if err != nil {
		t.Fatal(err)
	}
	a := articles[0]
	if len(a.AITag) != 2 || a.AITag[1] != "economy" {
		t.Errorf("AITag = %v", a.AITag)
	}
	if v, ok := a.SentimentStats["neutral"].(float64); !ok || v != 0.7 {
		t.Errorf("SentimentStats = %v", a.SentimentStats)
	}
}

func TestOtherListFieldsAcceptAPlainStringToo(t *testing.T) {
	resp := v1Response(`[{"article_id":"a1","keywords":"election","creator":"Jane Doe",` +
		`"country":"india","category":"politics","symbol":"AAPL","market_id":"m1"}]`)

	articles, err := resp.Articles()
	if err != nil {
		t.Fatalf("Articles returned %v", err)
	}
	a := articles[0]
	for name, list := range map[string][]string{
		"Keywords": a.Keywords, "Creator": a.Creator, "Country": a.Country,
		"Category": a.Category, "Symbol": a.Symbol, "MarketID": a.MarketID,
	} {
		if len(list) != 1 {
			t.Errorf("%s = %v, want one item", name, list)
		}
	}
}

func TestAbsentAndNullListFieldsStayNil(t *testing.T) {
	articles, err := v1Response(`[{"article_id":"a1","keywords":null}]`).Articles()
	if err != nil {
		t.Fatal(err)
	}
	if articles[0].Keywords != nil || articles[0].AITag != nil {
		t.Errorf("Keywords = %v, AITag = %v; want nil", articles[0].Keywords, articles[0].AITag)
	}
}

func TestFetchedAtSummaryDuplicateAndCoinAreKept(t *testing.T) {
	resp := v1Response(`[{"article_id":"a1","fetched_at":"2026-11-29 10:15:00",` +
		`"ai_summary":"A short summary.","duplicate":true,"coin":["btc","eth"]}]`)

	articles, err := resp.Articles()
	if err != nil {
		t.Fatalf("Articles returned %v", err)
	}
	a := articles[0]
	if a.FetchedAt != "2026-11-29 10:15:00" {
		t.Errorf("FetchedAt = %q", a.FetchedAt)
	}
	if a.AISummary != "A short summary." {
		t.Errorf("AISummary = %q", a.AISummary)
	}
	if !a.Duplicate {
		t.Error("Duplicate = false, want true")
	}
	if len(a.Coin) != 2 || a.Coin[0] != "btc" || a.Coin[1] != "eth" {
		t.Errorf("Coin = %v", a.Coin)
	}
}

func TestTheAddedFieldsFollowTheRulesOfTheOthers(t *testing.T) {
	articles, err := v1Response(`[{"article_id":"a1"},{"article_id":"a2","coin":"btc"}]`).Articles()
	if err != nil {
		t.Fatal(err)
	}
	absent := articles[0]
	if absent.FetchedAt != "" || absent.AISummary != "" || absent.Duplicate || absent.Coin != nil {
		t.Errorf("absent fields = %q %q %v %v; want zero values", absent.FetchedAt, absent.AISummary, absent.Duplicate, absent.Coin)
	}
	if len(articles[1].Coin) != 1 || articles[1].Coin[0] != "btc" {
		t.Errorf("Coin = %v, want the one coin", articles[1].Coin)
	}
}
