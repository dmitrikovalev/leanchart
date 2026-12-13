package symbol

import (
	"context"
	"sort"
	"sync"
	"time"

	"charts/internal/market"
)

// Registry holds the actors of every known symbol and routes ticks to them.
type Registry struct {
	ctx context.Context

	mu     sync.RWMutex
	actors map[string]*Actor
	order  []string
	nextID uint32
	wg     sync.WaitGroup
}

// NewRegistry returns an empty registry. Actors stop when ctx is done.
func NewRegistry(ctx context.Context) *Registry {
	return &Registry{ctx: ctx, actors: make(map[string]*Actor)}
}

// MaxBars bounds the closed bars each timeframe keeps in memory.
const MaxBars = 50_000

// Add creates and starts the actor of a symbol with an already seeded book.
// Adding a symbol twice returns the existing actor.
func (r *Registry) Add(info Info, book *market.Book) *Actor {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.actors[info.Symbol]; ok {
		return a
	}
	if book == nil {
		book = market.NewBook(info.Symbol, info.HasVolume, MaxBars)
	}
	r.nextID++
	a := newActor(r.nextID, info, book)
	r.actors[info.Symbol] = a
	r.order = append(r.order, info.Symbol)
	r.wg.Go(func() { a.run(r.ctx) })
	return a
}

// Get returns the actor of a symbol, or nil.
func (r *Registry) Get(symbol string) *Actor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.actors[symbol]
}

// List returns every symbol: live first, then replay, then synthetic, each in
// the order added.
func (r *Registry) List() []Info {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Info, 0, len(r.order))
	for _, s := range r.order {
		out = append(out, r.actors[s].info)
	}
	rank := map[Kind]int{KindLive: 0, KindReplay: 1, KindSynthetic: 2}
	sort.SliceStable(out, func(i, j int) bool { return rank[out[i].Kind] < rank[out[j].Kind] })
	return out
}

// Stats returns the counters of every actor.
func (r *Registry) Stats(now time.Time) []Stats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Stats, 0, len(r.order))
	for _, s := range r.order {
		out = append(out, r.actors[s].Stats(now))
	}
	return out
}

// Route delivers a tick to its symbol's actor. Unknown symbols are ignored
// and reported as false. It blocks only if the actor's queue (65,536 ticks)
// is full, so a stalled actor slows its feed rather than losing ticks.
func (r *Registry) Route(t market.Tick) bool {
	a := r.Get(t.Symbol)
	if a == nil {
		return false
	}
	select {
	case a.ticks <- t:
		return true
	case <-r.ctx.Done():
		return false
	}
}

// Wait blocks until every actor has stopped (after ctx is done).
func (r *Registry) Wait() { r.wg.Wait() }
