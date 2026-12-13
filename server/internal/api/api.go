// Package api wires the HTTP surface of the server: health, the WebSocket
// endpoint, market data for the browser and the embedded web build.
//
// Agent surfaces (REST tools, SSE, MCP at /mcp) are added in Phase 4 (plan
// §4.6). Every data-bearing response must carry the "attribution" field when
// the data is Twelve Data's (plan D20).
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"charts/internal/hub"
	"charts/internal/market"
	"charts/internal/symbol"
	"charts/internal/tiles"
	"charts/internal/tools"
	"charts/internal/views"
)

// Attribution is the wording required by Twelve Data (plan D20).
const Attribution = "Data provided by Twelve Data (https://twelvedata.com)"

// Options are the dependencies of the HTTP surface.
type Options struct {
	Version string
	Started time.Time
	Hub     *hub.Hub
	Symbols *symbol.Registry
	// Tiles serves history of live symbols from Twelve Data with a disk
	// cache; nil without a key (then every tile comes from the actors).
	Tiles *tiles.Store
	// Views and Tools are the agent API (plan §4.6, §4.8); nil disables it.
	Views *views.Store
	Tools *tools.Env
	// Upstream reports the Twelve Data connection in /health; may be nil.
	Upstream func() any
	// Static serves everything that is not an API route: the web build.
	Static http.Handler
}

// Health is the body of GET /health. deploy/deploy.sh waits for a 200 whose
// body contains the expected version.
type Health struct {
	Status   string         `json:"status"`
	Version  string         `json:"version"`
	Started  string         `json:"started"`
	Clients  int            `json:"clients"`
	Hub      hub.Stats      `json:"hub"`
	Feeds    []symbol.Stats `json:"feeds"`
	Upstream any            `json:"upstream,omitempty"`
}

// New returns the root handler.
func New(o Options) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		hs := o.Hub.Stats()
		var up any
		if o.Upstream != nil {
			up = o.Upstream()
		}
		writeJSON(w, http.StatusOK, Health{
			Upstream: up,
			Status:   "ok",
			Version:  o.Version,
			Started:  o.Started.UTC().Format(time.RFC3339),
			Clients:  hs.Clients,
			Hub:      hs,
			Feeds:    o.Symbols.Stats(time.Now()),
		})
	})
	mux.HandleFunc("GET /ws", o.Hub.ServeWS)
	mux.HandleFunc("GET /api/symbols", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"symbols":     o.Symbols.List(),
			"attribution": Attribution,
		})
	})
	mux.HandleFunc("GET /api/tiles", func(w http.ResponseWriter, r *http.Request) {
		serveTile(w, r, o.Symbols, o.Tiles)
	})

	// Unknown API paths answer in JSON and never fall through to the web app.
	notFound := func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
	mux.HandleFunc("/api/", notFound)
	mux.HandleFunc("/api", notFound)
	mux.HandleFunc("/mcp/", notFound)
	if o.Tools != nil && o.Views != nil {
		mountAgents(mux, o.Tools, o.Views)
	} else {
		mux.HandleFunc("/mcp", notFound)
	}

	mux.Handle("/", o.Static)
	return mux
}

// serveTile answers GET /api/tiles?s=<symbol>&tf=<tf>&i=<index> with one
// binary tile (package tiles). Closed bars come from the symbol's actor.
func serveTile(w http.ResponseWriter, r *http.Request, symbols *symbol.Registry, store *tiles.Store) {
	q := r.URL.Query()
	a := symbols.Get(q.Get("s"))
	tf, tfOK := market.ParseTF(q.Get("tf"))
	i, err := strconv.ParseInt(q.Get("i"), 10, 64)
	switch {
	case a == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown symbol"})
		return
	case !tfOK || err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tf and i are required"})
		return
	}
	from, to := market.TileSpan(tf, i)
	var bars []market.Bar
	var formingT int64
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	err = a.Do(ctx, func(b *market.Book) {
		s := b.Series[tf]
		bars = s.Range(nil, from, to)
		if f, ok := s.Forming(); ok {
			formingT = f.T
		}
	})
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "symbol busy"})
		return
	}
	info := a.Info()
	complete := formingT >= to
	if info.Kind == symbol.KindLive && store != nil {
		// REST is the reference for closed bars (plan §4.2); bars the actor
		// built after the last REST bar complete the range.
		rest, err := store.Get(ctx, info.Symbol, tf, i, complete)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "history unavailable"})
			return
		}
		lastREST := int64(-1 << 62)
		if len(rest) > 0 {
			lastREST = rest[len(rest)-1].T
		}
		merged := append([]market.Bar(nil), rest...)
		for _, b := range bars {
			if b.T > lastREST {
				merged = append(merged, b)
			}
		}
		bars = merged
	}
	t := tiles.Tile{From: from, To: to, Bars: bars}
	if info.HasVolume {
		t.Flags |= tiles.FlagVolume
	}
	if complete {
		t.Flags |= tiles.FlagComplete
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	// Synthetic history is regenerated on every start, and live closed bars
	// are still reconciled with REST (plan §4.2), so nothing is immutable yet.
	switch {
	case complete && info.Kind != symbol.KindSynthetic:
		w.Header().Set("Cache-Control", "public, max-age=300")
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	if info.Attribution {
		w.Header().Set("X-Attribution", Attribution)
	}
	w.Write(tiles.Encode(t))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
