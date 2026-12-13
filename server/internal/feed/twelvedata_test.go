package feed

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charts/internal/market"
)

// Messages copied from docs/twelvedata-api.md.
const (
	priceAAPL = `{"event":"price","symbol":"AAPL","currency":"USD","exchange":"NASDAQ","type":"Common Stock","timestamp":1592249566,"price":342.0157,"day_volume":27631112}`
	priceXAU  = `{"event":"price","symbol":"XAU/USD","currency":"USD","currency_base":"Gold Spot","currency_quote":"US Dollar","type":"Physical Currency","timestamp":1647950462,"price":1925.18,"bid":1925.05,"ask":1925.32}`
	subStatus = `{"event":"subscribe-status","status":"ok","success":[{"symbol":"AAPL","exchange":"NASDAQ","country":"United States","type":"Common Stock"},{"symbol":"BTC/USD","exchange":"FOREX","country":"","type":"Physical Currency"}],"fails":[]}`
)

func TestParsePriceEvents(t *testing.T) {
	w := &TwelveDataWS{}
	tk, ok := w.parse([]byte(priceAAPL), 99)
	if !ok || tk.Symbol != "AAPL" || tk.TS != 1592249566000 || tk.Price != 342.0157 || tk.Volume != 0 || tk.Recv != 99 {
		t.Fatalf("first AAPL tick = %+v, %v (volume 0: the first day_volume is the baseline)", tk, ok)
	}
	tk, _ = w.parse([]byte(strings.Replace(priceAAPL, "27631112", "27631212", 1)), 100)
	if tk.Volume != 100 {
		t.Fatalf("volume delta = %v, want 100", tk.Volume)
	}
	tk, _ = w.parse([]byte(strings.Replace(priceAAPL, "27631112", "500", 1)), 101)
	if tk.Volume != 500 {
		t.Fatalf("new session volume = %v, want 500", tk.Volume)
	}
	tk, ok = w.parse([]byte(priceXAU), 1)
	if !ok || !math.IsNaN(tk.Volume) {
		t.Fatalf("XAU tick = %+v: no day_volume must mean unknown volume", tk)
	}
	if _, ok := w.parse([]byte(subStatus), 1); ok {
		t.Fatal("subscribe-status produced a tick")
	}
	if st := w.Status(); len(st.Subscribed) != 2 || st.Subscribed[1] != "BTC/USD" {
		t.Fatalf("status = %+v", st)
	}
	for _, bad := range []string{`not json`, `{"event":"price","symbol":"X"}`, `{"event":"heartbeat","status":"ok"}`} {
		if _, ok := w.parse([]byte(bad), 1); ok {
			t.Errorf("%s produced a tick", bad)
		}
	}
}

func TestParseTimeSeries(t *testing.T) {
	body := `{"meta":{"symbol":"AAPL","interval":"1min","currency":"USD","exchange_timezone":"America/New_York","exchange":"NASDAQ","mic_code":"XNAS","type":"Common Stock"},
	"values":[{"datetime":"2021-09-16 15:59:00","open":"148.73500","high":"148.86000","low":"148.73000","close":"148.85001","volume":"624277"}],"status":"ok"}`
	r, err := ParseTimeSeries([]byte(body), market.M1)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2021, 9, 16, 15, 59, 0, 0, time.UTC).Unix() // requested with timezone=UTC
	if len(r.Bars) != 1 || r.Bars[0].T != want || r.Bars[0].C != 148.85001 || r.Bars[0].V != 624277 || !r.HasVolume || r.Precision != 5 {
		t.Fatalf("parsed %+v", r)
	}

	crypto := `{"meta":{"symbol":"BTC/USD","interval":"1day","exchange_timezone":"UTC"},"values":[
	{"datetime":"2026-12-12","open":"46000.1","high":"47000","low":"45000","close":"46500.25","volume":"0"},
	{"datetime":"2026-12-13","open":"46500.25","high":"46600","low":"46400","close":"46590.85"}],"status":"ok"}`
	r, err = ParseTimeSeries([]byte(crypto), market.D1)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Bars) != 2 || r.HasVolume || !math.IsNaN(r.Bars[0].V) || r.Bars[1].T != time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC).Unix() || r.Precision != 2 {
		t.Fatalf("crypto daily %+v", r)
	}

	_, err = ParseTimeSeries([]byte(`{"code":400,"message":"Invalid **interval** provided","status":"error"}`), market.M1)
	if e, ok := err.(*APIError); !ok || e.Code != 400 {
		t.Fatalf("error = %v", err)
	}
}

