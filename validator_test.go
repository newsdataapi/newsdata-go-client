package newsdataapi

import (
	"errors"
	"math"
	"testing"
)

func TestArraysAreCommaJoined(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"country": []string{"us", "gb"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("country") != "us,gb" {
		t.Errorf("country = %q, want %q", got.Get("country"), "us,gb")
	}
}

func TestBooleansAreCoercedToFlag(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"full_content": true, "image": false})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("full_content") != "1" || got.Get("image") != "0" {
		t.Errorf("got %v", got)
	}
}

func TestValueTypesDependOnParameter(t *testing.T) {
	on, score := true, 0.5
	for _, tc := range []struct {
		name  string
		value any
		want  string // "" means a validation error is expected
	}{
		{"content", &on, "1"},
		{"content", 1.0, ""},
		{"size", "10", "10"},
		{"size", 10.0, ""}, // what encoding/json yields for 10
		{"sentiment_score", &score, "0.5"},
		{"sentiment_score", true, ""},
		{"q", []any{"a", "b"}, "a,b"},
		{"q", true, ""},
	} {
		params := Params{tc.name: tc.value}
		if tc.name == "sentiment_score" {
			params["sentiment"] = "positive"
		}
		got, err := validateAndEncode("news_v2", params)
		if tc.want == "" {
			var ve *NewsdataValidationError
			if !errors.As(err, &ve) || ve.Param != tc.name {
				t.Errorf("%s = %#v: got %v, want a validation error", tc.name, tc.value, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s = %#v: unexpected error %v", tc.name, tc.value, err)
		} else if got.Get(tc.name) != tc.want {
			t.Errorf("%s = %#v: got %q, want %q", tc.name, tc.value, got.Get(tc.name), tc.want)
		}
	}
}

func TestKeysAreLowercased(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"qInTitle": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("qintitle") != "hi" {
		t.Errorf("got %v", got)
	}
}

func TestNilValuesAreDropped(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"q": "x", "country": nil})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "x" {
		t.Errorf("q missing: %v", got)
	}
	if _, present := got["country"]; present {
		t.Errorf("country should have been dropped: %v", got)
	}
}

func TestSizeUpperBoundRejected(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"size": sizeMax + 1})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) || ve.Param != "size" {
		t.Errorf("expected NewsdataValidationError for size, got %v", err)
	}
}

func TestSizeWithinBoundsAccepted(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"size": 50})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("size") != "50" {
		t.Errorf("got %v", got)
	}
}

func TestMutuallyExclusiveRejected(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"q": "a", "qInTitle": "b"})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Errorf("expected NewsdataValidationError, got %v", err)
	}
}

func TestUnknownParameterRejected(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"nope": "x"})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) || ve.Param != "nope" {
		t.Errorf("expected validation error for 'nope', got %v", err)
	}
}

func TestCryptoRejectsCountry(t *testing.T) {
	_, err := validateAndEncode("crypto", Params{"country": "us"})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Errorf("expected NewsdataValidationError, got %v", err)
	}
}

func TestSentimentScoreRequiresSentiment(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"sentiment_score": 0.5})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) || ve.Param != "sentiment_score" {
		t.Errorf("expected validation error for sentiment_score, got %v", err)
	}
}

func TestSentimentScoreRejectsNonFiniteValues(t *testing.T) {
	inf := math.Inf(1)
	for _, value := range []any{
		math.NaN(), math.Inf(1), math.Inf(-1), float32(math.NaN()), &inf,
		"NaN", "Inf", "-Infinity",
	} {
		_, err := validateAndEncode("news_v2", Params{
			"sentiment":       "positive",
			"sentiment_score": value,
		})
		var ve *NewsdataValidationError
		if !errors.As(err, &ve) || ve.Param != "sentiment_score" {
			t.Errorf("sentiment_score = %#v: got %v, want a validation error", value, err)
		}
	}
}

