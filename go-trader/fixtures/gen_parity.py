import json, sys, math
from pathlib import Path
sys.path.insert(0, '.')
import pandas as pd
from agents.chart_patterns import detect_chart_pattern, format_pattern_tag
from agents import entry_readiness as er
from core.indicators import compute_all_indicators

def _ohlc_from_closes(closes, wick=0.25):
    rows = []; prev = float(closes[0])
    for close in closes:
        close = float(close); open_px = prev
        rows.append({'open': open_px, 'high': max(open_px, close) + wick, 'low': min(open_px, close) - wick, 'close': close, 'volume': 100})
        prev = close
    return pd.DataFrame(rows)
def _interpolate(waypoints, steps=8):
    closes = []
    for start, end in zip(waypoints, waypoints[1:]):
        for i in range(steps):
            t = i / float(steps); closes.append(start + (end - start) * t)
    closes.append(float(waypoints[-1])); return closes
def _pad(closes, n=12, drift=0.0):
    last = float(closes[-1]); return list(closes) + [last + drift * (i + 1) for i in range(n)]
cases = {
 'head_shoulders': _ohlc_from_closes(_pad(_interpolate([100.0, 112.0, 104.0, 122.0, 104.0, 112.0, 103.0], steps=8), n=10, drift=-0.05)),
 'inverse_head_shoulders': _ohlc_from_closes(_pad(_interpolate([120.0, 108.0, 116.0, 98.0, 116.0, 108.0, 117.0], steps=8), n=10, drift=0.05)),
 'bull_flag': _ohlc_from_closes(_interpolate([100.0, 128.0], steps=28) + _interpolate([128.0, 124.5, 126.0, 123.8, 125.2], steps=5)[1:] + [124.8, 124.4, 124.9, 124.2]),
 'bear_flag': _ohlc_from_closes(_interpolate([130.0, 102.0], steps=28) + _interpolate([102.0, 105.5, 104.0, 106.2, 104.8], steps=5)[1:] + [105.2, 105.6, 105.1, 105.8]),
 'ascending_triangle': _ohlc_from_closes(_pad(_interpolate([100.0, 118.0, 106.0, 118.1, 109.0, 117.9, 112.0, 118.0, 114.5], steps=7), n=8, drift=0.02)),
 'descending_triangle': _ohlc_from_closes(_pad(_interpolate([120.0, 102.0, 114.0, 102.1, 111.0, 101.9, 108.0, 102.0, 105.5], steps=7), n=8, drift=-0.02)),
 'symmetrical_triangle': _ohlc_from_closes(_pad(_interpolate([100.0, 120.0, 102.0, 116.0, 106.0, 113.0, 108.5, 111.5, 109.5], steps=7), n=8, drift=0.0)),
 'flat': _ohlc_from_closes([100.0 + ((i % 3) - 1) * 0.05 for i in range(80)], wick=0.08),
}
out = {'patterns': {}, 'readiness': [], 'radar': []}
for name, df in cases.items():
    res = detect_chart_pattern(df)
    out['patterns'][name] = {'bars': df.to_dict(orient='records'), 'expected': res, 'tag': format_pattern_tag(res)}
    print(name, res)
# live bars from journal? use bridge via HTTP GET read-only
import urllib.request
for sym in ('XAUUSDc', 'BTCUSDc'):
    try:
        with urllib.request.urlopen(f'http://127.0.0.1:8000/api/mt5/bars?symbol={sym}&timeframe=M15', timeout=5) as r:
            payload = json.loads(r.read())
        bars = payload.get('bars') or []
        df = pd.DataFrame(bars).tail(250).reset_index(drop=True)
        snap = er.snapshot_from_df(df)
        scored = er.compute_strategy_readiness(snapshot=snap)
        framed = compute_all_indicators(df)
        pat = detect_chart_pattern(df)
        out['patterns']['live_' + sym] = {'bars': df.to_dict(orient='records'), 'expected': pat, 'tag': format_pattern_tag(pat), 'snapshot': snap, 'scored': scored,
            'full_last': {k: float(framed.iloc[-1][k]) for k in ('ema_20','ema_50','atr_14','rsi_14','close')}}
        print(sym, len(df), snap, scored.get('bias'), scored.get('readiness_pct'), pat)
    except Exception as e:
        print('live fail', sym, e)
Path('go-trader/fixtures/python_parity.json').write_text(json.dumps(out, ensure_ascii=True, indent=1, default=str), encoding='utf-8')
