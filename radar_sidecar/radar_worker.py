"""X radar sidecar: RSS + external X handoff -> x_radar_signal.json.

Stdlib only. Failures are logged and skipped; the process stays up.
"""
from __future__ import annotations

import hashlib
import hmac
import json
import logging
import os
import re
import threading
import time
import urllib.error
import urllib.request
import xml.etree.ElementTree as ET
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Dict, Iterable, List, Optional, Tuple
from urllib.parse import urlparse

logging.basicConfig(level=logging.INFO, format="%(asctime)s [%(levelname)s] %(message)s")
logger = logging.getLogger("x_radar_sidecar")

FF_URL = "https://nfs.faireconomy.media/ff_calendar_thisweek.xml"
COINDESK_URL = "https://www.coindesk.com/arc/outboundfeeds/rss/"
USER_AGENT = "daytrad-x-radar-sidecar/1.0"
PAIRS = ("XAUUSDc", "BTCUSDc")
STATUS_RANK = {"normal": 0, "caution": 1, "pause": 2}
SEVERITY_RANK = {"none": 0, "low": 1, "medium": 2, "high": 3}
STATUS_FOR_SEVERITY = {"none": "normal", "low": "caution", "medium": "caution", "high": "pause"}
SEVERITY_FOR_STATUS = {"normal": "none", "caution": "medium", "pause": "high"}

XAU_KEYWORDS = ("fed", "fomc", "cpi", "nfp", "rate cut", "rate hike", "emergency", "war", "missile", "tariff", "gold")
BTC_KEYWORDS = ("sec", "etf", "hack", "exploit", "liquidation", "binance", "coinbase", "bitcoin")
PAUSE_KEYWORDS = {"emergency", "war", "missile", "rate hike", "hack", "exploit", "liquidation"}


def utc_now() -> datetime:
    return datetime.now(timezone.utc)


