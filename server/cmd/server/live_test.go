package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"charts/internal/market"
	"charts/internal/symbol"
)

const tdLayout = "2006-01-02 15:04:05"

// waitFor polls cond until it holds or 5 s pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSettlerMergesWindowsAndWaitsForTheLatest(t *testing.T) {
	var mu sync.Mutex
	got := map[string][]window{}
	var ranAt []time.Time
	s := &settler{delay: 150 * time.Millisecond, run: func(_ context.Context, sym string, w window) {
		mu.Lock()
		defer mu.Unlock()
		got[sym] = append(got[sym], w)
		ranAt = append(ranAt, time.Now())
	}}
	ran := func(n int) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return len(ranAt) == n }
	}
	ctx := context.Background()
	t0 := time.Now()
	s.add(ctx, "A", window{t0.Add(-3 * time.Minute), t0})
	s.add(ctx, "A", window{t0.Add(-5 * time.Minute), t0.Add(-time.Minute)}) // joins A's window
	s.add(ctx, "B", window{t0.Add(-2 * time.Minute), t0.Add(100 * time.Millisecond)})
	s.add(ctx, "C", window{t0, t0}) // empty: nothing to fetch
	waitFor(t, "the first pass", ran(2))

	mu.Lock()
	if len(got["A"]) != 1 || !got["A"][0].from.Equal(t0.Add(-5*time.Minute)) || !got["A"][0].to.Equal(t0) {
		t.Fatalf("A: %+v", got["A"])
	}
	if len(got["B"]) != 1 || len(got["C"]) != 0 {
		t.Fatalf("B %+v, C %+v", got["B"], got["C"])
	}
	// One pass, when B's later window had settled too.
	if early := ranAt[0].Sub(t0.Add(250 * time.Millisecond)); early < 0 {
		t.Fatalf("ran %v before the latest window settled", -early)
	}
	mu.Unlock()

	// A window after the pass starts a new one.
	s.add(ctx, "A", window{t0, t0.Add(time.Millisecond)})
	waitFor(t, "the second pass", ran(3))
	mu.Lock()
	defer mu.Unlock()
	if len(got["A"]) != 2 {
		t.Fatalf("A after the second pass: %+v", got["A"])
	}
}

// The seed comes from a REST that lags the live edge (the two minutes before
// the first live tick are missing, as on 2026-12-13 at 15:16). After the first
// live tick, the server fetches the minutes from the last seeded bar up to
// the first live minute, and not the live minute itself. Fakes only: no key,
// no Twelve Data (plan D5).
func TestFirstLiveTickRefetchesTheMinutesTheSeedMissed(t *testing.T) {
	const sym = "BTC/USD"
	tick := time.Now().Unix()
	live := tick - tick%60 // the first live minute
	bar := func(ts int64) map[string]string {
		p := float64(100 + (ts-live)/60)
		return map[string]string{
			"datetime": time.Unix(ts, 0).UTC().Format(tdLayout),
			"open":     fmt.Sprint(p), "high": fmt.Sprint(p + 1), "low": fmt.Sprint(p - 1), "close": fmt.Sprint(p + 0.5),
		}
	}

	var mu sync.Mutex
	var refetches [][2]time.Time
	rest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		values := []map[string]string{}
		switch {
		case q.Get("interval") == "1h":
		case q.Get("start_date") == "":
			// The seed: REST has not yet published live-2 and live-1.
			for ts := live - 10*60; ts <= live-3*60; ts += 60 {
				values = append(values, bar(ts))
			}
		default:
			from, err1 := time.Parse(tdLayout, q.Get("start_date"))
			to, err2 := time.Parse(tdLayout, q.Get("end_date"))
			if err1 != nil || err2 != nil {
				http.Error(w, "bad dates", http.StatusBadRequest)
				return
			}
			mu.Lock()
			refetches = append(refetches, [2]time.Time{from, to})
			mu.Unlock()
			// Settled now: every minute before the live one.
			for ts := live - 10*60; ts < live; ts += 60 {
				if ts >= from.Unix() && ts <= to.Unix() {
					values = append(values, bar(ts))
				}
			}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"meta":   map[string]string{"symbol": sym, "interval": q.Get("interval"), "exchange": "Coinbase Pro", "type": "Digital Currency"},
			"values": values, "status": "ok",
		})
	}))
	defer rest.Close()

	stream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		if _, _, err := c.Read(ctx); err != nil { // the subscribe message
			return
		}
		c.Write(ctx, websocket.MessageText, []byte(`{"event":"subscribe-status","status":"ok","success":[{"symbol":"BTC/USD"}],"fails":[]}`))
		c.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"event":"price","symbol":"BTC/USD","timestamp":%d,"price":200}`, tick))
		c.Read(ctx) // hold until the client goes
	}))
	defer stream.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	symbols := symbol.NewRegistry(ctx)
	cfg := liveConfig{
		key: "fake-key", symbols: []string{sym}, credits: 100,
		replayDir: filepath.Join(t.TempDir(), "replay"), dataDir: t.TempDir(), replaySpeed: 1,
		settle:  0, // the fake REST has settled at once
		restURL: rest.URL, wsURL: "ws" + strings.TrimPrefix(stream.URL, "http"),
	}
	l := startLive(ctx, cfg, symbols)
	defer l.close()

	m1 := func() (bars map[int64]market.Bar) {
		a := symbols.Get(sym)
		if a == nil {
			return nil
		}
		bars = map[int64]market.Bar{}
		a.Do(ctx, func(b *market.Book) {
			for ts := live - 10*60; ts <= live; ts += 60 {
				if x, ok := b.Series[market.M1].Get(ts); ok {
					bars[ts] = x
				}
			}
		})
		return bars
	}
	waitFor(t, "the missed minutes", func() bool {
		b := m1()
		_, a := b[live-2*60]
		_, c := b[live-60]
		_, d := b[live]
		return a && c && d
	})

	mu.Lock()
	defer mu.Unlock()
	if len(refetches) != 1 {
		t.Fatalf("refetches: %v", refetches)
	}
	// From the last seeded bar (it may have been forming when seeded) up to,
	// not including, the first live minute.
	if from, to := refetches[0][0].Unix(), refetches[0][1].Unix(); from != live-3*60 || to != live-1 {
		t.Fatalf("refetched [%d, %d], want [%d, %d]", from-live, to-live, -3*60, -1)
	}
	b := m1()
	if got := b[live-60]; got.O != 99 || got.C != 99.5 {
		t.Fatalf("live-1 min: %+v", got)
	}
	// The live minute is the stream's, untouched by REST.
	if got := b[live]; got.O != 200 || got.C != 200 {
		t.Fatalf("live minute: %+v", got)
	}
}
