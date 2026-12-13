# Twelve Data API reference (for the adapter)

Collected 2026-12-11 from Twelve Data's LLM docs (index: https://twelvedata.com/llms.txt). The JSON is copied verbatim from the docs; the prose is a summary. Verify against the live API in the first 15 minutes on Sunday (Phase 1).

## WebSocket: real-time price

Sources: `/docs/llms/websocket/ws-real-time-price.md`, `/docs/llms/websocket/websocket-getting-started.md`.

- **URL:** `wss://ws.twelvedata.com/v1/quotes/price?apikey=<key>`, or the same route with the header `X-TD-APIKEY: <key>`.
- **Limits:**
  - up to **3 connections per API key** (opening more closes the oldest);
  - up to **100 client events** (subscribe, unsubscribe, reset);
  - no limit on symbols per connection;
  - client messages up to 1 MB.
- **Plans:** Basic and Grow allow one connection and at most 8 symbols from the trial list. Pro, Venture and above allow any instrument.
- **Credits:** 1 WS credit per successfully subscribed symbol; REST API credits are not used.
- **Heartbeat:** send `{"action": "heartbeat"}` "every 10 seconds or so". The response is not stated.
- **Reset:** `{"action": "reset"}` drops all subscriptions.
- **Unsubscribe:** the subscribe format with `"action": "unsubscribe"`.

**Subscribe:**
```json
{
  "action": "subscribe",
  "params": {
    "symbols": "AAPL,RY,RY:TSX,EUR/USD,BTC/USD"
  }
}
```

**Extended subscribe:**
```json
{ "action": "subscribe",
  "params": {
    "symbols": [{
        "symbol": "AAPL",
        "exchange": "NASDAQ"
      }, {
        "symbol": "RY",
        "mic_code": "XNYS"
      }, {
        "symbol": "EUR/USD",
        "type": "Forex"
      }
]}}
```

**Subscribe status.** The shape of `fails` entries is not documented.
```json
{
  "event": "subscribe-status",
  "status": "ok",
  "success": [
    {"symbol":"AAPL","exchange":"NASDAQ","country":"United States","type":"Common Stock"},
    {"symbol":"BTC/USD","exchange":"FOREX","country":"","type":"Physical Currency"}
  ],
  "fails": []
}
```

**Price event:**
```json
{
  "event": "price",
  "symbol": "AAPL",
  "currency": "USD",
  "exchange": "NASDAQ",
  "type": "Common Stock",
  "timestamp": 1592249566,
  "price": 342.0157,
  "day_volume": 27631112
}
```

**With bid and ask** (where available):
```json
{
  "event": "price",
  "symbol": "XAU/USD",
  "currency": "USD",
  "currency_base": "Gold Spot",
  "currency_quote": "US Dollar",
  "type": "Physical Currency",
  "timestamp": 1647950462,
  "price": 1925.18,
  "bid": 1925.05,
  "ask": 1925.32
}
```

**Consequences for us:**
- **`timestamp` is Unix seconds** (1-second resolution). Bar bucketing uses it. Latency measurement (D15) cannot use it for the feed hop: measure from our server's receive time, and show feed age only at second resolution.
- **There is no per-trade volume, only `day_volume` (equities).** Bar volume is the delta of `day_volume` between ticks, reset at session start.
  - Crypto and FX may carry no volume at all, in the stream and in `time_series`. Only crypto trades on Sunday, so expect this case. Check it in the first 15 minutes.
  - A symbol without volume gets no volume pane, no VWAP and no volume-spike rule; insight reports a range spike instead (plan §4.2, "Symbols without volume").
  - If an exchange-qualified crypto symbol carries volume and the key allows it, prefer it for the demo symbols.
- **One upstream connection** serves all clients (D5), and **only production opens it.**
  - Basic and Grow allow one connection, the other plans three. One connection too many closes the oldest, with no error on the new one. A local server started with the real key would therefore cut production's feed.
  - The server records the raw feed itself. The standalone recorder of the first minutes is stopped in the first deploy.
  - Local development uses a replay file or the synthetic feed.
  - The standby connects only after the primary is gone.

## REST: time_series

Source: `/docs/llms/market-data/time-series.md`.