def iso_utc(moment: datetime) -> str:
    if moment.tzinfo is None:
        moment = moment.replace(tzinfo=timezone.utc)
    return moment.astimezone(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def journal_dir() -> Path:
    return Path(os.environ.get("X_RADAR_JOURNAL_DIR", "/app/journal_cent"))


def rss_interval_sec() -> int:
    try:
        return max(5, int(os.environ.get("X_RADAR_RSS_INTERVAL_SEC", "90")))
    except (TypeError, ValueError):
        return 90


def ttl_sec() -> int:
    try:
        return max(30, int(os.environ.get("X_RADAR_TTL_SEC", "900")))
    except (TypeError, ValueError):
        return 900


def webhook_cooldown_sec() -> int:
    try:
        return max(0, int(os.environ.get("X_RADAR_WEBHOOK_COOLDOWN_SEC", "1800")))
    except (TypeError, ValueError):
        return 1800


def empty_pair() -> Dict[str, str]:
    return {"status": "normal", "severity": "none", "source": "", "headline": "", "reason": ""}


def _local_tag(tag: str) -> str:
    return tag.rsplit("}", 1)[-1].lower()


def _child_text(element: ET.Element, name: str) -> str:
    wanted = name.lower()
    for child in list(element):
        if _local_tag(child.tag) == wanted:
            return (child.text or "").strip()
    return ""


def fetch_url(url: str, timeout: float = 15.0) -> str:
    request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
    with urllib.request.urlopen(request, timeout=timeout) as response:
        raw = response.read()
    return raw.decode("utf-8", errors="replace")


def parse_forexfactory_xml(xml_text: str) -> List[Dict[str, str]]:
    root = ET.fromstring(xml_text)
    events: List[Dict[str, str]] = []
    for element in root.iter():
        if _local_tag(element.tag) != "event":
            continue
        events.append(
            {
                "title": _child_text(element, "title"),
                "country": _child_text(element, "country"),
                "date": _child_text(element, "date"),
                "time": _child_text(element, "time"),
                "impact": _child_text(element, "impact"),
                "source": "forexfactory",
            }
        )
    return events


def parse_coindesk_rss(xml_text: str) -> List[Dict[str, str]]:
    root = ET.fromstring(xml_text)
    items: List[Dict[str, str]] = []
    for element in root.iter():
        if _local_tag(element.tag) != "item":
            continue
        items.append(
            {
                "title": _child_text(element, "title"),
                "pubDate": _child_text(element, "pubDate"),
                "link": _child_text(element, "link"),
                "description": _child_text(element, "description"),
                "source": "coindesk",
            }
        )
    return items


def _keyword_hits(text: str, keywords: Iterable[str]) -> List[str]:
    blob = f" {text.lower()} "
    hits = []
    for keyword in keywords:
        pattern = r"(?<![a-z0-9])" + re.escape(keyword.lower()) + r"(?![a-z0-9])"
        if re.search(pattern, blob):
            hits.append(keyword)
    return hits


def _classify_hits(hits: List[str]) -> Tuple[str, str]:
    if not hits:
        return "normal", "none"
    if any(hit in PAUSE_KEYWORDS for hit in hits):
        return "pause", "high"
    return "caution", "medium"


def classify_headline(headline: str, source: str = "") -> Dict[str, Dict[str, str]]:
    text = headline or ""
    result = {pair: empty_pair() for pair in PAIRS}
    xau_hits = _keyword_hits(text, XAU_KEYWORDS)
    btc_hits = _keyword_hits(text, BTC_KEYWORDS)
    if xau_hits:
        status, severity = _classify_hits(xau_hits)
        result["XAUUSDc"] = {
            "status": status,
            "severity": severity,
            "source": source,
            "headline": text,
            "reason": "keywords:" + ",".join(xau_hits),
        }
    if btc_hits:
        status, severity = _classify_hits(btc_hits)
        result["BTCUSDc"] = {
            "status": status,
            "severity": severity,
            "source": source,
            "headline": text,
            "reason": "keywords:" + ",".join(btc_hits),
        }
    return result


def classify_ff_event(event: Dict[str, str]) -> Dict[str, Dict[str, str]]:
    title = event.get("title") or ""
    country = (event.get("country") or "").upper()
    impact = (event.get("impact") or "").strip().lower()
    classified = classify_headline(title, source=event.get("source") or "forexfactory")
    if country == "USD" and impact == "high":
        classified["XAUUSDc"] = _stronger(
            classified["XAUUSDc"],
            {
                "status": "pause",
                "severity": "high",
                "source": "forexfactory",
                "headline": title,
                "reason": "high-impact USD event",
            },
        )
        classified["BTCUSDc"] = _stronger(
            classified["BTCUSDc"],
            {
                "status": "caution",
                "severity": "medium",
                "source": "forexfactory",
                "headline": title,
                "reason": "high-impact USD event",
            },
        )
    elif country == "USD" and impact == "medium":
        classified["XAUUSDc"] = _stronger(
            classified["XAUUSDc"],
            {
                "status": "caution",
                "severity": "medium",
                "source": "forexfactory",
                "headline": title,
                "reason": "medium-impact USD event",
            },
        )
    return classified


def _stronger(current: Dict[str, str], candidate: Dict[str, str]) -> Dict[str, str]:
    cur_rank = (
        STATUS_RANK.get(current.get("status") or "normal", 0),
        SEVERITY_RANK.get(current.get("severity") or "none", 0),
    )
    new_rank = (
        STATUS_RANK.get(candidate.get("status") or "normal", 0),
        SEVERITY_RANK.get(candidate.get("severity") or "none", 0),
    )
    return candidate if new_rank > cur_rank else current


def merge_pair_maps(maps: Iterable[Dict[str, Dict[str, str]]]) -> Dict[str, Dict[str, str]]:
    merged = {pair: empty_pair() for pair in PAIRS}
    for mapping in maps:
        for pair in PAIRS:
            candidate = mapping.get(pair) or empty_pair()
            merged[pair] = _stronger(merged[pair], candidate)
    return merged


def normalize_external_item(item: Dict[str, Any]) -> Dict[str, Dict[str, str]]:
    headline = str(item.get("headline") or item.get("title") or "")
    source = str(item.get("source") or "x_external")
    classified = classify_headline(headline, source=source)
    symbol = str(item.get("symbol") or "").upper().replace(" ", "")
    status = str(item.get("status") or "").lower()
    severity = str(item.get("severity") or "").lower()
    reason = str(item.get("reason") or "")
    pair = None
    if symbol in {"XAUUSDC", "XAUUSD", "XAU", "GOLD"}:
        pair = "XAUUSDc"
    elif symbol in {"BTCUSDC", "BTCUSD", "BTC", "BITCOIN"}:
        pair = "BTCUSDc"
    if pair and status in STATUS_RANK:
        if severity not in SEVERITY_RANK:
            severity = SEVERITY_FOR_STATUS.get(status, "none")
        classified[pair] = _stronger(
            classified[pair],
            {
                "status": status,
                "severity": severity,
                "source": source,
                "headline": headline,
                "reason": reason or f"external:{status}",
            },
        )
    elif pair and severity in SEVERITY_RANK and severity != "none":
        status = STATUS_FOR_SEVERITY.get(severity, "caution")
        classified[pair] = _stronger(
            classified[pair],
            {
                "status": status,
                "severity": severity,
                "source": source,
                "headline": headline,
                "reason": reason or f"external:{severity}",
            },
        )
    return classified


def load_external_feed(path: Path) -> List[Dict[str, Any]]:
    if not path.exists():
        return []
    try:
        payload = json.loads(path.read_text(encoding="utf-8"))
    except Exception as exc:
        logger.warning("external feed unreadable: %s", exc)
        return []
    if isinstance(payload, list):
        return [item for item in payload if isinstance(item, dict)]
    if isinstance(payload, dict):
        items = payload.get("items")
        if isinstance(items, list):
            return [item for item in items if isinstance(item, dict)]
        return [payload]
    return []


def build_signal(pairs: Dict[str, Dict[str, str]], now: Optional[datetime] = None, ttl: Optional[int] = None) -> Dict[str, Any]:
    moment = now or utc_now()
    lifetime = ttl if ttl is not None else ttl_sec()
    return {
        "updated_at": iso_utc(moment),
        "expires_at": iso_utc(moment + timedelta(seconds=lifetime)),
        "fail_open": True,
        "pairs": {pair: dict(pairs.get(pair) or empty_pair()) for pair in PAIRS},
    }


def atomic_write_json(path: Path, payload: Dict[str, Any]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp_path = path.with_suffix(path.suffix + ".tmp")
    tmp_path.write_text(json.dumps(payload, ensure_ascii=True, indent=2) + "\n", encoding="utf-8")
    os.replace(tmp_path, path)


def webhook_signature(secret: str, body: bytes) -> str:
    digest = hmac.new(secret.encode("utf-8"), body, hashlib.sha256).hexdigest()
    return f"sha256={digest}"


class RadarEngine:
    def __init__(self, root: Optional[Path] = None) -> None:
        self.root = Path(root) if root is not None else journal_dir()
        self.lock = threading.Lock()
        self.rss_maps: List[Dict[str, Dict[str, str]]] = []
        self.external_maps: List[Dict[str, Dict[str, str]]] = []
        self.feed_status: Dict[str, str] = {"forexfactory": "idle", "coindesk": "idle", "external": "idle"}
        self.last_signal: Dict[str, Any] = build_signal({pair: empty_pair() for pair in PAIRS})
        self.webhook_seen: Dict[str, float] = {}

    @property
    def signal_path(self) -> Path:
        return self.root / "x_radar_signal.json"

    @property
    def external_path(self) -> Path:
        return self.root / "x_external_feed.json"

    def poll_rss(self) -> None:
        maps: List[Dict[str, Dict[str, str]]] = []
        try:
            xml_text = fetch_url(FF_URL)
            for event in parse_forexfactory_xml(xml_text):
                maps.append(classify_ff_event(event))
            self.feed_status["forexfactory"] = "ok"
        except Exception as exc:
            self.feed_status["forexfactory"] = "error"
            logger.warning("ForexFactory RSS failed: %s", exc)
        try:
            xml_text = fetch_url(COINDESK_URL)
            for item in parse_coindesk_rss(xml_text):
                headline = " ".join(part for part in (item.get("title"), item.get("description")) if part)
                maps.append(classify_headline(headline, source="coindesk"))
            self.feed_status["coindesk"] = "ok"
        except Exception as exc:
            self.feed_status["coindesk"] = "error"
            logger.warning("CoinDesk RSS failed: %s", exc)
        with self.lock:
            self.rss_maps = maps

    def load_external_file(self) -> None:
        items = load_external_feed(self.external_path)
        maps = [normalize_external_item(item) for item in items]
        with self.lock:
            self.external_maps = maps
            self.feed_status["external"] = "ok" if items or self.external_path.exists() else "idle"

    def ingest_items(self, items: List[Dict[str, Any]]) -> int:
        maps = [normalize_external_item(item) for item in items if isinstance(item, dict)]
        with self.lock:
            self.external_maps.extend(maps)
            self.feed_status["external"] = "ok"
        self.recompute_and_write()
        return len(maps)

    def current_pairs(self) -> Dict[str, Dict[str, str]]:
        with self.lock:
            return merge_pair_maps(list(self.rss_maps) + list(self.external_maps))

    def recompute_and_write(self) -> Dict[str, Any]:
        pairs = self.current_pairs()
        signal = build_signal(pairs)
        atomic_write_json(self.signal_path, signal)
        with self.lock:
            self.last_signal = signal
        self.maybe_webhook(signal)
        return signal

    def maybe_webhook(self, signal: Dict[str, Any]) -> None:
        url = (os.environ.get("X_RADAR_WEBHOOK_URL") or "").strip()
        if not url:
            return
        now = time.time()
        cooldown = webhook_cooldown_sec()
        for pair, state in (signal.get("pairs") or {}).items():
            status = str((state or {}).get("status") or "")
            headline = str((state or {}).get("headline") or "")
            if status not in {"caution", "pause"} or not headline:
                continue
            last = self.webhook_seen.get(headline)
            if last is not None and (now - last) < cooldown:
                continue
            payload = {
                "pair": pair,
                "status": status,
                "severity": state.get("severity"),
                "headline": headline,
                "source": state.get("source"),
                "reason": state.get("reason"),
                "updated_at": signal.get("updated_at"),
            }
            body = json.dumps(payload, ensure_ascii=True).encode("utf-8")
            headers = {"Content-Type": "application/json", "User-Agent": USER_AGENT}
            secret = os.environ.get("X_RADAR_WEBHOOK_SECRET") or ""
            if secret:
                headers["X-Webhook-Signature"] = webhook_signature(secret, body)
                headers["Authorization"] = f"Bearer {secret}"
            request = urllib.request.Request(url, data=body, headers=headers, method="POST")
            try:
                with urllib.request.urlopen(request, timeout=15) as response:
                    response.read()
                self.webhook_seen[headline] = now
            except Exception as exc:
                logger.warning("webhook POST failed: %s", exc)

    def health(self) -> Dict[str, Any]:
        with self.lock:
            signal = dict(self.last_signal)
            feeds = dict(self.feed_status)
        return {
            "status": "ok",
            "service": "x_radar_sidecar",
            "updated_at": signal.get("updated_at"),
            "feeds": feeds,
        }

    def cycle(self) -> Dict[str, Any]:
        self.poll_rss()
        self.load_external_file()
        return self.recompute_and_write()


ENGINE = RadarEngine()


class RadarHandler(BaseHTTPRequestHandler):
    engine = ENGINE

    def log_message(self, format: str, *args: Any) -> None:
        logger.info("%s - " + format, self.address_string(), *args)

    def _send(self, code: int, payload: Dict[str, Any]) -> None:
        body = json.dumps(payload, ensure_ascii=True).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self) -> None:  # noqa: N802
        path = urlparse(self.path).path
        if path == "/health":
            self._send(200, self.engine.health())
            return
        self._send(404, {"status": "error", "reason": "not_found"})

    def do_POST(self) -> None:  # noqa: N802
        path = urlparse(self.path).path
        if path != "/ingest":
            self._send(404, {"status": "error", "reason": "not_found"})
            return
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length > 0 else b"{}"
        try:
            payload = json.loads(raw.decode("utf-8"))
        except Exception:
            self._send(400, {"status": "error", "reason": "invalid_json"})
            return
        if isinstance(payload, dict) and isinstance(payload.get("items"), list):
            items = [item for item in payload["items"] if isinstance(item, dict)]
        elif isinstance(payload, dict):
            items = [payload]
        elif isinstance(payload, list):
            items = [item for item in payload if isinstance(item, dict)]
        else:
            items = []
        count = self.engine.ingest_items(items)
        self._send(200, {"status": "ok", "ingested": count})


def start_http_server(engine: RadarEngine, host: str = "0.0.0.0", port: int = 8095) -> ThreadingHTTPServer:
    handler = type("BoundRadarHandler", (RadarHandler,), {"engine": engine})
    server = ThreadingHTTPServer((host, port), handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    return server


def main() -> None:
    engine = ENGINE
    engine.root = journal_dir()
    start_http_server(engine, "0.0.0.0", 8095)
    logger.info("x_radar_sidecar listening on 0.0.0.0:8095 journal=%s", engine.root)
    while True:
        try:
            engine.cycle()
        except Exception as exc:
            logger.warning("radar cycle failed: %s", exc)
        time.sleep(rss_interval_sec())


if __name__ == "__main__":
    main()
