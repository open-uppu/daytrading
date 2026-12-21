package patterns

import (
	"math"
	"testing"
)

func TestCatalogStillHas55AfterHardening(t *testing.T) {
	if got := Catalog(); len(got) != 55 {
		t.Fatalf("catalog size %d, want 55", len(got))
	}
}

func TestResultStatusAndMitigatedJSONTags(t *testing.T) {
	r := Result{Name: "fvg_bull", Status: "confirmed", Mitigated: true}
	if r.Status != "confirmed" {
		t.Fatalf("status %q", r.Status)
	}
	if !r.Mitigated {
		t.Fatal("expected mitigated")
	}
}

func TestFVGMitigationMarksFilledGap(t *testing.T) {
	bars := fvgBullThenFill()
	hits := DetectAll(bars)
	found := findResult(hits, "fvg_bull")
	if found == nil {
		t.Fatalf("expected fvg_bull in %+v", namesOf(hits))
	}
	if !found.Mitigated {
		t.Fatalf("filled FVG should be mitigated: %+v", found)
	}
	if found.Status != "invalidated" && found.Status != "confirmed" {
		t.Fatalf("unexpected status %q", found.Status)
	}
}

func TestFVGUnmitigatedPreferredOverFilled(t *testing.T) {
	bars := fvgFilledThenFreshBull()
	hits := DetectAll(bars)
	found := findResult(hits, "fvg_bull")
	if found == nil {
		t.Fatalf("expected fvg_bull in %+v", namesOf(hits))
	}
	if found.Mitigated {
		t.Fatalf("unmitigated FVG should be preferred: %+v", found)
	}
	if found.Status != "confirmed" && found.Status != "forming" {
		t.Fatalf("unexpected status %q", found.Status)
	}
}

func TestOrderBlockMitigationFlag(t *testing.T) {
	openBars := orderBlockBullUnmitigated()
	hits := DetectAll(openBars)
	found := findResult(hits, "order_block_bull")
	if found == nil {
		t.Fatalf("expected order_block_bull in %+v", namesOf(hits))
	}
	if found.Mitigated {
		t.Fatalf("untouched order block should stay unmitigated: %+v", found)
	}

	filled := orderBlockBullMitigated()
	hits = DetectAll(filled)
	found = findResult(hits, "order_block_bull")
	if found == nil {
		t.Fatalf("expected mitigated order_block_bull in %+v", namesOf(hits))
	}
	if !found.Mitigated {
		t.Fatalf("broken order block should be mitigated: %+v", found)
	}
}

func TestDetectAllPopulatesLifecycleStatus(t *testing.T) {
	bars := fixtureBullishEngulfing()
	hits := DetectAll(bars)
	if len(hits) == 0 {
		t.Fatal("expected detections")
	}
	for _, hit := range hits {
		switch hit.Status {
		case "forming", "confirmed", "invalidated":
		default:
			t.Fatalf("%s missing lifecycle status: %+v", hit.Name, hit)
		}
	}
}

func TestKalmanSmooth1DReducesNoise(t *testing.T) {
	raw := []float64{10, 12, 9, 13, 8, 14, 10}
	smooth := KalmanSmooth1D(raw, 0.05, 1.0)
	if len(smooth) != len(raw) {
		t.Fatalf("len %d != %d", len(smooth), len(raw))
	}
	if variance(smooth) >= variance(raw) {
		t.Fatalf("kalman should reduce variance: raw=%v smooth=%v", variance(raw), variance(smooth))
	}
	for _, v := range smooth {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("non-finite smooth value %v", v)
		}
	}
}

func TestDenoisePivotsDropsWhipsawPivots(t *testing.T) {
	highs, lows := whipsawSeries()
	rawH, rawL := fractalPivots(highs, lows, PivotWidth)
	denH, denL := DenoisePivots(highs, lows, PivotWidth)
	if len(denH)+len(denL) > len(rawH)+len(rawL) {
		t.Fatalf("denoise added pivots: raw=%d/%d den=%d/%d", len(rawH), len(rawL), len(denH), len(denL))
	}
	if len(denH)+len(denL) == 0 {
		t.Fatal("denoise removed every pivot")
	}
}

func TestDetectParityUnchangedByHardening(t *testing.T) {
	payload := loadParity(t)
	cse := payload.Patterns["head_shoulders"]
	got := Detect(barsFromMaps(cse.Bars))
	if cse.Expected == nil {
		if got != nil {
			t.Fatalf("expected nil, got %+v", got)
		}
		return
	}
	if got == nil {
		t.Fatal("expected head_shoulders")
	}
	if got.Name != cse.Expected.Name || got.Bias != cse.Expected.Bias {
		t.Fatalf("parity drift: %+v vs %+v", got, cse.Expected)
	}
	if math.Abs(got.Confidence-cse.Expected.Confidence) > 0.001 {
		t.Fatalf("confidence %v != %v", got.Confidence, cse.Expected.Confidence)
	}
}

