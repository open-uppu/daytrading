package radar

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const ffXML = `<?xml version="1.0" encoding="utf-8"?>
<weeklyevents>
  <event>
    <title>CPI m/m</title>
    <country>USD</country>
    <date>12-21-2026</date>
    <time>8:30am</time>
    <impact>High</impact>
  </event>
  <event>
    <title>Retail Sales</title>
    <country>EUR</country>
    <date>12-21-2026</date>
    <time>4:00am</time>
    <impact>Low</impact>
  </event>
</weeklyevents>
`

const coindeskXML = `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0">
  <channel>
    <item>
      <title>Bitcoin ETF inflow jumps after SEC comment</title>
      <pubDate>Mon, 21 Dec 2026 01:00:00 GMT</pubDate>
      <link>https://www.coindesk.com/example</link>
      <description>Coinbase and Binance volumes rise</description>
    </item>
  </channel>
</rss>
`

func TestParseForexFactoryAndCoinDesk(t *testing.T) {
	events, err := ParseForexFactoryXML(ffXML)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0]["title"] != "CPI m/m" || events[0]["country"] != "USD" || events[0]["impact"] != "High" {
		t.Fatalf("events %+v", events)
	}
	items, err := ParseCoinDeskRSS(coindeskXML)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0]["title"] == "" || items[0]["link"] == "" {
		t.Fatalf("items %+v", items)
	}
}

