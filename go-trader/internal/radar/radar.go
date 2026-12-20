// Package radar ports radar_sidecar/radar_worker.py.
package radar

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultFFURL       = "https://nfs.faireconomy.media/ff_calendar_thisweek.xml"
	DefaultCoinDeskURL = "https://www.coindesk.com/arc/outboundfeeds/rss/"
	UserAgent          = "daytrad-x-radar-sidecar/1.0"
)

var (
	pairs            = []string{"XAUUSDc", "BTCUSDc"}
	statusRank       = map[string]int{"normal": 0, "caution": 1, "pause": 2}
	severityRank     = map[string]int{"none": 0, "low": 1, "medium": 2, "high": 3}
	statusForSev     = map[string]string{"none": "normal", "low": "caution", "medium": "caution", "high": "pause"}
	severityForStat  = map[string]string{"normal": "none", "caution": "medium", "pause": "high"}
	xauKeywords      = []string{"fed", "fomc", "cpi", "nfp", "rate cut", "rate hike", "emergency", "war", "missile", "tariff", "gold"}
	btcKeywords      = []string{"sec", "etf", "hack", "exploit", "liquidation", "binance", "coinbase", "bitcoin"}
	pauseKeywords    = map[string]struct{}{"emergency": {}, "war": {}, "missile": {}, "rate hike": {}, "hack": {}, "exploit": {}, "liquidation": {}}
)

// PairState is one symbol's radar status.
type PairState struct {
	Status   string `json:"status"`
	Severity string `json:"severity"`
	Source   string `json:"source"`
	Headline string `json:"headline"`
	Reason   string `json:"reason"`
}

// Signal is the x_radar_signal.json payload.
type Signal struct {
	UpdatedAt string               `json:"updated_at"`
	ExpiresAt string               `json:"expires_at"`
	FailOpen  bool                 `json:"fail_open"`
	Pairs     map[string]PairState `json:"pairs"`
}

// Engine holds RSS/external maps and writes the signal file.
type Engine struct {
	Root         string
	HTTPClient   *http.Client
	FFURL        string
	CoinDeskURL  string
	Now          func() time.Time
	mu           sync.Mutex
	rssMaps      []map[string]PairState
	externalMaps []map[string]PairState
	feedStatus   map[string]string
	lastSignal   Signal
	webhookSeen  map[string]time.Time
}

func EmptyPair() PairState {
	return PairState{Status: "normal", Severity: "none"}
}

func NewEngine(root string) *Engine {
	e := &Engine{
		Root:        root,
		HTTPClient:  &http.Client{Timeout: 15 * time.Second},
		FFURL:       envOr("X_RADAR_FF_URL", DefaultFFURL),
		CoinDeskURL: envOr("X_RADAR_COINDESK_URL", DefaultCoinDeskURL),
		Now:         func() time.Time { return time.Now().UTC() },
		feedStatus:  map[string]string{"forexfactory": "idle", "coindesk": "idle", "external": "idle"},
		webhookSeen: map[string]time.Time{},
	}
	e.lastSignal = BuildSignal(map[string]PairState{"XAUUSDc": EmptyPair(), "BTCUSDc": EmptyPair()}, e.Now(), TTLSec())
	return e
}