- **URL:** `GET https://api.twelvedata.com/time_series`, **1 credit per symbol**.
- **Required:** `symbol` (or `isin` / `figi` / `cusip`) and `interval`.
- **Intervals** (exact spelling): `1min, 5min, 15min, 30min, 45min, 1h, 2h, 4h, 8h, 1day, 1week, 1month`.
- **Useful parameters:**
  - `outputsize`: 1–**5000**, default 30, maximum when dates are set;
  - `start_date` / `end_date`: `2006-01-02` or `2006-01-02T15:04:05`;
  - `order`: `asc` / `desc`, default **desc** — always send `order=asc`;
  - `timezone`: `Exchange` by default, or `UTC`, or an IANA name. It applies to intraday only; for 1day, 1week and 1month the data is always in exchange local time;
  - `dp`: decimal places;
  - `adjust`: default `splits`;
  - `previous_close`;
  - `prepost`: Pro+, US equities intraday.

**Response:**
```json
{
    "meta": {
        "symbol": "AAPL",
        "interval": "1min",
        "currency": "USD",
        "exchange_timezone": "America/New_York",
        "exchange": "NASDAQ",
        "mic_code": "XNAS",
        "type": "Common Stock"
    },
    "values": [
        {
            "datetime": "2021-09-16 15:59:00",
            "open": "148.73500",
            "high": "148.86000",
            "low": "148.73000",
            "close": "148.85001",
            "volume": "624277"
        }
    ],
    "status": "ok"
}
```

**Consequences for us:**
- **Values are strings:** parse them into `float64`.
- **`datetime` is the bar open** in exchange local time, as `YYYY-MM-DD HH:MM:SS`, or a date for daily and longer bars.
  - Request `timezone=UTC` for intraday.
  - For daily and longer bars, convert using `meta.exchange_timezone`.
- **One tile = one request** with `outputsize=5000` (D7). A tile covers a fixed, time-aligned range (`start_date` / `end_date`), so its index never shifts when new bars arrive.
- **REST bars and our tick-built bars differ.** Twelve Data builds its bars from every trade; the stream is a sample of prices. Our closed bars are therefore replaced by the REST values (plan §4.2, "Reconciliation").

## REST: quote

Source: `/docs/llms/market-data/quote.md`.

- **URL:** `GET https://api.twelvedata.com/quote`, 1 credit per symbol.
- **Useful fields:** `timestamp` (int), `last_quote_at`, `open`, `high`, `low`, `close`, `volume`, `previous_close`, `change`, `percent_change` (all strings), `is_market_open` (bool), the `fifty_two_week` object, and `rolling_*` (crypto).

## Errors

Source: `/docs/llms/introduction.md`. Errors are `{code, message, status}`:

```json
{
  "code": 400,
  "message": "Invalid **interval** provided: 0.99min. Supported intervals: 1min, 5min, 15min, 30min, 45min, 1h, 2h, 4h, 8h, 1day, 1week, 1month",
  "status": "error"
}
```

| Code | Meaning |
|---|---|
| 400 | bad parameters |
| 401 | bad API key |
| 403 | plan lacks access |
| 404 | no data |
| 414 | input too long |
| 429 | rate limit — retry with backoff |
| 500 | server error |

A `null` field in a successful response is normal.

## Credits and rate limits

Source: `/pricing.md`.

**API credits per minute:**

| Plan | Credits per minute |
|---|---|
| Basic | **8** (and 800 per day) |
| Grow | 55 / 144 / 377 |
| Pro | 610 / 987 / 1,597 |
| Ultra | 2,584 / 4,181 / 10,946 |

**WS credits:** Basic and Grow 8 (trial symbols only); Pro 500–1,500; Ultra 2,500–10,000.

Usage can be checked with the `/api_usage` endpoint.

**Consequence for us:** the hackathon key's plan is unknown until Sunday. On a Basic-like key, **8 requests per minute** makes per-timeframe tile prefetching impossible. Contingency (§8 of the plan):
- a REST token bucket sized from the plan;
- prefer `1min` plus `1day` natively;
- aggregate 5m–4h locally from 1min (exact for UTC-aligned crypto and FX; check the session alignment for equities);
- prewarm the demo symbols early.

## Check in the first 15 minutes on Sunday

1. Ticks per second and the median gap per demo symbol, from the recording.
2. `day_volume` in `price` events; `volume` in `time_series` for the demo symbols.
3. The key's plan: REST credits per minute, WS credits, the connection limit (`/api_usage`).
4. Where `1day` and `1week` bars start for the demo symbols, and whether `time_series` returns the forming bar.
5. The answers to heartbeat and to a bad subscribe (`fails`).

Write the results into §2.1 of the plan.

## Not documented

- the JSON of `status` events and the responses to heartbeat, unsubscribe and reset;
- burst or per-second REST limits;
- the structure of `/api_usage`.

Other references: the OpenAPI spec at https://api.twelvedata.com/doc/swagger/openapi.json and the WebSocket Playground at https://twelvedata.com/account/websocket.