func TestParseWindows1252DeclaredForexFactoryXML(t *testing.T) {
	// Byte 0x96 is an en-dash in windows-1252; the declaration is what Go rejected.
	xml1252 := "<?xml version=\"1.0\" encoding=\"windows-1252\"?>\n" +
		"<weeklyevents>\n" +
		"  <event>\n" +
		"    <title>CPI m/m " + string([]byte{0x96}) + " USD</title>\n" +
		"    <country>USD</country>\n" +
		"    <date>12-21-2026</date>\n" +
		"    <time>8:30am</time>\n" +
		"    <impact>High</impact>\n" +
		"  </event>\n" +
		"</weeklyevents>\n"
	events, err := ParseForexFactoryXML(xml1252)
	if err != nil {
		t.Fatalf("windows-1252 FF XML should parse: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("events %+v", events)
	}
	if events[0]["country"] != "USD" || events[0]["impact"] != "High" {
		t.Fatalf("event %+v", events[0])
	}
	if !strings.Contains(events[0]["title"], "CPI m/m") || !strings.Contains(events[0]["title"], "USD") {
		t.Fatalf("title %q", events[0]["title"])
	}
	if !strings.Contains(events[0]["title"], "–") {
		t.Fatalf("windows-1252 en-dash not decoded: %q", events[0]["title"])
	}

	rss1252 := "<?xml version=\"1.0\" encoding=\"iso-8859-1\"?>\n" +
		"<rss version=\"2.0\"><channel><item>" +
		"<title>Bitcoin ETF</title><pubDate>Mon, 21 Dec 2026 01:00:00 GMT</pubDate>" +
		"<link>https://www.coindesk.com/example</link><description>ok</description>" +
		"</item></channel></rss>"
	items, err := ParseCoinDeskRSS(rss1252)
	if err != nil {
		t.Fatalf("iso-8859-1 CoinDesk RSS should parse: %v", err)
	}
	if len(items) != 1 || items[0]["title"] != "Bitcoin ETF" {
		t.Fatalf("items %+v", items)
	}
}

func TestKeywordClassificationAndFFRules(t *testing.T) {
	gold := ClassifyHeadline("Fed emergency rate hike after missile attack", "test")
	if gold["XAUUSDc"].Status != "pause" || gold["XAUUSDc"].Severity != "high" {
		t.Fatalf("gold %+v", gold["XAUUSDc"])
	}
	btc := ClassifyHeadline("Exchange hack triggers Bitcoin liquidation", "test")
	if btc["BTCUSDc"].Status != "pause" {
		t.Fatalf("btc %+v", btc["BTCUSDc"])
	}
	calm := ClassifyHeadline("Local weather is mild today", "test")
	if calm["XAUUSDc"].Status != "normal" || calm["BTCUSDc"].Status != "normal" {
		t.Fatalf("calm %+v", calm)
	}
	ff := ClassifyFFEvent(map[string]string{"title": "CPI m/m", "country": "USD", "impact": "High", "source": "forexfactory"})
	if ff["XAUUSDc"].Status != "pause" {
		t.Fatalf("ff %+v", ff)
	}
	medium := ClassifyFFEvent(map[string]string{"title": "Retail Sales", "country": "USD", "impact": "Medium", "source": "forexfactory"})
	if medium["XAUUSDc"].Status != "caution" {
		t.Fatalf("medium %+v", medium)
	}
	// word boundary: "second" must not hit "sec"
	sec := ClassifyHeadline("the second print is due", "test")
	if sec["BTCUSDc"].Status != "normal" {
		t.Fatalf("sec boundary %+v", sec["BTCUSDc"])
	}
}

func TestBuildSignalISOAndTTL(t *testing.T) {
	now := time.Date(2026, 12, 21, 1, 2, 3, 456000000, time.UTC)
	sig := BuildSignal(nil, now, 900)
	if sig.UpdatedAt != "2026-12-21T01:02:03Z" {
		t.Fatalf("updated_at %s", sig.UpdatedAt)
	}
	if sig.ExpiresAt != "2026-12-21T01:17:03Z" {
		t.Fatalf("expires_at %s", sig.ExpiresAt)
	}
	if !sig.FailOpen {
		t.Fatal("fail_open")
	}
}

func TestAtomicWriteAndExternalFeed(t *testing.T) {
	dir := t.TempDir()
	engine := NewEngine(dir)
	feed := map[string]any{
		"items": []any{
			map[string]any{"symbol": "BTCUSDc", "headline": "Binance wallet exploit", "source": "grok-bot", "status": "pause", "severity": "high", "reason": "external x"},
		},
	}
	raw, _ := json.Marshal(feed)
	if err := os.WriteFile(engine.ExternalPath(), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	engine.rssMaps = []map[string]PairState{
		ClassifyFFEvent(map[string]string{"title": "CPI m/m", "country": "USD", "impact": "High", "source": "forexfactory"}),
	}
	engine.LoadExternalFile()
	signal := engine.RecomputeAndWrite()
	if !signal.FailOpen || signal.Pairs["XAUUSDc"].Status != "pause" || signal.Pairs["BTCUSDc"].Status != "pause" {
		t.Fatalf("signal %+v", signal)
	}
	written, err := os.ReadFile(engine.SignalPath())
	if err != nil {
		t.Fatal(err)
	}
	var parsed Signal
	if err := json.Unmarshal(written, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Pairs["BTCUSDc"].Headline != "Binance wallet exploit" {
		t.Fatalf("written %+v", parsed)
	}
}

func TestHTTPHealthAndIngest(t *testing.T) {
	dir := t.TempDir()
	engine := NewEngine(dir)
	srv := httptest.NewServer(Handler{Engine: engine})
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var health map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	if health["status"] != "ok" || health["service"] != "x_radar_sidecar" {
		t.Fatalf("health %+v", health)
	}

	body := []byte(`{"items":[{"symbol":"XAU","headline":"Gold tariff shock","source":"x","status":"caution"}]}`)
	ing, err := http.Post(srv.URL+"/ingest", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer ing.Body.Close()
	var ingested map[string]any
	if err := json.NewDecoder(ing.Body).Decode(&ingested); err != nil {
		t.Fatal(err)
	}
	if ingested["status"] != "ok" || ingested["ingested"].(float64) != 1 {
		t.Fatalf("ingested %+v", ingested)
	}

	bad, err := http.Post(srv.URL+"/ingest", "application/json", bytes.NewReader([]byte("{nope")))
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Body.Close()
	if bad.StatusCode != 400 {
		t.Fatalf("invalid json status %d", bad.StatusCode)
	}

	missing, err := http.Get(srv.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	defer missing.Body.Close()
	if missing.StatusCode != 404 {
		t.Fatalf("404 status %d", missing.StatusCode)
	}
}

func TestWebhookHMACAndCooldown(t *testing.T) {
	var calls atomic.Int32
	var lastBody []byte
	var lastSig, lastAuth string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		lastBody, _ = io.ReadAll(r.Body)
		lastSig = r.Header.Get("X-Webhook-Signature")
		lastAuth = r.Header.Get("Authorization")
		w.Write([]byte("ok"))
	}))
	defer hook.Close()

	t.Setenv("X_RADAR_WEBHOOK_URL", hook.URL)
	t.Setenv("X_RADAR_WEBHOOK_SECRET", "radar-secret")
	t.Setenv("X_RADAR_WEBHOOK_COOLDOWN_SEC", "1800")

	engine := NewEngine(t.TempDir())
	engine.HTTPClient = hook.Client()
	engine.IngestItems([]map[string]any{
		{"symbol": "XAUUSDc", "headline": "FOMC emergency gold halt", "source": "x", "status": "pause", "severity": "high"},
	})
	if calls.Load() != 1 {
		t.Fatalf("calls %d", calls.Load())
	}
	want := WebhookSignature("radar-secret", lastBody)
	if lastSig != want {
		t.Fatalf("sig %s != %s", lastSig, want)
	}
	if lastAuth != "Bearer radar-secret" {
		t.Fatalf("auth %s", lastAuth)
	}
	engine.IngestItems([]map[string]any{
		{"symbol": "XAUUSDc", "headline": "FOMC emergency gold halt", "source": "x", "status": "pause", "severity": "high"},
	})
	if calls.Load() != 1 {
		t.Fatalf("cooldown failed, calls %d", calls.Load())
	}
}

func TestCycleUsesHTTPTestFeeds(t *testing.T) {
	ff := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("FF method %s", r.Method)
		}
		w.Write([]byte(ffXML))
	}))
	defer ff.Close()
	cd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(coindeskXML))
	}))
	defer cd.Close()

	engine := NewEngine(t.TempDir())
	engine.FFURL = ff.URL
	engine.CoinDeskURL = cd.URL
	engine.HTTPClient = ff.Client()
	signal := engine.Cycle()
	if signal.Pairs["XAUUSDc"].Status != "pause" {
		t.Fatalf("xau %+v", signal.Pairs["XAUUSDc"])
	}
	if signal.Pairs["BTCUSDc"].Status == "normal" {
		t.Fatalf("btc should pick up ETF/SEC/bitcoin keywords: %+v", signal.Pairs["BTCUSDc"])
	}
	if _, err := os.Stat(filepath.Join(engine.Root, "x_radar_signal.json")); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeExternalSeverityOnly(t *testing.T) {
	got := NormalizeExternalItem(map[string]any{"symbol": "GOLD", "headline": "desk note", "severity": "high"})
	if got["XAUUSDc"].Status != "pause" {
		t.Fatalf("%+v", got["XAUUSDc"])
	}
}

func TestFetchURLRejectsNon2xxHTML(t *testing.T) {
	html429 := `<!DOCTYPE html><html><head><meta charset="utf-8"><title>429</title></head><body>rate limited</body></html>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(html429))
	}))
	defer srv.Close()

	engine := NewEngine(t.TempDir())
	engine.HTTPClient = srv.Client()
	body, err := engine.fetchURL(srv.URL)
	if err == nil {
		t.Fatalf("expected error for 429, got body %q", body)
	}
	if body != "" {
		t.Fatalf("non-2xx body should not be returned for XML parse: %q", body)
	}

	engine.FFURL = srv.URL
	engine.CoinDeskURL = srv.URL
	engine.PollRSS()
	if engine.feedStatus["forexfactory"] != "error" || engine.feedStatus["coindesk"] != "error" {
		t.Fatalf("429 feeds should be error, got %+v", engine.feedStatus)
	}
}
