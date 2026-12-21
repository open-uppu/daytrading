package patterns

import (
	"math"
	"testing"
)

func TestCatalogHas55DeterministicPatterns(t *testing.T) {
	got := Catalog()
	if len(got) != 55 {
		t.Fatalf("catalog size %d, want 55", len(got))
	}
	want := []string{
		"head_shoulders", "inverse_head_shoulders", "double_top", "double_bottom",
		"triple_top", "triple_bottom", "cup_and_handle", "rounding_bottom", "rounding_top",
		"broadening_formation", "diamond_top", "diamond_bottom",
		"bull_flag", "bear_flag", "bull_pennant", "bear_pennant",
		"ascending_triangle", "descending_triangle", "symmetrical_triangle",
		"rising_wedge", "falling_wedge", "rectangle_channel",
		"doji", "dragonfly_doji", "gravestone_doji", "hammer", "inverted_hammer",
		"hanging_man", "shooting_star", "bullish_marubozu", "bearish_marubozu", "spinning_top",
		"bullish_engulfing", "bearish_engulfing", "piercing_line", "dark_cloud_cover",
		"tweezer_top", "tweezer_bottom", "bullish_harami", "bearish_harami", "inside_bar",
		"morning_star", "evening_star", "three_white_soldiers", "three_black_crows",
		"bos_bull", "bos_bear", "choch_bull", "choch_bear", "fvg_bull", "fvg_bear",
		"liquidity_sweep_bull", "liquidity_sweep_bear", "order_block_bull", "order_block_bear",
	}
	seen := map[string]bool{}
	for i, name := range want {
		if got[i].Name != name {
			t.Fatalf("catalog[%d]=%q want %q", i, got[i].Name, name)
		}
		if got[i].EnglishName == "" || got[i].LabelTH == "" || got[i].Category == "" || got[i].DefaultBias == "" {
			t.Fatalf("incomplete catalog entry %+v", got[i])
		}
		if seen[name] {
			t.Fatalf("duplicate %s", name)
		}
		seen[name] = true
	}
}

func TestDetectAllFailOpen(t *testing.T) {
	nanBars := make([]Bar, 40)
	for i := range nanBars {
		nanBars[i] = Bar{Open: 1, High: math.NaN(), Low: 0.9, Close: 1}
	}
	infBars := make([]Bar, 40)
	for i := range infBars {
		infBars[i] = Bar{Open: 1, High: math.Inf(1), Low: 0.9, Close: 1}
	}
	badHL := make([]Bar, 40)
	for i := range badHL {
		badHL[i] = Bar{Open: 1, High: 0.5, Low: 0.9, Close: 1}
	}
	cases := [][]Bar{nil, {}, make([]Bar, 10), nanBars, infBars, badHL}
	for i, bars := range cases {
		if got := DetectAll(bars); len(got) != 0 {
			t.Fatalf("case %d: expected empty, got %+v", i, got)
		}
	}
	if FormatAllTag(nil) != "" {
		t.Fatal("empty FormatAllTag")
	}
	flat := make([]Bar, 40)
	for i := range flat {
		flat[i] = Bar{Open: 100, High: 100, Low: 100, Close: 100}
	}
	_ = DetectAll(flat)
	short := []Bar{{Open: 100, High: 101, Low: 99, Close: 100.5}}
	_ = DetectAll(short)
}

func TestDetectAllSortsByConfidenceThenName(t *testing.T) {
	bars := fixtureBullishEngulfing()
	got := DetectAll(bars)
	if len(got) < 1 {
		t.Fatal("expected at least one pattern")
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].Confidence < got[i].Confidence {
			t.Fatalf("not sorted by confidence: %+v", got)
		}
		if got[i-1].Confidence == got[i].Confidence && got[i-1].Name > got[i].Name {
			t.Fatalf("tie not sorted by name: %+v", got)
		}
	}
}

