// Package watch checks agent-defined conditions (create_watch, plan §4.6,
// D23) and fans their firings out to listeners: the view's Activity, an
// attributed marker on the chart and the SSE stream of /api/events.
//
// Checks run in their own goroutine every 250 ms and read the symbol actors
// through Do, so they never sit on the hot path (plan D6). A watch fires once
// per crossing: the condition must be false on the previous observation and
// true on this one, and a fired watch rests for one bar of its timeframe.
package watch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"charts/internal/market"
	"charts/internal/symbol"
)

// Condition is create_watch's condition object.
type Condition struct {
	Type  string   `json:"type"` // close_below, close_above, cross_below, cross_above, range_breakout, volume_spike
	Level *float64 `json:"level,omitempty"`
	Low   *float64 `json:"low,omitempty"`
	High  *float64 `json:"high,omitempty"`
}

// Validate checks that the condition has the fields its type needs.
func (c Condition) Validate() error {
	switch c.Type {
	case "close_below", "close_above", "cross_below", "cross_above":
		if c.Level == nil {
			return fmt.Errorf("%s needs level", c.Type)
		}
	case "range_breakout":
		if c.Low == nil || c.High == nil || *c.Low >= *c.High {
			return errors.New("range_breakout needs low < high")
		}
	case "volume_spike":
	default:
		return errors.New("condition.type must be close_below, close_above, cross_below, cross_above, range_breakout or volume_spike")
	}
	return nil
}