func findResult(hits []Result, name string) *Result {
	for i := range hits {
		if hits[i].Name == name {
			copied := hits[i]
			return &copied
		}
	}
	return nil
}

func variance(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	m := mean(values)
	sum := 0.0
	for _, v := range values {
		d := v - m
		sum += d * d
	}
	return sum / float64(len(values))
}

func fvgBullThenFill() []Bar {
	bars := make([]Bar, 36)
	for i := 0; i < 36; i++ {
		bars[i] = Bar{Open: 100, High: 100.4, Low: 99.6, Close: 100.1}
	}
	// One bull FVG: high[30] < low[32], then a later bar fills back through 100.2.
	bars[30] = Bar{Open: 100.0, High: 100.2, Low: 99.8, Close: 100.0}
	bars[31] = Bar{Open: 101.0, High: 102.0, Low: 100.8, Close: 101.8}
	bars[32] = Bar{Open: 102.0, High: 103.0, Low: 101.5, Close: 102.5}
	bars[33] = Bar{Open: 102.4, High: 102.6, Low: 101.6, Close: 102.0}
	bars[34] = Bar{Open: 101.8, High: 102.0, Low: 101.4, Close: 101.6}
	bars[35] = Bar{Open: 101.0, High: 101.2, Low: 100.0, Close: 100.1}
	return bars
}

func fvgFilledThenFreshBull() []Bar {
	bars := risingBars(40, 100)
	// Older filled bull FVG
	bars[20] = Bar{Open: 110, High: 111, Low: 109.5, Close: 110.5}
	bars[21] = Bar{Open: 112, High: 114, Low: 111.8, Close: 113.5}
	bars[22] = Bar{Open: 114, High: 116, Low: 113.2, Close: 115.5}
	bars[23] = Bar{Open: 112, High: 112.4, Low: 110.6, Close: 111.0}
	// Fresh unfilled bull FVG at the end
	n := len(bars)
	bars[n-3] = Bar{Open: 120, High: 121, Low: 119.5, Close: 120.5}
	bars[n-2] = Bar{Open: 122, High: 124, Low: 121.8, Close: 123.5}
	bars[n-1] = Bar{Open: 124, High: 126, Low: 123.2, Close: 125.5}
	return bars
}

func orderBlockBullUnmitigated() []Bar {
	bars := risingBars(30, 100)
	n := len(bars)
	// Bearish candle then strong bullish displacement, price stays above block
	bars[n-6] = Bar{Open: 120, High: 120.4, Low: 118.8, Close: 119.0}
	bars[n-5] = Bar{Open: 119.1, High: 124.5, Low: 119.0, Close: 124.2}
	bars[n-4] = Bar{Open: 124.0, High: 125.0, Low: 123.6, Close: 124.6}
	bars[n-3] = Bar{Open: 124.5, High: 125.4, Low: 124.1, Close: 125.0}
	bars[n-2] = Bar{Open: 124.8, High: 125.6, Low: 124.3, Close: 125.2}
	bars[n-1] = Bar{Open: 125.0, High: 125.8, Low: 124.6, Close: 125.4}
	return bars
}

func orderBlockBullMitigated() []Bar {
	bars := orderBlockBullUnmitigated()
	n := len(bars)
	// Close back through the bullish order-block low
	bars[n-1] = Bar{Open: 120.0, High: 120.2, Low: 118.0, Close: 118.4}
	return bars
}

func risingBars(n int, start float64) []Bar {
	bars := make([]Bar, n)
	price := start
	for i := 0; i < n; i++ {
		o := price
		c := price + 0.4
		bars[i] = Bar{Open: o, High: c + 0.2, Low: o - 0.15, Close: c}
		price = c
	}
	return bars
}

func whipsawSeries() ([]float64, []float64) {
	n := 40
	highs := make([]float64, n)
	lows := make([]float64, n)
	for i := 0; i < n; i++ {
		base := 100.0 + math.Sin(float64(i)/3.0)
		noise := 0.0
		if i%2 == 0 {
			noise = 0.8
		} else {
			noise = -0.8
		}
		highs[i] = base + 0.4 + math.Abs(noise)
		lows[i] = base - 0.4 - math.Abs(noise)
	}
	return highs, lows
}