func TestDetectAllIncludesClassicDetectWinner(t *testing.T) {
	payload := loadParity(t)
	for _, name := range []string{"head_shoulders", "inverse_head_shoulders", "bull_flag", "bear_flag", "ascending_triangle", "descending_triangle", "symmetrical_triangle"} {
		bars := barsFromMaps(payload.Patterns[name].Bars)
		winner := Detect(bars)
		if winner == nil {
			t.Fatalf("%s: Detect returned nil", name)
		}
		all := DetectAll(bars)
		if !containsName(all, winner.Name) {
			t.Fatalf("%s: DetectAll missing Detect winner %s in %+v", name, winner.Name, namesOf(all))
		}
	}
}

func TestEveryCatalogPatternHasPositiveFixture(t *testing.T) {
	payload := loadParity(t)
	fixtures := map[string][]Bar{
		"head_shoulders":         barsFromMaps(payload.Patterns["head_shoulders"].Bars),
		"inverse_head_shoulders": barsFromMaps(payload.Patterns["inverse_head_shoulders"].Bars),
		"bull_flag":              barsFromMaps(payload.Patterns["bull_flag"].Bars),
		"bear_flag":              barsFromMaps(payload.Patterns["bear_flag"].Bars),
		"ascending_triangle":     barsFromMaps(payload.Patterns["ascending_triangle"].Bars),
		"descending_triangle":    barsFromMaps(payload.Patterns["descending_triangle"].Bars),
		"symmetrical_triangle":   barsFromMaps(payload.Patterns["symmetrical_triangle"].Bars),
		"double_top":             fixtureDoubleTop(),
		"double_bottom":          fixtureDoubleBottom(),
		"triple_top":             fixtureTripleTop(),
		"triple_bottom":          fixtureTripleBottom(),
		"cup_and_handle":         fixtureCupHandle(),
		"rounding_bottom":        fixtureRounding(false),
		"rounding_top":           fixtureRounding(true),
		"broadening_formation":   fixtureBroadening(),
		"diamond_top":            fixtureDiamond(true),
		"diamond_bottom":         fixtureDiamond(false),
		"bull_pennant":           fixturePennant(true),
		"bear_pennant":           fixturePennant(false),
		"rising_wedge":           fixtureWedge(true),
		"falling_wedge":          fixtureWedge(false),
		"rectangle_channel":      fixtureRectangle(),
		"doji":                   fixtureDoji(),
		"dragonfly_doji":         fixtureDragonfly(),
		"gravestone_doji":        fixtureGravestone(),
		"hammer":                 fixtureHammer(),
		"inverted_hammer":        fixtureInvertedHammer(),
		"hanging_man":            fixtureHangingMan(),
		"shooting_star":          fixtureShootingStar(),
		"bullish_marubozu":       []Bar{{Open: 100, High: 110.2, Low: 99.9, Close: 110}},
		"bearish_marubozu":       []Bar{{Open: 110, High: 110.1, Low: 99.8, Close: 100}},
		"spinning_top":           []Bar{{Open: 100, High: 103, Low: 97, Close: 101.1}},
		"bullish_engulfing":      fixtureBullishEngulfing(),
		"bearish_engulfing":      fixtureBearishEngulfing(),
		"piercing_line":          fixturePiercing(),
		"dark_cloud_cover":       fixtureDarkCloud(),
		"tweezer_top":            fixtureTweezer(true),
		"tweezer_bottom":         fixtureTweezer(false),
		"bullish_harami":         fixtureHarami(true),
		"bearish_harami":         fixtureHarami(false),
		"inside_bar":             fixtureInsideBar(),
		"morning_star":           fixtureMorningStar(),
		"evening_star":           fixtureEveningStar(),
		"three_white_soldiers":   fixtureSoldiers(),
		"three_black_crows":      fixtureCrows(),
		"bos_bull":               fixtureBOS(true),
		"bos_bear":               fixtureBOS(false),
		"choch_bull":             fixtureCHoCH(true),
		"choch_bear":             fixtureCHoCH(false),
		"fvg_bull":               fixtureFVG(true),
		"fvg_bear":               fixtureFVG(false),
		"liquidity_sweep_bull":   fixtureSweep(true),
		"liquidity_sweep_bear":   fixtureSweep(false),
		"order_block_bull":       fixtureOrderBlock(true),
		"order_block_bear":       fixtureOrderBlock(false),
	}
	for _, info := range Catalog() {
		bars, ok := fixtures[info.Name]
		if !ok {
			t.Fatalf("missing fixture for %s", info.Name)
		}
		got := DetectAll(bars)
		if !containsName(got, info.Name) {
			t.Errorf("%s not detected; got %v", info.Name, namesOf(got))
		}
		for _, item := range got {
			if item.Name == info.Name {
				if item.Category != info.Category {
					t.Errorf("%s category %q want %q", info.Name, item.Category, info.Category)
				}
				if item.LabelTH != info.LabelTH {
					t.Errorf("%s label %q want %q", info.Name, item.LabelTH, info.LabelTH)
				}
				if !finite(item.Confidence) {
					t.Errorf("%s confidence not finite", info.Name)
				}
			}
		}
	}
}