// Watch is one condition on one symbol and timeframe.
type Watch struct {
	ID        string    `json:"id"`
	Symbol    string    `json:"symbol"`
	TF        string    `json:"tf"`
	Condition Condition `json:"condition"`
	Note      string    `json:"note,omitempty"`
	ViewID    string    `json:"view_id,omitempty"`
	KeyID     string    `json:"key_id,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	Created   int64     `json:"created"`
	Fired     int       `json:"fired"`

	last     *bool // the condition at the previous observation
	restTill int64 // Unix s
	lastBar  int64 // open time of the last closed bar checked
}

// Bar is a bar in an event, with ISO times.
type Bar struct {
	T string   `json:"t"`
	O float64  `json:"o"`
	H float64  `json:"h"`
	L float64  `json:"l"`
	C float64  `json:"c"`
	V *float64 `json:"v,omitempty"`
}

// Event is a firing, in the shape of tools/llm-eval/fixtures/tools/watch_event_w_1.json.
type Event struct {
	Event       string    `json:"event"` // "watch_fired"
	WatchID     string    `json:"watch_id"`
	Symbol      string    `json:"symbol"`
	TF          string    `json:"tf"`
	Condition   Condition `json:"condition"`
	Note        string    `json:"note,omitempty"`
	Bar         Bar       `json:"bar"`
	Price       float64   `json:"price"`
	AsOf        string    `json:"as_of"`
	Evidence    string    `json:"evidence"`
	Attribution string    `json:"attribution,omitempty"`
	DataSource  string    `json:"data_source,omitempty"`

	ViewID string `json:"view_id,omitempty"`
	KeyID  string `json:"-"`
	Agent  string `json:"-"`
}

// Engine holds the watches.
type Engine struct {
	Symbols     *symbol.Registry
	Attribution string
	// Fired is called for every firing (the view's activity and marker).
	Fired func(Event)
	// KeyLive reports whether a watch's key is still live. A revoked or
	// expired key's watches are dropped before they can fire (plan §4.8:
	// revoke stops the agent at once).
	KeyLive func(keyID string) bool

	saveMu  sync.Mutex
	mu      sync.Mutex
	watches map[string]*Watch
	subs    map[chan Event]string // channel -> key ID filter ("" = all of the caller's view)
}

const (
	maxWatches       = 500
	maxWatchesPerKey = 20
)

// Create adds a watch.
func (e *Engine) Create(w Watch) (Watch, error) {
	if err := w.Condition.Validate(); err != nil {
		return Watch{}, err
	}
	tf, ok := market.ParseTF(w.TF)
	if !ok || tf > market.D1 {
		return Watch{}, errors.New("tf must be one of 1m, 5m, 15m, 30m, 1h, 4h, 1D")
	}
	if e.Symbols.Get(w.Symbol) == nil {
		return Watch{}, fmt.Errorf("symbol %q is not available here", w.Symbol)
	}
	b := make([]byte, 6)
	rand.Read(b)
	w.ID = "w_" + hex.EncodeToString(b)
	w.TF = tf.String()
	w.Created = time.Now().Unix()
	if len([]rune(w.Note)) > 120 {
		w.Note = string([]rune(w.Note)[:120])
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.watches == nil {
		e.watches = map[string]*Watch{}
	}
	if len(e.watches) >= maxWatches {
		return Watch{}, errors.New("too many watches on this server")
	}
	if w.KeyID != "" {
		n := 0
		for _, x := range e.watches {
			if x.KeyID == w.KeyID {
				n++
			}
		}
		if n >= maxWatchesPerKey {
			return Watch{}, fmt.Errorf("this key has %d watches already; delete one first", maxWatchesPerKey)
		}
	}
	e.watches[w.ID] = &w
	return w, nil
}

// List returns the watches of a key ("" for all).
func (e *Engine) List(keyID string) []Watch {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Watch{}
	for _, w := range e.watches {
		if keyID == "" || w.KeyID == keyID {
			out = append(out, *w)
		}
	}
	slices.SortFunc(out, func(a, b Watch) int { return int(a.Created - b.Created) })
	return out
}

// Delete removes a watch of a key.
func (e *Engine) Delete(keyID, id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	w, ok := e.watches[id]
	if !ok || (keyID != "" && w.KeyID != keyID) {
		return false
	}
	delete(e.watches, id)
	return true
}

// Subscribe streams the events of one view (SSE). Cancel by calling the func.
func (e *Engine) Subscribe(viewID string) (<-chan Event, func()) {
	ch := make(chan Event, 32)
	e.mu.Lock()
	if e.subs == nil {
		e.subs = map[chan Event]string{}
	}
	e.subs[ch] = viewID
	e.mu.Unlock()
	return ch, func() {
		e.mu.Lock()
		delete(e.subs, ch)
		e.mu.Unlock()
	}
}

// Run checks the watches until ctx is done.
func (e *Engine) Run(ctx context.Context) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.check(ctx)
		}
	}
}

type observed struct {
	closed  []market.Bar // the last 22 closed bars
	forming market.Bar
	has     bool
}

func (e *Engine) check(ctx context.Context) {
	e.mu.Lock()
	groups := map[[2]string][]*Watch{}
	for id, w := range e.watches {
		if w.KeyID != "" && e.KeyLive != nil && !e.KeyLive(w.KeyID) {
			delete(e.watches, id)
			continue
		}
		k := [2]string{w.Symbol, w.TF}
		groups[k] = append(groups[k], w)
	}
	e.mu.Unlock()
	now := time.Now().Unix()
	var fired []Event
	for k, ws := range groups {
		a := e.Symbols.Get(k[0])
		tf, _ := market.ParseTF(k[1])
		if a == nil {
			continue
		}
		var ob observed
		cctx, cancel := context.WithTimeout(ctx, time.Second)
		err := a.Do(cctx, func(b *market.Book) {
			s := b.Series[tf]
			ob.closed = s.Tail(nil, 22)
			ob.forming, ob.has = s.Forming()
		})
		cancel()
		if err != nil || len(ob.closed) == 0 {
			continue
		}
		info := a.Info()
		e.mu.Lock()
		for _, w := range ws {
			if ev, ok := e.evaluate(w, ob, tf, now); ok {
				w.Fired++
				w.restTill = now + tf.Seconds()
				ev.WatchID, ev.Symbol, ev.TF, ev.Condition, ev.Note = w.ID, w.Symbol, w.TF, w.Condition, w.Note
				ev.ViewID, ev.KeyID, ev.Agent = w.ViewID, w.KeyID, w.Agent
				ev.Event = "watch_fired"
				ev.AsOf = time.Unix(now, 0).UTC().Format(time.RFC3339)
				if info.Attribution {
					ev.Attribution = e.Attribution
				} else {
					ev.DataSource = "synthetic: generated by this server, not market data"
				}
				fired = append(fired, ev)
			}
		}
		e.mu.Unlock()
	}
	for _, ev := range fired {
		if e.Fired != nil {
			e.Fired(ev)
		}
		e.mu.Lock()
		for ch, view := range e.subs {
			if view == "" || view == ev.ViewID {
				select {
				case ch <- ev:
				default: // a slow SSE reader loses events, never blocks the checks
				}
			}
		}
		e.mu.Unlock()
	}
}

// evaluate returns an event when w's condition became true now.
func (e *Engine) evaluate(w *Watch, ob observed, tf market.TF, now int64) (Event, bool) {
	lastClosed := ob.closed[len(ob.closed)-1]
	price := lastClosed.C
	if ob.has {
		price = ob.forming.C
	}
	c := w.Condition
	var cond bool
	var bar market.Bar
	var evidence string
	onClose := false
	switch c.Type {
	case "close_below", "close_above":
		onClose = true
		bar = lastClosed
		if c.Type == "close_below" {
			cond = bar.C < *c.Level
			evidence = fmt.Sprintf("%s bar closed %g below %g", tf, bar.C, *c.Level)
		} else {
			cond = bar.C > *c.Level
			evidence = fmt.Sprintf("%s bar closed %g above %g", tf, bar.C, *c.Level)
		}
	case "cross_below", "cross_above":
		bar = ob.forming
		if !ob.has {
			bar = lastClosed
		}
		if c.Type == "cross_below" {
			cond = price < *c.Level
			evidence = fmt.Sprintf("price %g crossed below %g", price, *c.Level)
		} else {
			cond = price > *c.Level
			evidence = fmt.Sprintf("price %g crossed above %g", price, *c.Level)
		}
	case "range_breakout":
		onClose = true
		bar = lastClosed
		cond = bar.C > *c.High || bar.C < *c.Low
		evidence = fmt.Sprintf("%s bar closed %g outside %g–%g", tf, bar.C, *c.Low, *c.High)
	case "volume_spike":
		onClose = true
		bar = lastClosed
		z, what := spike(ob.closed)
		cond = z > 2.5
		evidence = fmt.Sprintf("%s z-score %.1f against 20 bars", what, z)
	}
	if onClose {
		// Evaluate once per closed bar.
		if bar.T == w.lastBar {
			return Event{}, false
		}
		w.lastBar = bar.T
	}
	prev := w.last
	w.last = &cond
	// The first observation only sets the baseline: a watch created while
	// the condition already holds waits for the next crossing.
	if prev == nil || *prev || !cond || now < w.restTill {
		return Event{}, false
	}
	out := Event{Bar: Bar{T: time.Unix(bar.T, 0).UTC().Format(time.RFC3339), O: bar.O, H: bar.H, L: bar.L, C: bar.C}, Price: price, Evidence: evidence}
	if !math.IsNaN(bar.V) {
		v := bar.V
		out.Bar.V = &v
	}
	return out, true
}

// spike is the z-score of the last closed bar's volume (or true range when
// there is no volume) against the 20 before it, population σ.
func spike(bars []market.Bar) (float64, string) {
	// 20 bars of history plus the last one, each with a previous close.
	if len(bars) < 22 {
		return 0, "volume"
	}
	val := func(i int) float64 { return bars[i].V }
	what := "volume"
	if math.IsNaN(bars[len(bars)-1].V) {
		what = "true range"
		val = func(i int) float64 {
			b := bars[i]
			return max(b.H-b.L, math.Abs(b.H-bars[i-1].C), math.Abs(b.L-bars[i-1].C))
		}
	}
	n := len(bars)
	var sum, sq float64
	for i := n - 21; i < n-1; i++ {
		sum += val(i)
	}
	mean := sum / 20
	for i := n - 21; i < n-1; i++ {
		sq += (val(i) - mean) * (val(i) - mean)
	}
	sd := math.Sqrt(sq / 20)
	if sd == 0 {
		return 0, what
	}
	return (val(n-1) - mean) / sd, what
}

// Save and Load keep watches across deploys (plan D13).
func (e *Engine) Save(path string) error {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	data, err := json.Marshal(e.List(""))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (e *Engine) Load(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var ws []Watch
	if err := json.Unmarshal(data, &ws); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.watches == nil {
		e.watches = map[string]*Watch{}
	}
	for i := range ws {
		e.watches[ws[i].ID] = &ws[i]
	}
	return nil
}
