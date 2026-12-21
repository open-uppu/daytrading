"""X radar sidecar Phase 1: RSS parse, keywords, webhook, merge, fail-open notes."""
from __future__ import annotations

import hashlib
import hmac
import json
import sys
import threading
import urllib.request
from datetime import datetime, timedelta, timezone
from http.client import HTTPConnection
from pathlib import Path

from agents.entry_readiness import (
    emit_entry_readiness,
    format_readiness_log_line,
    read_x_radar_note,
    resolve_radar_signal_path,
)

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "radar_sidecar"))
import radar_worker  # noqa: E402


FF_XML = """<?xml version="1.0" encoding="utf-8"?>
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
"""

COINDESK_XML = """<?xml version="1.0" encoding="utf-8"?>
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
"""


def test_parse_forexfactory_and_coindesk_xml():
    events = radar_worker.parse_forexfactory_xml(FF_XML)
    assert len(events) == 2
    assert events[0]["title"] == "CPI m/m"
    assert events[0]["country"] == "USD"
    assert events[0]["impact"] == "High"
    items = radar_worker.parse_coindesk_rss(COINDESK_XML)
    assert len(items) == 1
    assert "Bitcoin ETF" in items[0]["title"]
    assert items[0]["pubDate"].startswith("Mon, 21 Dec 2026")
    assert items[0]["link"].endswith("/example")


def test_breaking_keyword_detection_for_gold_and_btc():
    gold = radar_worker.classify_headline("Fed emergency rate hike after missile attack", source="test")
    assert gold["XAUUSDc"]["status"] == "pause"
    assert gold["XAUUSDc"]["severity"] == "high"
    btc = radar_worker.classify_headline("Exchange hack triggers Bitcoin liquidation", source="test")
    assert btc["BTCUSDc"]["status"] == "pause"
    assert btc["BTCUSDc"]["severity"] == "high"
    calm = radar_worker.classify_headline("Local weather is mild today", source="test")
    assert calm["XAUUSDc"]["status"] == "normal"
    assert calm["BTCUSDc"]["status"] == "normal"
    ff = radar_worker.classify_ff_event(
        {"title": "CPI m/m", "country": "USD", "impact": "High", "source": "forexfactory"}
    )
    assert ff["XAUUSDc"]["status"] == "pause"


def test_webhook_hmac_and_headline_cooldown(tmp_path, monkeypatch):
    calls = []

    class _Resp:
        def read(self):
            return b"ok"

        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

    def fake_urlopen(request, timeout=15):
        calls.append(request)
        return _Resp()

    monkeypatch.setenv("X_RADAR_WEBHOOK_URL", "http://127.0.0.1:9/hook")
    monkeypatch.setenv("X_RADAR_WEBHOOK_SECRET", "radar-secret")
    monkeypatch.setenv("X_RADAR_WEBHOOK_COOLDOWN_SEC", "1800")
    monkeypatch.setattr(radar_worker.urllib.request, "urlopen", fake_urlopen)

    engine = radar_worker.RadarEngine(tmp_path)
    engine.ingest_items(
        [{"symbol": "XAUUSDc", "headline": "FOMC emergency gold halt", "source": "x", "status": "pause", "severity": "high"}]
    )
    assert len(calls) == 1
    request = calls[0]
    body = request.data
    expected = "sha256=" + hmac.new(b"radar-secret", body, hashlib.sha256).hexdigest()
    assert request.get_header("X-webhook-signature") == expected
    assert request.get_header("Authorization") == "Bearer radar-secret"

    engine.ingest_items(
        [{"symbol": "XAUUSDc", "headline": "FOMC emergency gold halt", "source": "x", "status": "pause", "severity": "high"}]
    )
    assert len(calls) == 1