func containsName(items []Result, name string) bool {
	for _, item := range items {
		if item.Name == name {
			return true
		}
	}
	return false
}

func namesOf(items []Result) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.Name
	}
	return out
}

func wickBars(closes []float64, wick float64) []Bar {
	out := make([]Bar, len(closes))
	for i, c := range closes {
		o := c
		if i > 0 {
			o = closes[i-1]
		}
		out[i] = Bar{
			Open:  o,
			High:  math.Max(o, c) + wick,
			Low:   math.Min(o, c) - wick,
			Close: c,
		}
	}
	return out
}

func lerpPath(n int, knots [][2]float64) []float64 {
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		x := float64(i)
		k := 0
		for k+1 < len(knots) && knots[k+1][0] < x {
			k++
		}
		if k+1 >= len(knots) {
			out[i] = knots[len(knots)-1][1]
			continue
		}
		x0, y0 := knots[k][0], knots[k][1]
		x1, y1 := knots[k+1][0], knots[k+1][1]
		if x1 == x0 {
			out[i] = y1
			continue
		}
		t := (x - x0) / (x1 - x0)
		out[i] = y0 + (y1-y0)*t
	}
	return out
}

func fixtureDoubleTop() []Bar {
	return wickBars(lerpPath(40, [][2]float64{
		{0, 100}, {8, 108}, {14, 118}, {20, 108}, {26, 118}, {39, 109},
	}), 0.15)
}

func fixtureDoubleBottom() []Bar {
	return wickBars(lerpPath(40, [][2]float64{
		{0, 120}, {8, 112}, {14, 102}, {20, 112}, {26, 102}, {39, 111},
	}), 0.15)
}

func fixtureTripleTop() []Bar {
	return wickBars(lerpPath(48, [][2]float64{
		{0, 100}, {8, 117}, {13, 108}, {18, 117.2}, {23, 108.2}, {28, 117.1}, {47, 109},
	}), 0.12)
}

func fixtureTripleBottom() []Bar {
	return wickBars(lerpPath(48, [][2]float64{
		{0, 120}, {8, 103}, {13, 112}, {18, 102.8}, {23, 111.8}, {28, 103.1}, {47, 111},
	}), 0.12)
}

func fixtureCupHandle() []Bar {
	closes := make([]float64, 56)
	for i := 0; i < 46; i++ {
		x := float64(i) / 45
		closes[i] = 112 - 16*4*x*(1-x)
	}
	handle := []float64{110.5, 109.2, 108.4, 107.8, 108.1, 108.8, 109.6, 110.4, 111.0, 111.4}
	copy(closes[46:], handle)
	return wickBars(closes, 0.12)
}

