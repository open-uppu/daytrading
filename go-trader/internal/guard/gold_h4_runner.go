package guard

import (
	"encoding/csv"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"daytrad/go-trader/internal/mt5client"
)

const (
	MagicGoldH4SystemB    int64 = 889401
	MagicGoldH4TSIImpulse int64 = 889402
	MagicGoldH4DonchianH1 int64 = 889403

	goldH4MinSL      = 2.0
	goldH4SLATRMult  = 1.5
	goldH4RunnerTPR  = 6.0
	goldH4Stage1R    = 0.8
	goldH4Stage2R    = 1.3
	goldH4Stage1Frac = 0.40
	goldH4Stage2Frac = 0.30
	goldH4BELockR    = 0.05

	ReasonGoldH4TP1    = "GOLD_H4_DMTF_TP1"
	ReasonGoldH4TP2    = "GOLD_H4_DMTF_TP2"
	ReasonGoldH4BE     = "GOLD_H4_DMTF_BE"
	ReasonGoldH4Trail  = "GOLD_H4_DMTF_TRAIL"
	ReasonGoldH4Runner = "GOLD_H4_DMTF_RUNNER_TP"
	ReasonGoldH4SL     = "GOLD_H4_DMTF_SL"
)

func IsGoldH4RunnerMagic(magic int64) bool {
	return magic == MagicGoldH4SystemB || magic == MagicGoldH4TSIImpulse
}

func IsGoldH4Magic(magic int64) bool {
	return IsGoldH4RunnerMagic(magic) || magic == MagicGoldH4DonchianH1
}

type goldH4Bar struct {
	Time                           time.Time
	Open, High, Low, Close, Volume float64
}

// GoldH4Market is the closed H4/D1 context used by the D_mtf runner.
type GoldH4Market struct {
	H4, D1           []goldH4Bar
	H4Close, H4EMA20 []float64
	H4ATR            []float64
	D1EMA20, D1EMA50 []float64
	H4D1At           []int
}

type goldH4MarketCache struct {
	mu      sync.Mutex
	bridge  string
	seedDir string
	journal string
	client  *mt5client.Client
	market  *GoldH4Market
	loaded  time.Time
	ttl     time.Duration
}

func newGoldH4MarketCache(bridge, seedDir, journal string) *goldH4MarketCache {
	return &goldH4MarketCache{
		bridge:  bridge,
		seedDir: seedDir,
		journal: journal,
		client:  mt5client.New(bridge),
		ttl:     5 * time.Second,
	}
}

func (c *goldH4MarketCache) Get(now time.Time) *GoldH4Market {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.market != nil && now.Sub(c.loaded) < c.ttl {
		return c.market
	}
	m, err := loadGoldH4Market(c.seedDir, c.journal, c.client, now)
	if err != nil || m == nil {
		return c.market
	}
	c.market = m
	c.loaded = now
	return c.market
}

func goldH4EMA(x []float64, n int) []float64 {
	out := make([]float64, len(x))
	if len(x) == 0 || n <= 0 {
		return out
	}
	k := 2.0 / float64(n+1)
	out[0] = x[0]
	for i := 1; i < len(x); i++ {
		out[i] = x[i]*k + out[i-1]*(1-k)
	}
	return out
}

func goldH4ATR(b []goldH4Bar, n int) []float64 {
	out := make([]float64, len(b))
	if len(b) == 0 {
		return out
	}
	prev := 0.0
	for i := range b {
		tr := b[i].High - b[i].Low
		if i > 0 {
			pc := b[i-1].Close
			tr = math.Max(tr, math.Max(math.Abs(b[i].High-pc), math.Abs(b[i].Low-pc)))
		}
		if i == 0 {
			prev = tr
		} else if i < n {
			prev = (prev*float64(i) + tr) / float64(i+1)
		} else {
			prev = (prev*float64(n-1) + tr) / float64(n)
		}
		out[i] = prev
	}
	return out
}

func goldH4Closes(b []goldH4Bar) []float64 {
	out := make([]float64, len(b))
	for i := range b {
		out[i] = b[i].Close
	}
	return out
}

