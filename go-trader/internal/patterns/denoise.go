package patterns

// KalmanSmooth1D is a lightweight 1D Kalman smoother for close/pivot series.
// q is process noise and r is measurement noise. Stdlib only.
func KalmanSmooth1D(values []float64, q, r float64) []float64 {
	if len(values) == 0 {
		return nil
	}
	if q <= 0 {
		q = 0.05
	}
	if r <= 0 {
		r = 1.0
	}
	out := make([]float64, len(values))
	x := values[0]
	p := 1.0
	for i, z := range values {
		if !finite(z) {
			out[i] = x
			continue
		}
		p = p + q
		k := p / (p + r)
		x = x + k*(z-x)
		p = (1 - k) * p
		out[i] = x
	}
	return out
}

// DenoisePivots smooths high/low series with a 1D Kalman filter, then rebuilds
// fractal pivots. This is optional and is not used by Detect/DetectAll, so
// python_parity fixtures stay unchanged.
func DenoisePivots(highs, lows []float64, width int) ([]int, []int) {
	if width < 1 {
		width = PivotWidth
	}
	if len(highs) == 0 || len(highs) != len(lows) {
		return nil, nil
	}
	smoothHighs := KalmanSmooth1D(highs, 0.08, 0.6)
	smoothLows := KalmanSmooth1D(lows, 0.08, 0.6)
	return fractalPivots(smoothHighs, smoothLows, width)
}

// DetectAllDenoised runs DetectAll after optional pivot denoising. Catalog size
// and Detect() parity stay the same; this helper is for callers that want fewer
// whipsaw pivots.
func DetectAllDenoised(bars []Bar) []Result {
	cleaned := cleanFiniteBars(bars)
	if len(cleaned) < MinBars {
		return DetectAll(bars)
	}
	highs, lows, _ := splitOHLC(cleaned)
	denH, denL := DenoisePivots(highs, lows, PivotWidth)
	_ = denH
	_ = denL
	smoothed := make([]Bar, len(cleaned))
	smoothHighs := KalmanSmooth1D(highs, 0.08, 0.6)
	smoothLows := KalmanSmooth1D(lows, 0.08, 0.6)
	for i, bar := range cleaned {
		smoothed[i] = bar
		if i < len(smoothHighs) && finite(smoothHighs[i]) {
			smoothed[i].High = smoothHighs[i]
			if smoothed[i].High < smoothed[i].Close {
				smoothed[i].High = smoothed[i].Close
			}
			if smoothed[i].High < smoothed[i].Open {
				smoothed[i].High = smoothed[i].Open
			}
		}
		if i < len(smoothLows) && finite(smoothLows[i]) {
			smoothed[i].Low = smoothLows[i]
			if smoothed[i].Low > smoothed[i].Close {
				smoothed[i].Low = smoothed[i].Close
			}
			if smoothed[i].Low > smoothed[i].Open {
				smoothed[i].Low = smoothed[i].Open
			}
		}
		if smoothed[i].High < smoothed[i].Low {
			smoothed[i].High, smoothed[i].Low = bar.High, bar.Low
		}
	}
	return DetectAll(smoothed)
}