func fixtureRounding(top bool) []Bar {
	closes := make([]float64, 40)
	for i := 0; i < 40; i++ {
		x := float64(i) / 39
		u := 4 * x * (1 - x)
		if top {
			closes[i] = 100 + 14*u
		} else {
			closes[i] = 114 - 14*u
		}
	}
	return wickBars(closes, 0.1)
}

func fixtureBroadening() []Bar {
	closes := make([]float64, 42)
	for i := 0; i < 42; i++ {
		amp := 2.0 + float64(i)*0.22
		if (i/4)%2 == 0 {
			closes[i] = 110 + amp
		} else {
			closes[i] = 110 - amp
		}
	}
	return wickBars(closes, 0.08)
}

func fixtureDiamond(top bool) []Bar {
	closes := make([]float64, 40)
	for i := 0; i < 20; i++ {
		amp := 1.0 + float64(i)*0.70
		base := 110.0
		if top {
			base = 106 + float64(i)*0.20
		} else {
			base = 124 - float64(i)*0.55
		}
		if i%2 == 0 {
			closes[i] = base + amp
		} else {
			closes[i] = base - amp
		}
	}
	for i := 20; i < 40; i++ {
		amp := 7.0 - float64(i-20)*0.30
		base := 110.0
		if !top {
			base = 108.0
		}
		if i%2 == 0 {
			closes[i] = base + amp
		} else {
			closes[i] = base - amp
		}
	}
	return wickBars(closes, 0.08)
}

func fixturePennant(bull bool) []Bar {
	closes := make([]float64, 42)
	if bull {
		for i := 0; i < 26; i++ {
			closes[i] = 100 + float64(i)*0.7
		}
		for i := 26; i < 42; i++ {
			amp := 2.4 - float64(i-26)*0.12
			if (i-26)%2 == 0 {
				closes[i] = 118 + amp
			} else {
				closes[i] = 118 - amp
			}
		}
	} else {
		for i := 0; i < 26; i++ {
			closes[i] = 130 - float64(i)*0.7
		}
		for i := 26; i < 42; i++ {
			amp := 2.4 - float64(i-26)*0.12
			if (i-26)%2 == 0 {
				closes[i] = 112 + amp
			} else {
				closes[i] = 112 - amp
			}
		}
	}
	return wickBars(closes, 0.08)
}

func fixtureWedge(rising bool) []Bar {
	closes := make([]float64, 42)
	if rising {
		for i := 0; i < 42; i++ {
			amp := 6.0 - float64(i)*0.09
			mid := 100 + float64(i)*0.28
			if (i/4)%2 == 0 {
				closes[i] = mid + amp
			} else {
				closes[i] = mid - amp*0.55
			}
		}
	} else {
		for i := 0; i < 42; i++ {
			amp := 6.0 - float64(i)*0.09
			mid := 120 - float64(i)*0.28
			if (i/4)%2 == 0 {
				closes[i] = mid - amp
			} else {
				closes[i] = mid + amp*0.55
			}
		}
	}
	return wickBars(closes, 0.08)
}

func fixtureRectangle() []Bar {
	closes := make([]float64, 42)
	for i := 0; i < 42; i++ {
		if (i/4)%2 == 0 {
			closes[i] = 108
		} else {
			closes[i] = 100
		}
	}
	return wickBars(closes, 0.08)
}

func trendPad(up bool) []Bar {
	out := make([]Bar, 8)
	px := 100.0
	for i := 0; i < 8; i++ {
		if up {
			px += 1.2
		} else {
			px -= 1.2
		}
		out[i] = Bar{Open: px - 0.3, High: px + 0.4, Low: px - 0.5, Close: px}
	}
	return out
}