func goldH4Bucket(t time.Time, d time.Duration) time.Time {
	u := t.UTC()
	if d == 24*time.Hour {
		y, m, day := u.Date()
		return time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
	}
	return u.Truncate(d)
}

func goldH4Resample(src []goldH4Bar, d time.Duration) []goldH4Bar {
	if len(src) == 0 || d <= 0 {
		return nil
	}
	var out []goldH4Bar
	var cur goldH4Bar
	var bucket time.Time
	started := false
	for _, b := range src {
		bk := goldH4Bucket(b.Time, d)
		if !started || !bk.Equal(bucket) {
			if started {
				out = append(out, cur)
			}
			cur = goldH4Bar{Time: bk, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume}
			bucket = bk
			started = true
			continue
		}
		if b.High > cur.High {
			cur.High = b.High
		}
		if b.Low < cur.Low {
			cur.Low = b.Low
		}
		cur.Close = b.Close
		cur.Volume += b.Volume
	}
	if started {
		out = append(out, cur)
	}
	return out
}

func goldH4LastClosedHTF(htf []goldH4Bar, htfDur time.Duration, primary goldH4Bar, primaryDur time.Duration) int {
	if len(htf) == 0 {
		return -1
	}
	closeT := primary.Time.Add(primaryDur)
	lo, hi := 0, len(htf)-1
	ans := -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if !htf[mid].Time.Add(htfDur).After(closeT) {
			ans = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return ans
}

func goldH4DropForming(bars []goldH4Bar, dur time.Duration, now time.Time) []goldH4Bar {
	if len(bars) == 0 {
		return bars
	}
	out := append([]goldH4Bar(nil), bars...)
	last := out[len(out)-1]
	if last.Time.Add(dur).After(now.UTC()) {
		return out[:len(out)-1]
	}
	return out
}

func goldH4ParseTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1_000_000_000 {
		if n > 1_000_000_000_000 {
			return time.UnixMilli(n).UTC(), true
		}
		return time.Unix(n, 0).UTC(), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func goldH4LoadCSV(path string) []goldH4Bar {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil || len(rows) < 2 {
		return nil
	}
	header := map[string]int{}
	for i, h := range rows[0] {
		header[strings.ToLower(strings.TrimSpace(h))] = i
	}
	out := make([]goldH4Bar, 0, len(rows)-1)
	for _, row := range rows[1:] {
		get := func(name string) string {
			i, ok := header[name]
			if !ok || i >= len(row) {
				return ""
			}
			return row[i]
		}
		ts, ok := goldH4ParseTime(get("timestamp"))
		if !ok {
			ts, ok = goldH4ParseTime(get("time"))
		}
		if !ok {
			continue
		}
		atof := func(name string) float64 {
			v, _ := strconv.ParseFloat(strings.TrimSpace(get(name)), 64)
			return v
		}
		out = append(out, goldH4Bar{Time: ts, Open: atof("open"), High: atof("high"), Low: atof("low"), Close: atof("close"), Volume: atof("volume")})
	}
	return out
}

func goldH4Stitch(base, live []goldH4Bar) []goldH4Bar {
	all := append(append([]goldH4Bar(nil), base...), live...)
	if len(all) == 0 {
		return nil
	}
	// later bars win on duplicate timestamps
	seen := map[int64]goldH4Bar{}
	order := make([]int64, 0, len(all))
	for _, b := range all {
		k := b.Time.UTC().Unix()
		if _, ok := seen[k]; !ok {
			order = append(order, k)
		}
		seen[k] = b
	}
	out := make([]goldH4Bar, 0, len(order))
	for _, k := range order {
		out = append(out, seen[k])
	}
	// insertion order is not sorted if live precedes seed; sort by unix
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].Time.Before(out[i].Time) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func goldH4BarsFromClient(in []mt5client.Bar) []goldH4Bar {
	out := make([]goldH4Bar, 0, len(in))
	for _, b := range in {
		var ts time.Time
		switch x := b.Timestamp.(type) {
		case float64:
			ts = time.Unix(int64(x), 0).UTC()
		case int64:
			ts = time.Unix(x, 0).UTC()
		case string:
			parsed, ok := goldH4ParseTime(x)
			if !ok {
				continue
			}
			ts = parsed
		default:
			continue
		}
		out = append(out, goldH4Bar{Time: ts, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, Volume: b.Volume})
	}
	return out
}

func BuildGoldH4Market(h4, d1 []goldH4Bar) *GoldH4Market {
	m := &GoldH4Market{H4: h4, D1: d1}
	m.H4Close = goldH4Closes(h4)
	m.H4ATR = goldH4ATR(h4, 14)
	m.H4EMA20 = goldH4EMA(m.H4Close, 20)
	d1Close := goldH4Closes(d1)
	m.D1EMA20 = goldH4EMA(d1Close, 20)
	m.D1EMA50 = goldH4EMA(d1Close, 50)
	m.H4D1At = make([]int, len(h4))
	for i := range h4 {
		m.H4D1At[i] = goldH4LastClosedHTF(d1, 24*time.Hour, h4[i], 4*time.Hour)
	}
	return m
}

func loadGoldH4Market(seedDir, journalDir string, client *mt5client.Client, now time.Time) (*GoldH4Market, error) {
	var m15 []goldH4Bar
	if client != nil {
		raw, _, err := client.Bars("XAUUSDc", "M15")
		if err != nil {
			return nil, err
		}
		m15 = goldH4BarsFromClient(raw)
	}
	h4Seed := goldH4LoadCSV(filepath.Join(seedDir, "XAUUSD_H4.csv"))
	d1Seed := goldH4LoadCSV(filepath.Join(seedDir, "XAUUSD_D1.csv"))
	if journalDir != "" {
		h4Seed = goldH4Stitch(h4Seed, goldH4LoadCSV(filepath.Join(journalDir, "mtf_cache", "XAUUSD_H4.csv")))
		d1Seed = goldH4Stitch(d1Seed, goldH4LoadCSV(filepath.Join(journalDir, "mtf_cache", "XAUUSD_D1.csv")))
	}
	h4 := goldH4DropForming(goldH4Stitch(h4Seed, goldH4Resample(m15, 4*time.Hour)), 4*time.Hour, now)
	d1 := goldH4DropForming(goldH4Stitch(d1Seed, goldH4Resample(m15, 24*time.Hour)), 24*time.Hour, now)
	return BuildGoldH4Market(h4, d1), nil
}

func goldH4LockStop(side int, entry, peak, lock float64) float64 {
	if side > 0 {
		return entry + lock*(peak-entry)
	}
	return entry - lock*(entry-peak)
}

func goldH4TrailStop(side int, peak, dist float64) float64 {
	if side > 0 {
		return peak - dist
	}
	return peak + dist
}

func goldH4Looser(side int, a, b float64) float64 {
	if side > 0 {
		if a < b {
			return a
		}
		return b
	}
	if a > b {
		return a
	}
	return b
}

func goldH4Tighter(side int, a, b float64) float64 {
	if side > 0 {
		if a > b {
			return a
		}
		return b
	}
	if a < b {
		return a
	}
	return b
}

func goldH4Ratchet(side int, current, candidate float64) float64 {
	if current <= 0 {
		return candidate
	}
	return goldH4Tighter(side, current, candidate)
}

func goldH4RelaxedBaseline(side int, entry, peak, atr, risk float64) float64 {
	if atr <= 0 {
		atr = risk / goldH4SLATRMult
	}
	return goldH4Looser(side, goldH4LockStop(side, entry, peak, 0.50), goldH4TrailStop(side, peak, 1.5*atr))
}

func goldH4RoomyStop(side int, entry, peak, atr, risk float64) float64 {
	if atr <= 0 {
		atr = risk / goldH4SLATRMult
	}
	return goldH4Looser(side, goldH4LockStop(side, entry, peak, 0.35), goldH4TrailStop(side, peak, 2.0*atr))
}

func goldH4BEStop(side int, entry, risk float64) float64 {
	if side > 0 {
		return entry + goldH4BELockR*risk
	}
	return entry - goldH4BELockR*risk
}

func goldH4PriceAtR(side int, entry, risk, r float64) float64 {
	if side > 0 {
		return entry + r*risk
	}
	return entry - r*risk
}

func goldH4Predict(m *GoldH4Market, t, side int) (aligned, diverge bool) {
	if m == nil || t < 20 || t >= len(m.H4Close) || t >= len(m.H4EMA20) || t >= len(m.H4D1At) {
		return false, false
	}
	midi := m.H4D1At[t]
	if midi < 0 || midi >= len(m.D1EMA20) || midi >= len(m.D1EMA50) {
		return false, false
	}
	microBull := m.H4Close[t] >= m.H4EMA20[t]
	midBull := m.D1EMA20[midi] > m.D1EMA50[midi]
	highBull := midBull
	if side > 0 {
		aligned = microBull && midBull && highBull
		diverge = !microBull && (midBull || highBull)
	} else {
		aligned = !microBull && !midBull && !highBull
		diverge = microBull && (!midBull || !highBull)
	}
	return aligned, diverge
}

// GoldH4RunnerStop is the live relaxed_50_atr D_mtf stop.
func GoldH4RunnerStop(m *GoldH4Market, i, side int, entry, peak, atr, risk float64) float64 {
	base := goldH4RelaxedBaseline(side, entry, peak, atr, risk)
	aligned, diverge := goldH4Predict(m, i, side)
	if aligned {
		return goldH4RoomyStop(side, entry, peak, atr, risk)
	}
	if diverge {
		return goldH4LockStop(side, entry, peak, 0.80)
	}
	return base
}

func goldH4Side(pos Position) int {
	if strings.ToUpper(strings.TrimSpace(pos.Type)) == "SELL" {
		return -1
	}
	return 1
}

func goldH4Risk(pos Position, pt *PartialTracker, atr float64) float64 {
	sl := pt.InitialSL
	if sl <= 0 {
		sl = pos.SL
	}
	if sl > 0 && pos.OpenPrice > 0 {
		r := math.Abs(pos.OpenPrice - sl)
		if r > 0 {
			return r
		}
	}
	if atr > 0 {
		return math.Max(goldH4SLATRMult*atr, goldH4MinSL)
	}
	return goldH4MinSL
}

func goldH4Hit(side int, price, level float64) bool {
	if side > 0 {
		return price >= level
	}
	return price <= level
}

func goldH4SLHit(side int, price, sl float64) bool {
	if sl <= 0 {
		return false
	}
	if side > 0 {
		return price <= sl
	}
	return price >= sl
}

// EvaluateGoldH4Runner applies relaxed_50_atr D_mtf exits to magics 889401/889402 only.
// Magic 888999 and every other magic return nil so existing guard behavior stays identical.
func EvaluateGoldH4Runner(pos Position, pt *PartialTracker, m *GoldH4Market, now time.Time, cfg Config) []PartialDecision {
	if pt == nil || !IsGoldH4RunnerMagic(pos.Magic) {
		return nil
	}
	if pt.RunnerClosed || pt.RemainingLots <= 0 {
		return nil
	}
	side := goldH4Side(pos)
	price := ExitPriceFor(pos)
	if price <= 0 {
		price = pos.CurrentPrice
	}
	atr := 0.0
	idx := -1
	if m != nil && len(m.H4) > 0 {
		idx = len(m.H4) - 1
		if idx < len(m.H4ATR) {
			atr = m.H4ATR[idx]
		}
	}
	risk := goldH4Risk(pos, pt, atr)
	if risk <= 0 {
		risk = goldH4MinSL
	}
	if side > 0 {
		if price > pt.LastPrice || !pt.HasLastPrice {
			// peak tracked via PeakR using favorable price
		}
		fav := price
		if pos.Bid > 0 {
			fav = pos.Bid
		}
		r := (fav - pos.OpenPrice) / risk
		if r > pt.PeakR {
			pt.PeakR = r
		}
	} else {
		fav := price
		if pos.Ask > 0 {
			fav = pos.Ask
		}
		r := (pos.OpenPrice - fav) / risk
		if r > pt.PeakR {
			pt.PeakR = r
		}
	}
	pt.LastPrice = price
	pt.HasLastPrice = true

	peakPx := pos.OpenPrice + pt.PeakR*risk
	if side < 0 {
		peakPx = pos.OpenPrice - pt.PeakR*risk
	}

	heldMin := now.Sub(pt.OpenedAt).Minutes()
	if heldMin < 0 {
		heldMin = 0
	}
	mk := func(action ActionType, reason string, vol float64) PartialDecision {
		return PartialDecision{
			Ticket: pt.Ticket, Symbol: pt.Symbol, Strategy: pt.Strategy,
			Action: action, Reason: reason, Volume: roundLots(vol),
			RemainingLots: roundLots(pt.RemainingLots), Price: price,
			StopPrice: pt.StopPrice, SplitMode: pt.Plan.Mode, HeldMinutes: round4(heldMin),
		}
	}

	curSL := pos.SL
	if pt.HasStop && pt.StopPrice > 0 {
		curSL = pt.StopPrice
	}
	if goldH4SLHit(side, price, curSL) {
		pt.RunnerClosed = true
		d := mk(ActionClose, ReasonGoldH4SL, pt.RemainingLots)
		pt.RemainingLots = 0
		return []PartialDecision{d}
	}

	var out []PartialDecision
	tp1 := goldH4PriceAtR(side, pos.OpenPrice, risk, goldH4Stage1R)
	tp2 := goldH4PriceAtR(side, pos.OpenPrice, risk, goldH4Stage2R)
	tpR := goldH4PriceAtR(side, pos.OpenPrice, risk, goldH4RunnerTPR)

	if !pt.Tranche1Done && goldH4Hit(side, price, tp1) {
		pt.Tranche1Done = true
		plan := PlanPayFirstLots(pt.Plan.Original, cfg.PartialTP)
		vol := plan.Tranche1
		if vol >= cfg.PartialTP.MinLot-1e-9 && pt.RemainingLots-vol >= cfg.PartialTP.MinLot-1e-9 {
			pt.RemainingLots = roundLots(pt.RemainingLots - vol)
			out = append(out, mk(ActionPartialClose, ReasonGoldH4TP1, vol))
		}
	}
	if pt.Tranche1Done && !pt.BELocked {
		pt.BELocked = true
		be := goldH4BEStop(side, pos.OpenPrice, risk)
		pt.StopPrice = goldH4Ratchet(side, curSL, be)
		pt.HasStop = true
		out = append(out, mk(ActionModifySLBE, ReasonGoldH4BE, pt.RemainingLots))
	}
	if pt.Tranche1Done && !pt.Tranche2Done && goldH4Hit(side, price, tp2) {
		pt.Tranche2Done = true
		plan := PlanPayFirstLots(pt.Plan.Original, cfg.PartialTP)
		vol := plan.Tranche2
		if vol >= cfg.PartialTP.MinLot-1e-9 && pt.RemainingLots-vol >= cfg.PartialTP.MinLot-1e-9 {
			pt.RemainingLots = roundLots(pt.RemainingLots - vol)
			out = append(out, mk(ActionPartialClose, ReasonGoldH4TP2, vol))
		}
	}
	if pt.Tranche2Done && goldH4Hit(side, price, tpR) {
		pt.RunnerClosed = true
		d := mk(ActionClose, ReasonGoldH4Runner, pt.RemainingLots)
		pt.RemainingLots = 0
		return append(out, d)
	}
	if pt.Tranche2Done {
		stop := GoldH4RunnerStop(m, idx, side, pos.OpenPrice, peakPx, atr, risk)
		stop = goldH4Ratchet(side, stop, goldH4BEStop(side, pos.OpenPrice, risk))
		next := goldH4Ratchet(side, curSL, stop)
		if !pt.HasStop || (side > 0 && next > pt.StopPrice+1e-9) || (side < 0 && (pt.StopPrice <= 0 || next < pt.StopPrice-1e-9)) {
			pt.StopPrice = next
			pt.HasStop = true
			pt.TrailArmed = true
			out = append(out, mk(ActionModifySLBE, ReasonGoldH4Trail, pt.RemainingLots))
		}
	}
	return out
}