func TestTimeSeriesRequestAndKeyFallback(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("apikey") == "" && r.Header.Get("Authorization") != "apikey secret" {
			w.Write([]byte(`{"code":401,"message":"bad key","status":"error"}`))
			return
		}
		if r.URL.Query().Get("apikey") == "" {
			// Pretend the header form is not accepted.
			w.Write([]byte(`{"code":401,"message":"bad key","status":"error"}`))
			return
		}
		w.Write([]byte(`{"meta":{"symbol":"BTC/USD"},"values":[{"datetime":"2026-12-13 12:12:00","open":"1","high":"2","low":"0.5","close":"1.5"}],"status":"ok"}`))
	}))
	defer srv.Close()
	c := &TwelveDataREST{APIKey: "secret", CreditsPerMinute: 100, BaseURL: srv.URL}
	r, err := c.TimeSeries(context.Background(), SeriesQuery{Symbol: "BTC/USD", TF: market.M5, OutputSize: 9000})
	if err != nil || len(r.Bars) != 1 || r.Bars[0].T != time.Date(2026, 12, 13, 12, 10, 0, 0, time.UTC).Unix() {
		t.Fatalf("result %+v, %v (bar snapped to its 5m open)", r, err)
	}
	if len(queries) != 2 || strings.Contains(queries[0], "secret") || !strings.Contains(queries[0], "interval=5min") ||
		!strings.Contains(queries[0], "outputsize=5000") || !strings.Contains(queries[0], "order=asc") || !strings.Contains(queries[0], "timezone=UTC") {
		t.Fatalf("queries %q", queries)
	}
}

func TestBucketLimitsRate(t *testing.T) {
	b := NewBucket(5, 100*time.Millisecond)
	start := time.Now()
	for range 10 {
		if err := b.Take(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Fatalf("10 tokens at 5 per 100 ms took %v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b2 := NewBucket(1, time.Hour)
	b2.Take(context.Background())
	if b2.Take(ctx) == nil {
		t.Fatal("Take on an empty bucket ignored a cancelled context")
	}
}

func TestRecorderThenReplay(t *testing.T) {
	dir := t.TempDir()
	rec := &Recorder{Dir: dir, Prefix: "twelvedata"}
	if err := rec.Start(); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 13, 12, 12, 0, 0, time.UTC).UnixMilli()
	for i := range 5 {
		msg := strings.Replace(strings.Replace(priceXAU, "1925.18", []string{"1925.10", "1925.20", "1925.30", "1925.40", "1925.50"}[i], 1), "1647950462", "1797163920", 1)
		rec.Write(base+int64(i)*100, []byte(msg))
	}
	rec.Write(base+600, []byte(subStatus))
	rec.Write(base+700, []byte("not json"))
	rec.Close()

	file := filepath.Join(dir, "twelvedata-2026-12-13.jsonl")
	data, err := os.ReadFile(file)
	if err != nil || strings.Count(string(data), "\n") != 7 {
		t.Fatalf("recording: %v\n%s", err, data)
	}

	rp := &Replay{File: file, Speed: 100}
	ticks, err := rp.Load()
	if err != nil || len(ticks) != 5 {
		t.Fatalf("loaded %d ticks: %v", len(ticks), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var got []market.Tick
	rp.Run(ctx, func(tk market.Tick) { got = append(got, tk) })
	if len(got) < 5 || got[0].Symbol != "REPLAY:XAU/USD" || got[4].Price != 1925.5 || got[0].TS < time.Now().Add(-time.Second).UnixMilli() {
		t.Fatalf("replayed %+v", got[:min(5, len(got))])
	}
}
