package mt5client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestReadOnlyGETBarsQuoteStatus(t *testing.T) {
	var posts atomic.Int32
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		if r.Method != http.MethodGet {
			posts.Add(1)
			http.Error(w, "POST forbidden", 405)
			return
		}
		switch r.URL.Path {
		case "/api/mt5/bars":
			if r.URL.Query().Get("symbol") != "XAUUSDc" || r.URL.Query().Get("timeframe") != "M15" {
				t.Errorf("query %s", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"symbol": "XAUUSD",
				"bars": []map[string]any{
					{"timestamp": 1797809400, "open": 1.0, "high": 2.0, "low": 0.5, "close": 1.5, "volume": 10},
				},
			})
		case "/api/mt5/quotes":
			_ = json.NewEncoder(w).Encode(map[string]any{"symbol": "XAUUSD", "bid": 1.1, "ask": 1.2, "spread": 0.1, "age_sec": 0.4})
		case "/api/mt5/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ONLINE", "connected": true})
		case "/api/mt5/account":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"balance": 1000.0, "equity": 990.0, "connected": true,
				"open_positions": []map[string]any{{"ticket": 1, "symbol": "XAUUSDc", "type": "BUY"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New(srv.URL)
	bars, payload, err := client.Bars("XAUUSDc", "M15")
	if err != nil {
		t.Fatal(err)
	}
	if len(bars) != 1 || bars[0].Close != 1.5 {
		t.Fatalf("bars %+v", bars)
	}
	if payload["symbol"] != "XAUUSD" {
		t.Fatalf("payload %+v", payload)
	}
	switch ts := bars[0].Timestamp.(type) {
	case float64:
		if ts != 1797809400 {
			t.Fatalf("timestamp %v", ts)
		}
	default:
		t.Fatalf("timestamp type %T", bars[0].Timestamp)
	}

	quote, err := client.Quote("XAUUSDc")
	if err != nil {
		t.Fatal(err)
	}
	if quote.Bid == nil || *quote.Bid != 1.1 {
		t.Fatalf("quote %+v", quote)
	}
	status, err := client.Status()
	if err != nil {
		t.Fatal(err)
	}
	if status["status"] != "ONLINE" {
		t.Fatalf("status %+v", status)
	}
	acc, err := client.Account()
	if err != nil {
		t.Fatal(err)
	}
	if acc.Equity != 990 || len(acc.OpenPositions) != 1 {
		t.Fatalf("account %+v", acc)
	}
	if posts.Load() != 0 {
		t.Fatal("client issued a non-GET request")
	}
	for _, m := range methods {
		if m[:3] != "GET" {
			t.Fatalf("non-GET %s", m)
		}
	}
}

func TestTimeoutDefaultIsThreeSeconds(t *testing.T) {
	c := New("http://example.invalid")
	if c.HTTPClient.Timeout.Seconds() != 3 {
		t.Fatalf("timeout %s", c.HTTPClient.Timeout)
	}
}