func fixtureDoji() []Bar {
	return []Bar{{Open: 100, High: 101.2, Low: 98.8, Close: 100.02}}
}
func fixtureDragonfly() []Bar {
	return []Bar{{Open: 100, High: 100.05, Low: 97.2, Close: 100.0}}
}
func fixtureGravestone() []Bar {
	return []Bar{{Open: 100, High: 102.8, Low: 99.95, Close: 100.0}}
}
func fixtureHammer() []Bar {
	return append(trendPad(false), Bar{Open: 90.2, High: 90.4, Low: 87.6, Close: 90.3})
}
func fixtureInvertedHammer() []Bar {
	return append(trendPad(false), Bar{Open: 90.2, High: 92.8, Low: 90.05, Close: 90.3})
}
func fixtureHangingMan() []Bar {
	return append(trendPad(true), Bar{Open: 110.2, High: 110.4, Low: 107.6, Close: 110.3})
}
func fixtureShootingStar() []Bar {
	return append(trendPad(true), Bar{Open: 110.2, High: 112.8, Low: 110.05, Close: 110.3})
}
func fixtureBullishEngulfing() []Bar {
	return []Bar{
		{Open: 102, High: 102.3, Low: 99.8, Close: 100},
		{Open: 99.7, High: 103.2, Low: 99.5, Close: 102.8},
	}
}
func fixtureBearishEngulfing() []Bar {
	return []Bar{
		{Open: 100, High: 102.3, Low: 99.8, Close: 102},
		{Open: 102.3, High: 102.5, Low: 99.2, Close: 99.6},
	}
}
func fixturePiercing() []Bar {
	return []Bar{
		{Open: 104, High: 104.2, Low: 99.8, Close: 100},
		{Open: 99.6, High: 102.6, Low: 99.4, Close: 102.4},
	}
}
func fixtureDarkCloud() []Bar {
	return []Bar{
		{Open: 100, High: 104.2, Low: 99.8, Close: 104},
		{Open: 104.4, High: 104.6, Low: 101.2, Close: 101.6},
	}
}
func fixtureTweezer(top bool) []Bar {
	if top {
		return append(trendPad(true),
			Bar{Open: 109.5, High: 111.0, Low: 109.3, Close: 110.8},
			Bar{Open: 110.8, High: 111.02, Low: 109.4, Close: 109.6},
		)
	}
	return append(trendPad(false),
		Bar{Open: 91.2, High: 91.4, Low: 89.5, Close: 89.7},
		Bar{Open: 89.7, High: 91.3, Low: 89.48, Close: 91.1},
	)
}
func fixtureHarami(bull bool) []Bar {
	if bull {
		return []Bar{
			{Open: 104, High: 104.3, Low: 99.6, Close: 100},
			{Open: 100.4, High: 101.6, Low: 100.2, Close: 101.4},
		}
	}
	return []Bar{
		{Open: 100, High: 104.3, Low: 99.7, Close: 104},
		{Open: 103.6, High: 103.8, Low: 102.3, Close: 102.5},
	}
}
func fixtureInsideBar() []Bar {
	return []Bar{
		{Open: 100, High: 104, Low: 98, Close: 103},
		{Open: 102, High: 103.2, Low: 99.1, Close: 101.4},
	}
}
func fixtureMorningStar() []Bar {
	return []Bar{
		{Open: 104, High: 104.3, Low: 99.7, Close: 100},
		{Open: 99.6, High: 100.1, Low: 99.2, Close: 99.8},
		{Open: 99.9, High: 103.2, Low: 99.7, Close: 102.8},
	}
}
func fixtureEveningStar() []Bar {
	return []Bar{
		{Open: 100, High: 104.3, Low: 99.8, Close: 104},
		{Open: 104.2, High: 104.6, Low: 103.8, Close: 104.1},
		{Open: 104.0, High: 104.2, Low: 100.6, Close: 101.0},
	}
}
func fixtureSoldiers() []Bar {
	return []Bar{
		{Open: 100, High: 102.2, Low: 99.8, Close: 102},
		{Open: 101.6, High: 104.1, Low: 101.4, Close: 103.9},
		{Open: 103.5, High: 106.0, Low: 103.3, Close: 105.8},
	}
}
func fixtureCrows() []Bar {
	return []Bar{
		{Open: 106, High: 106.2, Low: 103.8, Close: 104},
		{Open: 104.2, High: 104.4, Low: 101.9, Close: 102.1},
		{Open: 102.3, High: 102.5, Low: 100.0, Close: 100.2},
	}
}