func TestSentimentScoreStringMustBeAPlainDecimal(t *testing.T) {
	for _, value := range []string{"0x1p-2", "0X1P0", "0x1_0p0", " 0.5", "1.5f", "1,5", ""} {
		_, err := validateAndEncode("news_v2", Params{
			"sentiment":       "positive",
			"sentiment_score": value,
		})
		var ve *NewsdataValidationError
		if !errors.As(err, &ve) || ve.Param != "sentiment_score" {
			t.Errorf("sentiment_score = %q: got %v, want a validation error", value, err)
		}
	}
	for _, value := range []string{"0.5", ".5", "-1", "5e-1", "1."} {
		got, err := validateAndEncode("news_v2", Params{
			"sentiment":       "positive",
			"sentiment_score": value,
		})
		if err != nil || got.Get("sentiment_score") != value {
			t.Errorf("sentiment_score = %q: got %v, %v; want it sent as is", value, got, err)
		}
	}
}

// The type error lists what a plain filter actually accepts.
func TestStringParamTypeErrorNamesAcceptedTypes(t *testing.T) {
	_, err := validateAndEncode("news_v2", Params{"q": true})
	var ve *NewsdataValidationError
	want := "q must be a string, []string, []any of strings, int, int64 or float64"
	if !errors.As(err, &ve) || ve.Message != want {
		t.Errorf("got %v, want message %q", err, want)
	}
}

func TestSentimentScoreWithSentimentAccepted(t *testing.T) {
	got, err := validateAndEncode("latest", Params{
		"sentiment":       "positive",
		"sentiment_score": 0.5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("sentiment") != "positive" || got.Get("sentiment_score") != "0.5" {
		t.Errorf("got %v", got)
	}
}

func TestCountRequiresDateRange(t *testing.T) {
	_, err := validateAndEncode("count", Params{"q": "x"})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Errorf("expected validation error, got %v", err)
	}
}

func TestCountWithDatesAccepted(t *testing.T) {
	got, err := validateAndEncode("count", Params{
		"from_date": "2024-01-01",
		"to_date":   "2024-01-02",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("from_date") != "2024-01-01" || got.Get("to_date") != "2024-01-02" {
		t.Errorf("got %v", got)
	}
}

func TestCountRawQueryMustCarryBothDates(t *testing.T) {
	for _, tc := range []struct{ endpoint, raw, missing string }{
		{"count", "q=x&from_date=2024-01-01", "to_date"},
		{"crypto_count", "coin=btc", "from_date"},
	} {
		_, err := validateAndEncode(tc.endpoint, Params{"rawQuery": tc.raw})
		var ve *NewsdataValidationError
		if !errors.As(err, &ve) || ve.Param != tc.missing {
			t.Errorf("%s %q: got %v, want a validation error for %s", tc.endpoint, tc.raw, err, tc.missing)
		}
	}
}

func TestCountRawQueryWithBothDatesAccepted(t *testing.T) {
	got, err := validateAndEncode("market_count", Params{"rawQuery": "q=x&from_date=2024-01-01&to_date=2024-01-02"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "x" || got.Get("from_date") != "2024-01-01" || got.Get("to_date") != "2024-01-02" {
		t.Errorf("got %v", got)
	}
}

func TestRawQueryParsed(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"rawQuery": "q=foo&country=us"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "foo" || got.Get("country") != "us" {
		t.Errorf("got %v", got)
	}
}

func TestRawQueryRejectsOtherParams(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"rawQuery": "q=foo", "country": "us"})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Errorf("expected validation error, got %v", err)
	}
}

func TestRawQueryRejectsUnknownKey(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"rawQuery": "bogus=1"})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Errorf("expected validation error, got %v", err)
	}
}

func TestRawQueryIgnoresEmbeddedAPIKey(t *testing.T) {
	got, err := validateAndEncode("latest", Params{"rawQuery": "apikey=secret&q=foo"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "foo" {
		t.Errorf("q missing: %v", got)
	}
	if got.Get("apikey") != "" {
		t.Errorf("apikey should be stripped: %v", got)
	}
}

func TestRawQueryAcceptsFullURL(t *testing.T) {
	got, err := validateAndEncode("latest", Params{
		"rawQuery": "https://newsdata.io/api/1/latest?q=foo&language=en",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("q") != "foo" || got.Get("language") != "en" {
		t.Errorf("got %v", got)
	}
}

func TestValidationErrorExposesParamName(t *testing.T) {
	_, err := validateAndEncode("latest", Params{"size": 999})
	var ve *NewsdataValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("expected NewsdataValidationError, got %v", err)
	}
	if ve.Param != "size" {
		t.Errorf("param = %q, want size", ve.Param)
	}
}