func envOr(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func JournalDir() string {
	return envOr("X_RADAR_JOURNAL_DIR", "/app/journal_cent")
}

func RSSIntervalSec() int {
	return envInt("X_RADAR_RSS_INTERVAL_SEC", 90, 5)
}

func TTLSec() int {
	return envInt("X_RADAR_TTL_SEC", 900, 30)
}

func WebhookCooldownSec() int {
	return envInt("X_RADAR_WEBHOOK_COOLDOWN_SEC", 1800, 0)
}

func envInt(name string, fallback, min int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if n < min {
		return min
	}
	return n
}

func ISOUTC(moment time.Time) string {
	return moment.UTC().Truncate(time.Second).Format("2006-01-02T15:04:05Z")
}

func (e *Engine) SignalPath() string   { return filepath.Join(e.Root, "x_radar_signal.json") }
func (e *Engine) ExternalPath() string { return filepath.Join(e.Root, "x_external_feed.json") }

type xmlNode struct {
	XMLName xml.Name
	Text    string    `xml:",chardata"`
	Nodes   []xmlNode `xml:",any"`
}

func localTag(name xml.Name) string {
	return strings.ToLower(name.Local)
}

func childText(node xmlNode, name string) string {
	wanted := strings.ToLower(name)
	for _, child := range node.Nodes {
		if localTag(child.XMLName) == wanted {
			return strings.TrimSpace(child.Text)
		}
	}
	return ""
}

func walk(node xmlNode, tag string, visit func(xmlNode)) {
	if localTag(node.XMLName) == tag {
		visit(node)
	}
	for _, child := range node.Nodes {
		walk(child, tag, visit)
	}
}

func unmarshalXML(xmlText string, v any) error {
	dec := xml.NewDecoder(strings.NewReader(xmlText))
	dec.CharsetReader = charsetReader
	return dec.Decode(v)
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(strings.TrimSpace(charset)) {
	case "", "utf-8", "utf8", "us-ascii", "ascii":
		return input, nil
	case "iso-8859-1", "iso8859-1", "latin1", "latin-1":
		return decodeSingleByte(input, latin1Rune)
	case "windows-1252", "windows1252", "cp1252", "cp-1252":
		return decodeSingleByte(input, windows1252Rune)
	default:
		return nil, fmt.Errorf("unsupported charset %s", charset)
	}
}

func decodeSingleByte(input io.Reader, mapRune func(byte) rune) (io.Reader, error) {
	raw, err := io.ReadAll(input)
	if err != nil {
		return nil, err
	}
	var buf strings.Builder
	buf.Grow(len(raw))
	for _, b := range raw {
		buf.WriteRune(mapRune(b))
	}
	return strings.NewReader(buf.String()), nil
}

func latin1Rune(b byte) rune {
	return rune(b)
}

func windows1252Rune(b byte) rune {
	if b < 0x80 || b >= 0xA0 {
		return rune(b)
	}
	return windows1252High[b-0x80]
}

// windows1252High maps bytes 0x80-0x9F. Undefined slots keep the raw byte value.
var windows1252High = [32]rune{
	0x20AC, 0x0081, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0x008D, 0x017D, 0x008F,
	0x0090, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0x009D, 0x017E, 0x0178,
}

// ParseForexFactoryXML extracts weekly calendar events.
func ParseForexFactoryXML(xmlText string) ([]map[string]string, error) {
	var root xmlNode
	if err := unmarshalXML(xmlText, &root); err != nil {
		return nil, err
	}
	var events []map[string]string
	walk(root, "event", func(node xmlNode) {
		events = append(events, map[string]string{
			"title":   childText(node, "title"),
			"country": childText(node, "country"),
			"date":    childText(node, "date"),
			"time":    childText(node, "time"),
			"impact":  childText(node, "impact"),
			"source":  "forexfactory",
		})
	})
	return events, nil
}

// ParseCoinDeskRSS extracts RSS items.
func ParseCoinDeskRSS(xmlText string) ([]map[string]string, error) {
	var root xmlNode
	if err := unmarshalXML(xmlText, &root); err != nil {
		return nil, err
	}
	var items []map[string]string
	walk(root, "item", func(node xmlNode) {
		items = append(items, map[string]string{
			"title":       childText(node, "title"),
			"pubDate":     childText(node, "pubDate"),
			"link":        childText(node, "link"),
			"description": childText(node, "description"),
			"source":      "coindesk",
		})
	})
	return items, nil
}

func keywordHits(text string, keywords []string) []string {
	blob := " " + strings.ToLower(text) + " "
	var hits []string
	for _, keyword := range keywords {
		pattern := `(?i)(^|[^a-z0-9])` + regexp.QuoteMeta(strings.ToLower(keyword)) + `([^a-z0-9]|$)`
		re := regexp.MustCompile(pattern)
		if re.FindStringIndex(blob) != nil {
			hits = append(hits, keyword)
		}
	}
	return hits
}

func classifyHits(hits []string) (string, string) {
	if len(hits) == 0 {
		return "normal", "none"
	}
	for _, hit := range hits {
		if _, ok := pauseKeywords[hit]; ok {
			return "pause", "high"
		}
	}
	return "caution", "medium"
}

// ClassifyHeadline maps keyword hits onto XAU/BTC pair states.
func ClassifyHeadline(headline, source string) map[string]PairState {
	result := map[string]PairState{"XAUUSDc": EmptyPair(), "BTCUSDc": EmptyPair()}
	xauHits := keywordHits(headline, xauKeywords)
	btcHits := keywordHits(headline, btcKeywords)
	if len(xauHits) > 0 {
		status, severity := classifyHits(xauHits)
		result["XAUUSDc"] = PairState{Status: status, Severity: severity, Source: source, Headline: headline, Reason: "keywords:" + strings.Join(xauHits, ",")}
	}
	if len(btcHits) > 0 {
		status, severity := classifyHits(btcHits)
		result["BTCUSDc"] = PairState{Status: status, Severity: severity, Source: source, Headline: headline, Reason: "keywords:" + strings.Join(btcHits, ",")}
	}
	return result
}

func stronger(current, candidate PairState) PairState {
	cur := [2]int{statusRank[orDefault(current.Status, "normal")], severityRank[orDefault(current.Severity, "none")]}
	nxt := [2]int{statusRank[orDefault(candidate.Status, "normal")], severityRank[orDefault(candidate.Severity, "none")]}
	if nxt[0] > cur[0] || (nxt[0] == cur[0] && nxt[1] > cur[1]) {
		return candidate
	}
	return current
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// ClassifyFFEvent applies USD high/medium impact rules on top of keywords.
func ClassifyFFEvent(event map[string]string) map[string]PairState {
	title := event["title"]
	country := strings.ToUpper(event["country"])
	impact := strings.ToLower(strings.TrimSpace(event["impact"]))
	source := event["source"]
	if source == "" {
		source = "forexfactory"
	}
	classified := ClassifyHeadline(title, source)
	if country == "USD" && impact == "high" {
		classified["XAUUSDc"] = stronger(classified["XAUUSDc"], PairState{Status: "pause", Severity: "high", Source: "forexfactory", Headline: title, Reason: "high-impact USD event"})
		classified["BTCUSDc"] = stronger(classified["BTCUSDc"], PairState{Status: "caution", Severity: "medium", Source: "forexfactory", Headline: title, Reason: "high-impact USD event"})
	} else if country == "USD" && impact == "medium" {
		classified["XAUUSDc"] = stronger(classified["XAUUSDc"], PairState{Status: "caution", Severity: "medium", Source: "forexfactory", Headline: title, Reason: "medium-impact USD event"})
	}
	return classified
}

// MergePairMaps keeps the stronger status/severity per pair.
func MergePairMaps(maps []map[string]PairState) map[string]PairState {
	merged := map[string]PairState{"XAUUSDc": EmptyPair(), "BTCUSDc": EmptyPair()}
	for _, mapping := range maps {
		for _, pair := range pairs {
			candidate := EmptyPair()
			if mapping != nil {
				if state, ok := mapping[pair]; ok {
					candidate = state
				}
			}
			merged[pair] = stronger(merged[pair], candidate)
		}
	}
	return merged
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// NormalizeExternalItem classifies an ingest/file item.
func NormalizeExternalItem(item map[string]any) map[string]PairState {
	headline := asString(item["headline"])
	if headline == "" {
		headline = asString(item["title"])
	}
	source := asString(item["source"])
	if source == "" {
		source = "x_external"
	}
	classified := ClassifyHeadline(headline, source)
	symbol := strings.ToUpper(strings.ReplaceAll(asString(item["symbol"]), " ", ""))
	status := strings.ToLower(asString(item["status"]))
	severity := strings.ToLower(asString(item["severity"]))
	reason := asString(item["reason"])
	pair := ""
	switch symbol {
	case "XAUUSDC", "XAUUSD", "XAU", "GOLD":
		pair = "XAUUSDc"
	case "BTCUSDC", "BTCUSD", "BTC", "BITCOIN":
		pair = "BTCUSDc"
	}
	if pair != "" {
		if _, ok := statusRank[status]; ok {
			if _, ok := severityRank[severity]; !ok {
				severity = severityForStat[status]
			}
			if reason == "" {
				reason = "external:" + status
			}
			classified[pair] = stronger(classified[pair], PairState{Status: status, Severity: severity, Source: source, Headline: headline, Reason: reason})
		} else if _, ok := severityRank[severity]; ok && severity != "none" {
			status = statusForSev[severity]
			if reason == "" {
				reason = "external:" + severity
			}
			classified[pair] = stronger(classified[pair], PairState{Status: status, Severity: severity, Source: source, Headline: headline, Reason: reason})
		}
	}
	return classified
}

// LoadExternalFeed reads x_external_feed.json. Failures return empty.
func LoadExternalFeed(path string) []map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		log.Printf("external feed unreadable: %v", err)
		return nil
	}
	switch v := payload.(type) {
	case []any:
		return dictItems(v)
	case map[string]any:
		if items, ok := v["items"].([]any); ok {
			return dictItems(items)
		}
		return []map[string]any{v}
	default:
		return nil
	}
}

func dictItems(items []any) []map[string]any {
	var out []map[string]any
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// BuildSignal stamps updated_at/expires_at ISO Z seconds.
func BuildSignal(pairMap map[string]PairState, now time.Time, ttl int) Signal {
	if ttl <= 0 {
		ttl = TTLSec()
	}
	pairsOut := map[string]PairState{}
	for _, pair := range pairs {
		state := EmptyPair()
		if pairMap != nil {
			if got, ok := pairMap[pair]; ok {
				state = got
			}
		}
		pairsOut[pair] = state
	}
	return Signal{
		UpdatedAt: ISOUTC(now),
		ExpiresAt: ISOUTC(now.Add(time.Duration(ttl) * time.Second)),
		FailOpen:  true,
		Pairs:     pairsOut,
	}
}

func asciiJSON(v any, indent bool) ([]byte, error) {
	var raw []byte
	var err error
	if indent {
		raw, err = json.MarshalIndent(v, "", "  ")
	} else {
		raw, err = json.Marshal(v)
	}
	if err != nil {
		return nil, err
	}
	return escapeNonASCII(raw), nil
}

func escapeNonASCII(raw []byte) []byte {
	var buf bytes.Buffer
	for _, r := range string(raw) {
		if r < 128 {
			buf.WriteByte(byte(r))
			continue
		}
		if r <= 0xFFFF {
			fmt.Fprintf(&buf, `\u%04x`, r)
			continue
		}
		// surrogate pair
		r -= 0x10000
			fmt.Fprintf(&buf, `\u%04x\u%04x`, 0xD800+(r>>10), 0xDC00+(r&0x3FF))
	}
	return buf.Bytes()
}

// AtomicWriteJSON writes tmp then rename.
func AtomicWriteJSON(path string, payload any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := asciiJSON(payload, true)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// WebhookSignature returns sha256=HMAC hex digest.
func WebhookSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (e *Engine) fetchURL(url string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	client := e.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return string(raw), nil
}

func (e *Engine) PollRSS() {
	var maps []map[string]PairState
	xmlText, err := e.fetchURL(e.FFURL)
	if err != nil {
		e.mu.Lock()
		e.feedStatus["forexfactory"] = "error"
		e.mu.Unlock()
		log.Printf("ForexFactory RSS failed: %v", err)
	} else {
		events, parseErr := ParseForexFactoryXML(xmlText)
		if parseErr != nil {
			e.mu.Lock()
			e.feedStatus["forexfactory"] = "error"
			e.mu.Unlock()
			log.Printf("ForexFactory RSS failed: %v", parseErr)
		} else {
			for _, event := range events {
				maps = append(maps, ClassifyFFEvent(event))
			}
			e.mu.Lock()
			e.feedStatus["forexfactory"] = "ok"
			e.mu.Unlock()
		}
	}
	xmlText, err = e.fetchURL(e.CoinDeskURL)
	if err != nil {
		e.mu.Lock()
		e.feedStatus["coindesk"] = "error"
		e.mu.Unlock()
		log.Printf("CoinDesk RSS failed: %v", err)
	} else {
		items, parseErr := ParseCoinDeskRSS(xmlText)
		if parseErr != nil {
			e.mu.Lock()
			e.feedStatus["coindesk"] = "error"
			e.mu.Unlock()
			log.Printf("CoinDesk RSS failed: %v", parseErr)
		} else {
			for _, item := range items {
				headline := strings.TrimSpace(strings.Join(filterNonEmpty(item["title"], item["description"]), " "))
				maps = append(maps, ClassifyHeadline(headline, "coindesk"))
			}
			e.mu.Lock()
			e.feedStatus["coindesk"] = "ok"
			e.mu.Unlock()
		}
	}
	e.mu.Lock()
	e.rssMaps = maps
	e.mu.Unlock()
}

func filterNonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (e *Engine) LoadExternalFile() {
	items := LoadExternalFeed(e.ExternalPath())
	var maps []map[string]PairState
	for _, item := range items {
		maps = append(maps, NormalizeExternalItem(item))
	}
	e.mu.Lock()
	e.externalMaps = maps
	if len(items) > 0 || fileExists(e.ExternalPath()) {
		e.feedStatus["external"] = "ok"
	} else {
		e.feedStatus["external"] = "idle"
	}
	e.mu.Unlock()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (e *Engine) IngestItems(items []map[string]any) int {
	var maps []map[string]PairState
	for _, item := range items {
		maps = append(maps, NormalizeExternalItem(item))
	}
	e.mu.Lock()
	e.externalMaps = append(e.externalMaps, maps...)
	e.feedStatus["external"] = "ok"
	e.mu.Unlock()
	e.RecomputeAndWrite()
	return len(maps)
}

func (e *Engine) currentPairs() map[string]PairState {
	e.mu.Lock()
	defer e.mu.Unlock()
	maps := append([]map[string]PairState{}, e.rssMaps...)
	maps = append(maps, e.externalMaps...)
	return MergePairMaps(maps)
}

func (e *Engine) RecomputeAndWrite() Signal {
	pairsNow := e.currentPairs()
	now := time.Now().UTC()
	if e.Now != nil {
		now = e.Now()
	}
	signal := BuildSignal(pairsNow, now, TTLSec())
	if err := AtomicWriteJSON(e.SignalPath(), signal); err != nil {
		log.Printf("signal write failed: %v", err)
	}
	e.mu.Lock()
	e.lastSignal = signal
	e.mu.Unlock()
	e.maybeWebhook(signal)
	return signal
}

func (e *Engine) maybeWebhook(signal Signal) {
	url := strings.TrimSpace(os.Getenv("X_RADAR_WEBHOOK_URL"))
	if url == "" {
		return
	}
	now := time.Now()
	cooldown := time.Duration(WebhookCooldownSec()) * time.Second
	for pair, state := range signal.Pairs {
		if state.Status != "caution" && state.Status != "pause" || state.Headline == "" {
			continue
		}
		e.mu.Lock()
		last, seen := e.webhookSeen[state.Headline]
		e.mu.Unlock()
		if seen && now.Sub(last) < cooldown {
			continue
		}
		payload := map[string]any{
			"pair":       pair,
			"status":     state.Status,
			"severity":   state.Severity,
			"headline":   state.Headline,
			"source":     state.Source,
			"reason":     state.Reason,
			"updated_at": signal.UpdatedAt,
		}
		body, err := asciiJSON(payload, false)
		if err != nil {
			continue
		}
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", UserAgent)
		secret := os.Getenv("X_RADAR_WEBHOOK_SECRET")
		if secret != "" {
			req.Header.Set("X-Webhook-Signature", WebhookSignature(secret, body))
			req.Header.Set("Authorization", "Bearer "+secret)
		}
		client := e.HTTPClient
		if client == nil {
			client = http.DefaultClient
		}
		resp, err := client.Do(req)
		if err != nil {
			log.Printf("webhook POST failed: %v", err)
			continue
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		e.mu.Lock()
		e.webhookSeen[state.Headline] = now
		e.mu.Unlock()
	}
}

func (e *Engine) Health() map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	feeds := map[string]string{}
	for k, v := range e.feedStatus {
		feeds[k] = v
	}
	return map[string]any{
		"status":     "ok",
		"service":    "x_radar_sidecar",
		"updated_at": e.lastSignal.UpdatedAt,
		"feeds":      feeds,
	}
}

func (e *Engine) Cycle() Signal {
	e.PollRSS()
	e.LoadExternalFile()
	return e.RecomputeAndWrite()
}

// Handler serves /health and POST /ingest.
type Handler struct {
	Engine *Engine
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/health":
		writeJSON(w, 200, h.Engine.Health())
	case r.Method == http.MethodPost && r.URL.Path == "/ingest":
		h.ingest(w, r)
	default:
		writeJSON(w, 404, map[string]any{"status": "error", "reason": "not_found"})
	}
}

func (h Handler) ingest(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, 400, map[string]any{"status": "error", "reason": "invalid_json"})
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	var payload any
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeJSON(w, 400, map[string]any{"status": "error", "reason": "invalid_json"})
		return
	}
	var items []map[string]any
	switch v := payload.(type) {
	case map[string]any:
		if list, ok := v["items"].([]any); ok {
			items = dictItems(list)
		} else {
			items = []map[string]any{v}
		}
	case []any:
		items = dictItems(v)
	}
	count := h.Engine.IngestItems(items)
	writeJSON(w, 200, map[string]any{"status": "ok", "ingested": count})
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	raw, _ := asciiJSON(payload, false)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
	w.WriteHeader(code)
	w.Write(raw)
}

// StartHTTP starts the sidecar HTTP server.
func StartHTTP(engine *Engine, host string, port int) (*http.Server, error) {
	srv := &http.Server{
		Addr:    fmt.Sprintf("%s:%d", host, port),
		Handler: Handler{Engine: engine},
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return nil, err
	}
	go srv.Serve(ln)
	return srv, nil
}