func fixtureFVG(bull bool) []Bar {
	if bull {
		return []Bar{
			{Open: 100, High: 101, Low: 99.5, Close: 100.6},
			{Open: 100.7, High: 103.5, Low: 100.6, Close: 103.2},
			{Open: 103.3, High: 104.4, Low: 102.2, Close: 104.0},
		}
	}
	return []Bar{
		{Open: 104, High: 104.4, Low: 103.2, Close: 103.5},
		{Open: 103.4, High: 103.5, Low: 100.6, Close: 100.9},
		{Open: 100.8, High: 101.5, Low: 99.6, Close: 100.0},
	}
}

func fixtureBOS(bull bool) []Bar {
	if bull {
		return wickBars(lerpPath(36, [][2]float64{
			{0, 100}, {6, 106}, {10, 103}, {16, 110}, {20, 107}, {26, 114}, {30, 111}, {35, 118},
		}), 0.12)
	}
	return wickBars(lerpPath(36, [][2]float64{
		{0, 120}, {6, 114}, {10, 117}, {16, 110}, {20, 113}, {26, 106}, {30, 109}, {35, 102},
	}), 0.12)
}

func fixtureCHoCH(bull bool) []Bar {
	if bull {
		return wickBars(lerpPath(36, [][2]float64{
			{0, 120}, {6, 114}, {10, 117}, {16, 110}, {20, 113}, {26, 107}, {35, 116},
		}), 0.12)
	}
	return wickBars(lerpPath(36, [][2]float64{
		{0, 100}, {6, 106}, {10, 103}, {16, 110}, {20, 107}, {26, 113}, {35, 104},
	}), 0.12)
}

func fixtureSweep(bull bool) []Bar {
	bars := wickBars(lerpPath(28, [][2]float64{
		{0, 110}, {6, 104}, {10, 108}, {16, 103.5}, {22, 107}, {27, 105},
	}), 0.12)
	if bull {
		last := bars[len(bars)-1]
		bars[len(bars)-1] = Bar{Open: last.Open, High: last.High, Low: 102.4, Close: 104.6}
		return bars
	}
	bars = wickBars(lerpPath(28, [][2]float64{
		{0, 100}, {6, 106}, {10, 102}, {16, 107.2}, {22, 103}, {27, 105.5},
	}), 0.12)
	last := bars[len(bars)-1]
	bars[len(bars)-1] = Bar{Open: last.Open, High: 108.4, Low: last.Low, Close: 106.2}
	return bars
}

func fixtureOrderBlock(bull bool) []Bar {
	bars := make([]Bar, 24)
	px := 100.0
	for i := 0; i < 24; i++ {
		bars[i] = Bar{Open: px, High: px + 0.4, Low: px - 0.4, Close: px + 0.1}
		px += 0.1
	}
	if bull {
		bars[16] = Bar{Open: 102.0, High: 102.2, Low: 100.6, Close: 100.8}
		bars[17] = Bar{Open: 100.9, High: 104.8, Low: 100.8, Close: 104.6}
		bars[18] = Bar{Open: 104.6, High: 106.4, Low: 104.4, Close: 106.1}
		bars[23] = Bar{Open: 105.4, High: 105.8, Low: 101.0, Close: 101.6}
		return bars
	}
	bars[16] = Bar{Open: 101.0, High: 102.6, Low: 100.8, Close: 102.4}
	bars[17] = Bar{Open: 102.3, High: 102.4, Low: 98.4, Close: 98.6}
	bars[18] = Bar{Open: 98.6, High: 98.8, Low: 96.8, Close: 97.0}
	bars[23] = Bar{Open: 97.4, High: 102.2, Low: 97.2, Close: 101.8}
	return bars
}
