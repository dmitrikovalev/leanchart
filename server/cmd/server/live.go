package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"charts/internal/feed"
	"charts/internal/market"
	"charts/internal/symbol"
	"charts/internal/tiles"
)

// liveConfig is read from the environment (/etc/charts/env in production).
//
//	TWELVE_DATA_API_KEY  the key; without it nothing connects to Twelve Data
//	TD_SYMBOLS           comma-separated symbols, e.g. "BTC/USD,ETH/USD"
//	TD_CREDITS_PER_MIN   REST budget, default 8 (a Basic key)
//	REPLAY_DIR           raw feed recordings, default /opt/charts/replay
//	DATA_DIR             tile cache and state, default /opt/charts/data
//	REPLAY_SPEED         speed of REPLAY:* symbols, default 10
type liveConfig struct {
	key         string
	symbols     []string
	credits     int
	replayDir   string
	dataDir     string
	replaySpeed float64

	// settle is how long after a minute closes Twelve Data's REST is trusted
	// to have it. On 2026-12-13 a seed at 15:16:20 still lacked BTC/USD's
	// 15:15 bar.
	settle time.Duration
	// Tests point these at fakes; empty means Twelve Data.
	restURL, wsURL string
}

func readLiveConfig() liveConfig {
	c := liveConfig{
		key:         os.Getenv("TWELVE_DATA_API_KEY"),
		credits:     8,
		replayDir:   envOr("REPLAY_DIR", "/opt/charts/replay"),
		dataDir:     envOr("DATA_DIR", "/opt/charts/data"),
		replaySpeed: 10,
		settle:      75 * time.Second,
	}
	for _, s := range strings.Split(os.Getenv("TD_SYMBOLS"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			c.symbols = append(c.symbols, s)
		}
	}
	if n, err := strconv.Atoi(os.Getenv("TD_CREDITS_PER_MIN")); err == nil && n > 0 {
		c.credits = n
	}
	if f, err := strconv.ParseFloat(os.Getenv("REPLAY_SPEED"), 64); err == nil && f > 0 {
		c.replaySpeed = f
	}
	return c
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// live holds what the live feed adds to the server.
type live struct {
	ws       *feed.TwelveDataWS
	rest     *feed.TwelveDataREST
	recorder *feed.Recorder
	store    *tiles.Store
	settler  *settler
}

// startLive seeds and starts the Twelve Data symbols, the recorder and the
// REPLAY:* twins. Only production has the key (plan D5).
func startLive(ctx context.Context, cfg liveConfig, symbols *symbol.Registry) *live {
	l := &live{}
	if cfg.key != "" && len(cfg.symbols) > 0 {
		l.rest = &feed.TwelveDataREST{APIKey: cfg.key, CreditsPerMinute: cfg.credits, BaseURL: cfg.restURL}
		l.settler = &settler{delay: cfg.settle, run: func(ctx context.Context, sym string, w window) {
			l.refetch(ctx, symbols, sym, w.from, w.to.Add(-time.Second))
		}}
		l.store = &tiles.Store{Dir: filepath.Join(cfg.dataDir, "tiles"), Fetch: l.fetchTile}
		if err := os.MkdirAll(l.store.Dir, 0o755); err != nil {
			slog.Warn("tile cache disabled", "err", err)
			l.store.Dir = ""
		}
		l.recorder = &feed.Recorder{Dir: cfg.replayDir, Prefix: "twelvedata"}
		if err := l.recorder.Start(); err != nil {
			slog.Warn("feed recorder disabled", "err", err)
			l.recorder = nil
		}
		l.ws = &feed.TwelveDataWS{APIKey: cfg.key, Symbols: cfg.symbols, URL: cfg.wsURL}
		l.ws.Reconnected = func(since, back time.Time) {
			// Up to the minute before the current one: the current minute is
			// still forming from live ticks, and REST's partial copy of it
			// would replace the live bar and lose the ticks since the reconnect.
			l.backfill(ctx, cfg.symbols, symbols, since, back.Truncate(time.Minute).Add(-time.Second))
			// REST may not have had the last silent minutes yet: fetch them
			// again once it has.
			for _, sym := range cfg.symbols {
				l.settler.add(ctx, sym, window{since.Truncate(time.Minute), back.Truncate(time.Minute)})
			}
		}
		if l.recorder != nil {
			l.ws.Raw = l.recorder.Write
		}
		go func() {
			// Seed first, so ticks merge into real history; then stream.
			seeded := map[string]int64{}
			for _, s := range cfg.symbols {
				if t, ok := l.seed(ctx, s, symbols); ok {
					seeded[s] = t
				}
			}
			// The seed ends a minute or more before the first live tick: REST
			// had not yet published the minutes that had just closed. Once it
			// has, fetch each symbol's minutes from its last seeded bar to its
			// first live one. Run calls emit from one goroutine.
			if err := l.ws.Run(ctx, func(t market.Tick) {
				if last, ok := seeded[t.Symbol]; ok {
					delete(seeded, t.Symbol)
					l.settler.add(ctx, t.Symbol, window{time.Unix(last, 0), time.UnixMilli(t.TS).Truncate(time.Minute)})
				}
				symbols.Route(t)
			}); err != nil {
				slog.Error("twelvedata stream", "err", err)
			}
		}()
	} else {
		slog.Info("no Twelve Data key or TD_SYMBOLS: live symbols off (plan D5)")
	}
	startReplay(ctx, cfg, symbols)
	return l
}

// seed loads 1-minute and hourly history and registers the symbol. It
// returns the open time of the last 1-minute bar, if there was one.
func (l *live) seed(ctx context.Context, sym string, symbols *symbol.Registry) (last int64, ok bool) {
	m1, err := l.rest.TimeSeries(ctx, feed.SeriesQuery{Symbol: sym, TF: market.M1, OutputSize: 5000})
	if err != nil {
		slog.Error("seed 1min", "symbol", sym, "err", err)
	}
	var h1 feed.SeriesResult
	if len(m1.Bars) > 0 {
		h1, err = l.rest.TimeSeries(ctx, feed.SeriesQuery{Symbol: sym, TF: market.H1, OutputSize: 5000,
			End: time.Unix(m1.Bars[0].T-1, 0)})
		if err != nil {
			slog.Error("seed 1h", "symbol", sym, "err", err)
		}
	}
	hasVolume := m1.HasVolume
	book := market.NewBook(sym, hasVolume, symbol.MaxBars)
	older := h1.Bars
	if len(m1.Bars) > 0 {
		first := market.H1.Start(m1.Bars[0].T)
		k := sort.Search(len(older), func(i int) bool { return older[i].T >= first })
		older = older[:k]
	}
	if !hasVolume {
		for i := range older {
			older[i].V = market.NoVolume
		}
	}
	book.SeedFrom1m(m1.Bars, older)
	name := sym
	if m1.Meta.Exchange != "" {
		name = sym + " · " + m1.Meta.Exchange
	}
	symbols.Add(symbol.Info{Symbol: sym, Name: name, Kind: symbol.KindLive, HasVolume: hasVolume,
		Precision: max(2, m1.Precision), Attribution: true}, book)
	slog.Info("seeded", "symbol", sym, "m1", len(m1.Bars), "h1", len(older), "volume", hasVolume)
	if n := len(m1.Bars); n > 0 {
		return m1.Bars[n-1].T, true
	}
	return 0, false
}

// backfill fetches the 1-minute bars of an upstream outage over REST and
// hands them to the symbols' actors, which send them to clients as late bars
// (chart-library-plan §4.9). One credit per symbol, through the same budget
// as every REST call (TD_CREDITS_PER_MIN); at most 5000 minutes back.
func (l *live) backfill(ctx context.Context, syms []string, symbols *symbol.Registry, since, back time.Time) {
	slog.Info("twelvedata: backfilling the outage", "from", since.UTC(), "to", back.UTC(), "symbols", len(syms))
	for _, sym := range syms {
		l.refetch(ctx, symbols, sym, since, back)
	}
}

// refetch replaces a symbol's 1-minute bars in [from, to] (inclusive, at most
// 5000 minutes back from to) with Twelve Data's: one credit.
func (l *live) refetch(ctx context.Context, symbols *symbol.Registry, sym string, from, to time.Time) {
	from = from.Truncate(time.Minute)
	if to.Sub(from) > 5000*time.Minute {
		from = to.Add(-5000 * time.Minute).Truncate(time.Minute)
	}
	a := symbols.Get(sym)
	if a == nil || to.Before(from) {
		return
	}
	r, err := l.rest.TimeSeries(ctx, feed.SeriesQuery{Symbol: sym, TF: market.M1, Start: from, End: to, OutputSize: 5000})
	if err != nil {
		slog.Warn("backfill", "symbol", sym, "err", err)
		return
	}
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	n, err := a.Backfill(dctx, r.Bars)
	cancel()
	slog.Info("backfilled", "symbol", sym, "from", from.UTC(), "to", to.UTC(), "bars", len(r.Bars), "changed", n, "err", err)
}

// window is a span of 1-minute bars, [from, to), to fetch again.
type window struct{ from, to time.Time }

// settler fetches windows of minutes again once REST has had delay to
// settle the last of them. A window added while others wait joins the same
// pass, merged with its symbol's: one REST call per symbol per pass, however
// often the stream reconnects.
type settler struct {
	delay time.Duration
	run   func(ctx context.Context, sym string, w window)

	mu      sync.Mutex
	pending map[string]window // non-empty while a pass waits
}

func (s *settler) add(ctx context.Context, sym string, w window) {
	if !w.to.After(w.from) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.pending[sym]; ok {
		w = window{minTime(old.from, w.from), maxTime(old.to, w.to)}
	}
	waiting := len(s.pending) > 0
	if s.pending == nil {
		s.pending = map[string]window{}
	}
	s.pending[sym] = w
	if !waiting {
		go s.wait(ctx)
	}
}

// wait runs the pending windows when the latest of them has settled.
func (s *settler) wait(ctx context.Context) {
	for {
		s.mu.Lock()
		due := time.Time{}
		for _, w := range s.pending {
			due = maxTime(due, w.to.Add(s.delay))
		}
		d := time.Until(due)
		if d <= 0 {
			batch := s.pending
			s.pending = nil
			s.mu.Unlock()
			syms := make([]string, 0, len(batch))
			for sym := range batch {
				syms = append(syms, sym)
			}
			sort.Strings(syms)
			for _, sym := range syms {
				slog.Info("twelvedata: fetching settled minutes again", "symbol", sym,
					"from", batch[sym].from.UTC(), "to", batch[sym].to.UTC())
				s.run(ctx, sym, batch[sym])
			}
			return
		}
		s.mu.Unlock()
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// fetchTile loads a tile range from Twelve Data. "No data" is an empty tile.
func (l *live) fetchTile(ctx context.Context, sym string, tf market.TF, from, to int64) ([]market.Bar, error) {
	r, err := l.rest.TimeSeries(ctx, feed.SeriesQuery{Symbol: sym, TF: tf, OutputSize: 5000,
		Start: time.Unix(from, 0), End: time.Unix(to-1, 0)})
	var apiErr *feed.APIError
	if errors.As(err, &apiErr) && (apiErr.Code == 400 || apiErr.Code == 404) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := r.Bars[:0]
	for _, b := range r.Bars {
		if b.T >= from && b.T < to {
			out = append(out, b)
		}
	}
	return out, nil
}

// close flushes the recording.
func (l *live) close() {
	if l.recorder != nil {
		l.recorder.Close()
	}
}

// startReplay registers REPLAY:<symbol> for the newest recording, if any
// (plan D4: a labelled twin with the attribution, never the live symbol).
func startReplay(ctx context.Context, cfg liveConfig, symbols *symbol.Registry) {
	files, _ := filepath.Glob(filepath.Join(cfg.replayDir, "twelvedata-*.jsonl"))
	if len(files) == 0 {
		return
	}
	sort.Strings(files)
	file := files[len(files)-1]
	// Today's file is still growing; a closed day replays the same each loop.
	if len(files) > 1 && strings.Contains(file, time.Now().UTC().Format("2006-01-02")) {
		if st, err := os.Stat(file); err == nil && st.Size() < 1<<20 {
			file = files[len(files)-2]
		}
	}
	// Load once, off the start path: the day's recording grows for hours and
	// /health must answer within the deploy's wait (review 2026-12-13). The
	// REPLAY:* symbols appear when it is read.
	go func() {
		rp := &feed.Replay{File: file, Speed: cfg.replaySpeed}
		ticks, err := rp.Load()
		if err != nil {
			slog.Warn("replay off", "file", file, "err", err)
			return
		}
		rp.Ticks = ticks
		lastPrice := map[string]float64{}
		for _, t := range ticks {
			lastPrice[t.Symbol] = t.Price
		}
		for s, p := range lastPrice {
			symbols.Add(symbol.Info{Symbol: feed.ReplayPrefix + s, Name: s + " (recorded)", Kind: symbol.KindReplay,
				HasVolume: false, Precision: precisionFor(p), Attribution: true}, nil)
		}
		slog.Info("replay on", "file", filepath.Base(file), "symbols", len(lastPrice), "ticks", len(ticks), "speed", cfg.replaySpeed)
		if err := rp.Run(ctx, func(t market.Tick) { symbols.Route(t) }); err != nil {
			slog.Error("replay", "err", err)
		}
	}()
}

// precisionFor guesses price decimals from the price's size (a replay has no
// REST metadata): 2 for 100 and up, 4 from 1, 6 below.
func precisionFor(p float64) int {
	switch {
	case p >= 100:
		return 2
	case p >= 1:
		return 4
	default:
		return 6
	}
}
