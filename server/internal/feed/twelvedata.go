package feed

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"charts/internal/market"
)

// TwelveDataWS is the Twelve Data real-time price stream
// (docs/twelvedata-api.md). Only production runs it (plan D5): the key's plan
// allows 1 or 3 connections and one too many closes the oldest, so a second
// client anywhere would cut production's feed.
type TwelveDataWS struct {
	APIKey  string
	Symbols []string
	URL     string // default wss://ws.twelvedata.com/v1/quotes/price
	// Raw, if set, receives every message as it arrived (the recorder, D5).
	Raw func(recvMs int64, msg []byte)
	// Reconnected, if set, is called (in its own goroutine) when a new
	// session has subscribed after a lost one, with the time of the last
	// message before the loss: the host backfills that window over REST.
	Reconnected func(silentSince, back time.Time)

	lastMsg     atomic.Int64 // receive time of the latest message, Unix ms
	silentSince time.Time    // set when a session ends; used by the next one (Run's goroutine only)

	mu        sync.Mutex
	dayVolume map[string]float64
	status    TDStatus
}

// TDStatus is what /health reports about the upstream connection.
type TDStatus struct {
	Connected  bool      `json:"connected"`
	Since      time.Time `json:"since,omitzero"`
	Reconnects int       `json:"reconnects"`
	Subscribed []string  `json:"subscribed"`
	Failed     []string  `json:"failed"`
	LastError  string    `json:"last_error,omitempty"`
}

// Status returns a copy of the connection state.
func (w *TwelveDataWS) Status() TDStatus {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.status
	s.Subscribed = append([]string(nil), s.Subscribed...)
	s.Failed = append([]string(nil), s.Failed...)
	return s
}

// tdEvent covers every message of the price stream we read.
type tdEvent struct {
	Event     string   `json:"event"`
	Symbol    string   `json:"symbol"`
	Timestamp int64    `json:"timestamp"`
	Price     *float64 `json:"price"`
	DayVolume *float64 `json:"day_volume"`
	Status    string   `json:"status"`
	Message   string   `json:"message"`
	Success   []struct {
		Symbol string `json:"symbol"`
	} `json:"success"`
	Fails json.RawMessage `json:"fails"`
}

// Run keeps one connection open until ctx is done, reconnecting with
// backoff. It never holds two connections at once.
func (w *TwelveDataWS) Run(ctx context.Context, emit Emit) error {
	if w.APIKey == "" || len(w.Symbols) == 0 {
		return errors.New("twelvedata: no key or no symbols")
	}
	url := w.URL
	if url == "" {
		url = "wss://ws.twelvedata.com/v1/quotes/price"
	}
	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := w.session(ctx, url, emit)
		if w.silentSince.IsZero() {
			w.silentSince = started
			if last := w.lastMsg.Load(); last > 0 {
				w.silentSince = time.UnixMilli(last)
			}
		}
		w.mu.Lock()
		w.status.Connected = false
		if err != nil && ctx.Err() == nil {
			w.status.LastError = err.Error()
			w.status.Reconnects++
		}
		w.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		slog.Warn("twelvedata: stream closed", "err", err, "after", time.Since(started).Round(time.Second))
		if time.Since(started) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 30*time.Second)
	}
	return nil
}

func (w *TwelveDataWS) session(ctx context.Context, url string, emit Emit) error {
	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"X-TD-APIKEY": []string{w.APIKey}},
	})
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1 << 20)

	sub, _ := json.Marshal(map[string]any{
		"action": "subscribe",
		"params": map[string]string{"symbols": strings.Join(w.Symbols, ",")},
	})
	if err := conn.Write(ctx, websocket.MessageText, sub); err != nil {
		return err
	}
	w.mu.Lock()
	w.status.Connected = true
	w.status.Since = time.Now()
	w.mu.Unlock()
	if since := w.silentSince; !since.IsZero() {
		w.silentSince = time.Time{}
		if w.Reconnected != nil {
			go w.Reconnected(since, time.Now())
		}
	}

	// Heartbeat "every 10 seconds or so" (the docs).
	sctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case <-t.C:
				wctx, c := context.WithTimeout(sctx, 5*time.Second)
				err := conn.Write(wctx, websocket.MessageText, []byte(`{"action":"heartbeat"}`))
				c()
				if err != nil {
					conn.CloseNow()
					return
				}
			}
		}
	}()

	for {
		// Silence for 30 s on a heartbeat-kept connection means it is dead.
		rctx, c := context.WithTimeout(ctx, 30*time.Second)
		_, data, err := conn.Read(rctx)
		c()
		if err != nil {
			return err
		}
		recv := time.Now().UnixMilli()
		w.lastMsg.Store(recv)
		if w.Raw != nil {
			w.Raw(recv, data)
		}
		if t, ok := w.parse(data, recv); ok {
			emit(t)
		}
	}
}

// parse turns a price event into a tick and records subscription status.
func (w *TwelveDataWS) parse(data []byte, recv int64) (market.Tick, bool) {
	var e tdEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return market.Tick{}, false
	}
	switch e.Event {
	case "price":
		if e.Price == nil || e.Symbol == "" || e.Timestamp == 0 {
			return market.Tick{}, false
		}
		return market.Tick{
			Symbol: e.Symbol,
			TS:     e.Timestamp * 1000,
			Price:  *e.Price,
			Volume: w.volumeDelta(e.Symbol, e.DayVolume),
			Recv:   recv,
		}, true
	case "subscribe-status":
		var ok []string
		for _, s := range e.Success {
			ok = append(ok, s.Symbol)
		}
		var failed []string
		var fails []json.RawMessage
		if json.Unmarshal(e.Fails, &fails) == nil {
			for _, f := range fails {
				failed = append(failed, string(f))
			}
		}
		w.mu.Lock()
		w.status.Subscribed, w.status.Failed = ok, failed
		w.mu.Unlock()
		slog.Info("twelvedata: subscribed", "status", e.Status, "ok", ok, "failed", failed)
	default:
		if e.Status == "error" || e.Message != "" {
			slog.Warn("twelvedata: message", "event", e.Event, "status", e.Status, "message", e.Message)
		}
	}
	return market.Tick{}, false
}

// volumeDelta converts the cumulative day_volume of equities into per-tick
// volume. Without day_volume (crypto, FX) the volume is unknown, never zero.
func (w *TwelveDataWS) volumeDelta(symbol string, dayVolume *float64) float64 {
	if dayVolume == nil {
		return math.NaN()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dayVolume == nil {
		w.dayVolume = map[string]float64{}
	}
	last, seen := w.dayVolume[symbol]
	w.dayVolume[symbol] = *dayVolume
	switch {
	case !seen:
		return 0 // the first reading only sets the baseline
	case *dayVolume < last:
		return *dayVolume // a new session
	default:
		return *dayVolume - last
	}
}