def test_merge_rss_external_file_and_http_into_signal(tmp_path, monkeypatch):
    engine = radar_worker.RadarEngine(tmp_path)
    engine.rss_maps = [
        radar_worker.classify_ff_event(
            {"title": "CPI m/m", "country": "USD", "impact": "High", "source": "forexfactory"}
        )
    ]
    (tmp_path / "x_external_feed.json").write_text(
        json.dumps(
            {
                "items": [
                    {
                        "symbol": "BTCUSDc",
                        "headline": "Binance wallet exploit",
                        "source": "grok-bot",
                        "status": "pause",
                        "severity": "high",
                        "reason": "external x",
                    }
                ]
            }
        ),
        encoding="utf-8",
    )
    engine.load_external_file()
    signal = engine.recompute_and_write()
    assert signal["fail_open"] is True
    assert signal["pairs"]["XAUUSDc"]["status"] == "pause"
    assert signal["pairs"]["BTCUSDc"]["status"] == "pause"
    written = json.loads((tmp_path / "x_radar_signal.json").read_text(encoding="utf-8"))
    assert written["pairs"]["BTCUSDc"]["headline"] == "Binance wallet exploit"

    server = radar_worker.start_http_server(engine, host="127.0.0.1", port=0)
    try:
        port = server.server_address[1]
        conn = HTTPConnection("127.0.0.1", port, timeout=5)
        conn.request("GET", "/health")
        health = json.loads(conn.getresponse().read().decode("utf-8"))
        assert health["status"] == "ok"
        assert health["service"] == "x_radar_sidecar"
        payload = json.dumps(
            {"items": [{"symbol": "XAU", "headline": "Gold tariff shock", "source": "x", "status": "caution"}]}
        ).encode("utf-8")
        conn.request("POST", "/ingest", body=payload, headers={"Content-Type": "application/json"})
        ingested = json.loads(conn.getresponse().read().decode("utf-8"))
        assert ingested == {"status": "ok", "ingested": 1}
        merged = json.loads((tmp_path / "x_radar_signal.json").read_text(encoding="utf-8"))
        assert merged["pairs"]["XAUUSDc"]["status"] in {"caution", "pause"}
    finally:
        server.shutdown()
        server.server_close()


def _write_signal(path: Path, status: str, headline: str, expires_delta_sec: int) -> None:
    now = datetime.now(timezone.utc)
    payload = {
        "updated_at": now.replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "expires_at": (now + timedelta(seconds=expires_delta_sec)).replace(microsecond=0).isoformat().replace("+00:00", "Z"),
        "fail_open": True,
        "pairs": {
            "XAUUSDc": {
                "status": status,
                "severity": "high" if status == "pause" else "medium",
                "source": "test",
                "headline": headline,
                "reason": "test",
            },
            "BTCUSDc": {
                "status": "normal",
                "severity": "none",
                "source": "",
                "headline": "",
                "reason": "",
            },
        },
    }
    path.write_text(json.dumps(payload), encoding="utf-8")


def test_entry_readiness_radar_fail_open_and_active_note(tmp_path):
    specialist = tmp_path / "xauusd"
    specialist.mkdir()
    assert resolve_radar_signal_path(specialist) == tmp_path / "x_radar_signal.json"
    assert read_x_radar_note(specialist, "XAUUSD") is None

    signal_path = tmp_path / "x_radar_signal.json"
    signal_path.write_text("{not-json", encoding="utf-8")
    assert read_x_radar_note(specialist, "XAUUSDc") is None

    _write_signal(signal_path, "pause", "FOMC emergency gold halt", expires_delta_sec=-30)
    assert read_x_radar_note(specialist, "XAU") is None

    _write_signal(signal_path, "normal", "quiet", expires_delta_sec=600)
    assert read_x_radar_note(specialist, "XAUUSD") is None

    long_headline = "FOMC emergency gold halt " + ("x" * 80)
    _write_signal(signal_path, "caution", long_headline, expires_delta_sec=600)
    note = read_x_radar_note(specialist, "XAUUSDc")
    assert note is not None
    assert note.startswith("⚠ข่าวด่วน: ")
    assert len(note.split(": ", 1)[1]) <= 70

    line = format_readiness_log_line(
        symbol="XAUUSDc",
        bias="BUY",
        readiness_pct_value=57,
        passed_count=4,
        total_count=7,
        passed_conditions=["macro_trend"],
        missing_conditions=["mtf_cross"],
        decision="HOLD",
        radar_note=note,
    )
    assert note in line
    assert "\n" not in line

    record = emit_entry_readiness(
        journal_dir=specialist,
        symbol="XAUUSD",
        timeframe="M15",
        strategy="MTF_Momentum_Cross_D",
        snapshot={
            "close": 2650.0,
            "ema20": 2648.0,
            "ema50": 2640.0,
            "ema200": 2600.0,
            "prev_ema20": 2639.0,
            "prev_ema50": 2640.0,
            "rsi": 55.0,
            "atr": 8.0,
        },
        decision_result={"status": "WAITING_FOR_SETUP", "action": "HOLD", "reason": "Waiting for setup confirmation"},
    )
    assert record is not None
    stored = json.loads((tmp_path / "entry_readiness.jsonl").read_text(encoding="utf-8").splitlines()[-1])
    assert "radar_note" not in stored
    assert stored["passed_conditions"] == ["mtf_cross", "macro_trend", "rsi_confirm"]
