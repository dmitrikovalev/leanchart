// Command server is the charts application: one binary that serves the web
// build, the WebSocket stream and the agent API.
//
// It follows the app contract in deploy/README.md: listen on $ADDR, answer
// GET /health with a JSON "version", serve WebSockets on /ws and exit within
// five seconds of SIGTERM.
//
// Environment:
//
//	ADDR       listen address, default 127.0.0.1:8080
//	SYNTH      "off" disables the synthetic SYNTH:* symbols (on by default)
//
// and the live feed settings of live.go (TWELVE_DATA_API_KEY, TD_SYMBOLS, …).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"charts/internal/api"
	"charts/internal/feed"
	"charts/internal/hub"
	"charts/internal/market"
	"charts/internal/symbol"
	"charts/internal/tools"
	"charts/internal/views"
	"charts/internal/watch"
	"charts/internal/web"
)

// version is set by deploy/build.sh (-X main.version=<commit>).
var version = "dev"

// shutdownTimeout stays well inside the unit's TimeoutStopSec=5.
const shutdownTimeout = 3 * time.Second

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Feeds and symbol actors outlive the signal until the clients are gone.
	feedCtx, stopFeeds := context.WithCancel(context.Background())
	defer stopFeeds()
	symbols := symbol.NewRegistry(feedCtx)
	lv := startLive(feedCtx, readLiveConfig(), symbols) // reads the env again: cheap
	defer lv.close()
	if os.Getenv("SYNTH") != "off" {
		startSynthetics(feedCtx, symbols)
	}
	var upstream func() any
	if lv.ws != nil {
		upstream = func() any { return lv.ws.Status() }
	}

	// Views, keys and annotations survive deploys (plan D13).
	cfg := readLiveConfig()
	statePath := filepath.Join(cfg.dataDir, "state.json")
	store := views.NewStore()
	if err := store.Load(statePath); err != nil {
		slog.Error("state not loaded", "path", statePath, "err", err)
	}
	watchesPath := filepath.Join(cfg.dataDir, "watches.json")
	watches := &watch.Engine{Symbols: symbols, Attribution: tools.Attribution, Fired: func(ev watch.Event) {
		// A firing shows in the view's Activity and as the agent's marker.
		who := views.Author{Kind: "agent", Name: ev.Agent, KeyID: ev.KeyID}
		price := ev.Bar.C
		t, _ := time.Parse(time.RFC3339, ev.Bar.T)
		at := t.Unix()
		label := strings.ReplaceAll(ev.Condition.Type, "_", " ")
		if ev.Condition.Level != nil {
			label += fmt.Sprintf(" %g", *ev.Condition.Level)
		}
		store.Annotate(ev.ViewID, who, views.Annotation{Type: "marker", Price: &price, T: &at,
			Label: "Watch: " + label, Reason: ev.Evidence})
	}}
	watches.KeyLive = store.KeyLive
	if err := watches.Load(watchesPath); err != nil {
		slog.Error("watches not loaded", "err", err)
	}
	go watches.Run(feedCtx)
	env := &tools.Env{Symbols: symbols, Views: store, Watches: watches}
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for range t.C {
			if err := store.Save(statePath); err != nil {
				slog.Warn("state not saved", "err", err)
			}
			watches.Save(watchesPath)
		}
	}()

	clients := hub.New(version, symbols, store)
	srv := &http.Server{
		Handler: api.New(api.Options{
			Version:  version,
			Started:  time.Now(),
			Hub:      clients,
			Symbols:  symbols,
			Tiles:    lv.store,
			Views:    store,
			Tools:    env,
			Upstream: upstream,
			Static:   web.Handler(),
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", ln.Addr().String(), "version", version)

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	stop() // a second signal ends the process at once

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	// Save first: the 5 s of TimeoutStopSec are for this (plan D13).
	if err := store.Save(statePath); err != nil {
		slog.Error("state not saved", "err", err)
	}
	if err := watches.Save(watchesPath); err != nil {
		slog.Error("watches not saved", "err", err)
	}
	clients.Close(shutdownCtx)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		srv.Close()
	}
	stopFeeds()
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// startSynthetics seeds and starts the SYNTH:* symbols (plan D4).
func startSynthetics(ctx context.Context, symbols *symbol.Registry) {
	now := time.Now()
	for _, s := range feed.DefaultSynthetics() {
		m1, h1 := s.History(now)
		book := market.NewBook(s.Symbol, true, symbol.MaxBars)
		book.SeedFrom1m(m1, h1)
		symbols.Add(symbol.Info{
			Symbol:      s.Symbol,
			Name:        s.Name,
			Kind:        symbol.KindSynthetic,
			HasVolume:   true,
			Precision:   s.Precision,
			Attribution: false,
		}, book)
		go func() {
			if err := s.Run(ctx, func(t market.Tick) { symbols.Route(t) }); err != nil {
				slog.Error("synthetic feed stopped", "symbol", s.Symbol, "err", err)
			}
		}()
	}
}
