// Package symbol runs one goroutine per symbol (plan D6). The actor owns the
// symbol's candles for the whole timeframe ladder, applies ticks to them and
// serialises each changed bar once for all subscribers.
package symbol

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"charts/internal/market"
)

// Kind tells where a symbol's data comes from (plan D4).
type Kind string

const (
	KindLive      Kind = "live"      // Twelve Data or the organizers' feed
	KindReplay    Kind = "replay"    // REPLAY:<symbol>, recorded Twelve Data ticks
	KindSynthetic Kind = "synthetic" // SYNTH:*, never shown as Twelve Data's
)

// Info describes a symbol to clients.
type Info struct {
	Symbol    string `json:"symbol"`
	Name      string `json:"name"`
	Kind      Kind   `json:"kind"`
	HasVolume bool   `json:"has_volume"`
	Precision int    `json:"precision"` // decimals of a price
	// Attribution is true when the data is Twelve Data's and the UI must show
	// the attribution (plan D20). False for SYNTH:* only.
	Attribution bool `json:"attribution"`
}

// Key is a conflation key: one stream (symbol, timeframe) and one bar. A
// subscriber keeps only the latest message per key, so intermediate updates
// of a bar may be dropped but the last update of every bar is delivered
// (plan D6).
type Key struct {
	Stream uint32
	T      int64
}

// Subscriber receives serialised messages. Both methods must not block.
type Subscriber interface {
	// Push queues msg under key, replacing an earlier message with the same key.
	Push(key Key, msg []byte)
	// PushOrdered queues msg after everything queued so far; never replaced.
	PushOrdered(msg []byte)
}

// SnapshotBars is the default number of closed bars in an attach snapshot.
const SnapshotBars = 500

// MaxSnapshotBars caps a client's request.
const MaxSnapshotBars = 5000

// ErrStopped is returned for requests to an actor that has stopped.
var ErrStopped = errors.New("symbol actor stopped")

// Actor owns one symbol.
type Actor struct {
	info  Info
	id    uint32
	book  *market.Book
	ticks chan market.Tick
	ops   chan func()
	done  chan struct{}

	subs   [market.NumTF][]Subscriber
	prefix [market.NumTF][]byte

	lastRecv atomic.Int64 // receive time of the last tick, Unix ms
	lastTS   atomic.Int64 // exchange time of the last tick, Unix ms
	count    atomic.Int64 // ticks applied
	dropped  atomic.Int64 // late ticks dropped by the series
	rate     rateMeter
}

func newActor(id uint32, info Info, book *market.Book) *Actor {
	a := &Actor{
		info:  info,
		id:    id,
		book:  book,
		ticks: make(chan market.Tick, 1<<16),
		ops:   make(chan func(), 256),
		done:  make(chan struct{}),
	}
	for _, tf := range market.All {
		p := []byte(`{"t":"bar","s":`)
		p = strconv.AppendQuote(p, info.Symbol)
		p = append(p, `,"tf":"`...)
		p = append(p, tf.String()...)
		p = append(p, `","b":`...)
		a.prefix[tf] = p
	}
	return a
}

// Info returns the symbol's description.
func (a *Actor) Info() Info { return a.info }

// Stream returns the conflation stream id of (this symbol, tf).
func (a *Actor) Stream(tf market.TF) uint32 { return a.id*16 + uint32(tf) }

func (a *Actor) run(ctx context.Context) {
	defer close(a.done)
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-a.ticks:
			a.apply(t)
		case op := <-a.ops:
			op()
		}
	}
}

func (a *Actor) apply(t market.Tick) {
	a.count.Add(1)
	a.rate.add(t.Recv)
	a.lastRecv.Store(t.Recv)
	a.lastTS.Store(t.TS)
	before := a.book.Series[market.M1].Dropped
	a.book.Apply(t, func(tf market.TF, b market.Bar) { a.publish(tf, b, t.TS, t.Recv, false) })
	if d := a.book.Series[market.M1].Dropped - before; d > 0 {
		a.dropped.Add(int64(d))
	}
}

// publish sends a whole bar to the subscribers of (symbol, tf), serialised
// once (plan D6). ts is the time (ms) of the tick behind it, srv the server
// receive time. backfill marks a bar that comes from history after an
// outage ("bf":1), so a client can merge it as history instead of taking it
// as a live update, and say so.
func (a *Actor) publish(tf market.TF, b market.Bar, ts, srv int64, backfill bool) {
	subs := a.subs[tf]
	if len(subs) == 0 {
		return
	}
	msg := make([]byte, 0, len(a.prefix[tf])+128)
	msg = append(msg, a.prefix[tf]...)
	msg = market.AppendBarJSON(msg, b)
	msg = append(msg, `,"ts":`...)
	msg = strconv.AppendInt(msg, ts, 10)
	msg = append(msg, `,"srv":`...)
	msg = strconv.AppendInt(msg, srv, 10)
	if backfill {
		msg = append(msg, `,"bf":1`...)
	}
	msg = append(msg, '}')
	key := Key{Stream: a.Stream(tf), T: b.T}
	for _, s := range subs {
		s.Push(key, msg)
	}
}

// Backfill upserts 1-minute bars fetched from REST after an outage of the
// upstream feed, merges them into the coarser bars they fall in, and sends
// every changed bar to subscribers as an ordinary bar message: clients take
// them as late bars and the gaps close (chart-library-plan §4.3 item 5,
// §4.9). It returns the number of 1-minute bars that changed.
//
// A coarser bar is merged, not rebuilt, because the 1-minute history may not
// cover its whole bucket: high and low widen, the volume grows by what the
// 1-minute bars gained, the close is the latest 1-minute bar's, and the open
// moves only when the backfill supplies the bucket's first minute.
func (a *Actor) Backfill(ctx context.Context, m1 []market.Bar) (int, error) {
	changed := 0
	err := a.Do(ctx, func(book *market.Book) {
		now := time.Now().UnixMilli()
		fine := book.Series[market.M1]
		for _, nb := range m1 {
			nb.T = market.M1.Start(nb.T)
			old, had := fine.Get(nb.T)
			if had && sameBar(old, nb) {
				continue
			}
			fine.Upsert(nb)
			changed++
			a.publish(market.M1, nb, nb.T*1000, now, true)
			dv := nb.V
			if had {
				dv = volumeDelta(old.V, nb.V)
			}
			for _, tf := range market.All[1:] {
				s := book.Series[tf]
				bucket := tf.Start(nb.T)
				cb, ok := s.Get(bucket)
				if !ok {
					cb = market.Bar{T: bucket, O: nb.O, H: nb.H, L: nb.L, C: nb.C, V: nb.V}
				} else {
					cb.H, cb.L = max(cb.H, nb.H), min(cb.L, nb.L)
					if !math.IsNaN(dv) {
						if math.IsNaN(cb.V) {
							cb.V = 0
						}
						cb.V += dv
					}
					first, last, _ := fine.Within(bucket, tf.Next(bucket))
					cb.C = last.C
					if first.T == bucket && nb.T == bucket {
						cb.O = nb.O
					}
				}
				s.Upsert(cb)
				a.publish(tf, cb, nb.T*1000, now, true)
			}
		}
	})
	return changed, err
}

func sameBar(a, b market.Bar) bool {
	eq := func(x, y float64) bool { return x == y || (math.IsNaN(x) && math.IsNaN(y)) }
	return a.T == b.T && eq(a.O, b.O) && eq(a.H, b.H) && eq(a.L, b.L) && eq(a.C, b.C) && eq(a.V, b.V)
}

// volumeDelta is what a bar's volume gained: NaN when neither has volume.
func volumeDelta(old, nv float64) float64 {
	switch {
	case math.IsNaN(nv):
		return math.NaN()
	case math.IsNaN(old):
		return nv
	default:
		return nv - old
	}
}

// Attach queues a snapshot of (symbol, tf) to sub and then subscribes it, in
// the actor's goroutine, so no update can reach sub before its snapshot. id
// is echoed in the snapshot. Attaching twice replaces the subscription.
func (a *Actor) Attach(ctx context.Context, sub Subscriber, tf market.TF, n int, id int64) error {
	if n <= 0 {
		n = SnapshotBars
	}
	n = min(n, MaxSnapshotBars)
	return a.Do(ctx, func(b *market.Book) {
		sub.PushOrdered(a.snapshot(tf, n, id))
		a.subs[tf] = remove(a.subs[tf], sub)
		a.subs[tf] = append(a.subs[tf], sub)
	})
}

// Detach removes sub from (symbol, tf); tf < 0 removes it from every timeframe.
// It does not wait for the actor.
func (a *Actor) Detach(sub Subscriber, tf int) {
	op := func() {
		for _, t := range market.All {
			if tf < 0 || int(t) == tf {
				a.subs[t] = remove(a.subs[t], sub)
			}
		}
	}
	select {
	case a.ops <- op:
	case <-a.done:
	}
}

// Do runs f in the actor's goroutine with exclusive access to the book and
// waits for it.
func (a *Actor) Do(ctx context.Context, f func(b *market.Book)) error {
	finished := make(chan struct{})
	op := func() {
		defer close(finished)
		f(a.book)
	}
	select {
	case a.ops <- op:
	case <-a.done:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case <-finished:
		return nil
	case <-a.done:
		return ErrStopped
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stats is a cheap, lock-free read of the actor's counters.
type Stats struct {
	Symbol       string  `json:"symbol"`
	Ticks        int64   `json:"ticks"`
	TicksPerSec  float64 `json:"ticks_per_sec"`
	LastTickAgeS float64 `json:"last_tick_age_s"` // -1 before the first tick
	Dropped      int64   `json:"late_ticks_dropped"`
}

// Stats reports the counters now.
func (a *Actor) Stats(now time.Time) Stats {
	age := -1.0
	if r := a.lastRecv.Load(); r > 0 {
		age = float64(now.UnixMilli()-r) / 1000
	}
	return Stats{
		Symbol:       a.info.Symbol,
		Ticks:        a.count.Load(),
		TicksPerSec:  a.rate.perSecond(now.UnixMilli()),
		LastTickAgeS: age,
		Dropped:      a.dropped.Load(),
	}
}

func (a *Actor) snapshot(tf market.TF, n int, id int64) []byte {
	s := a.book.Series[tf]
	bars := s.Tail(make([]market.Bar, 0, n), n)
	msg := make([]byte, 0, 256+len(bars)*60)
	msg = append(msg, `{"t":"snap","id":`...)
	msg = strconv.AppendInt(msg, id, 10)
	msg = append(msg, `,"s":`...)
	msg = strconv.AppendQuote(msg, a.info.Symbol)
	msg = append(msg, `,"tf":"`...)
	msg = append(msg, tf.String()...)
	msg = append(msg, `","bars":`...)
	msg = AppendColumns(msg, bars)
	msg = append(msg, `,"f":`...)
	if f, ok := s.Forming(); ok {
		msg = market.AppendBarJSON(msg, f)
	} else {
		msg = append(msg, "null"...)
	}
	msg = append(msg, `,"first":`...)
	first, _ := s.First()
	msg = strconv.AppendInt(msg, first, 10)
	msg = append(msg, `,"srv":`...)
	msg = strconv.AppendInt(msg, time.Now().UnixMilli(), 10)
	return append(msg, '}')
}

// AppendColumns appends bars as {"t":[…],"o":[…],"h":[…],"l":[…],"c":[…],"v":[…]},
// the column layout of the fixtures in tools/llm-eval and testdata/.
func AppendColumns(dst []byte, bars []market.Bar) []byte {
	cols := [...]struct {
		name string
		get  func(b *market.Bar) float64
	}{
		{"o", func(b *market.Bar) float64 { return b.O }},
		{"h", func(b *market.Bar) float64 { return b.H }},
		{"l", func(b *market.Bar) float64 { return b.L }},
		{"c", func(b *market.Bar) float64 { return b.C }},
		{"v", func(b *market.Bar) float64 { return b.V }},
	}
	dst = append(dst, `{"t":[`...)
	for i := range bars {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = strconv.AppendInt(dst, bars[i].T, 10)
	}
	dst = append(dst, ']')
	for _, c := range cols {
		dst = append(dst, `,"`...)
		dst = append(dst, c.name...)
		dst = append(dst, `":[`...)
		for i := range bars {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = market.AppendFloatJSON(dst, c.get(&bars[i]))
		}
		dst = append(dst, ']')
	}
	return append(dst, '}')
}

func remove(subs []Subscriber, s Subscriber) []Subscriber {
	for i, x := range subs {
		if x == s {
			// Build a new slice: a subscriber list handed out earlier must not
			// change under its reader.
			out := make([]Subscriber, 0, len(subs)-1)
			out = append(out, subs[:i]...)
			return append(out, subs[i+1:]...)
		}
	}
	return subs
}

// rateMeter counts events per second over the last few seconds.
type rateMeter struct {
	mu      sync.Mutex
	buckets [8]int64 // per second
	second  int64
}

func (r *rateMeter) add(atMs int64) {
	sec := atMs / 1000
	r.mu.Lock()
	r.advance(sec)
	r.buckets[sec%int64(len(r.buckets))]++
	r.mu.Unlock()
}

func (r *rateMeter) advance(sec int64) {
	if sec <= r.second {
		return
	}
	for s := max(r.second+1, sec-int64(len(r.buckets))+1); s <= sec; s++ {
		r.buckets[s%int64(len(r.buckets))] = 0
	}
	r.second = sec
}

// perSecond averages the last 5 complete seconds.
func (r *rateMeter) perSecond(nowMs int64) float64 {
	sec := nowMs / 1000
	r.mu.Lock()
	defer r.mu.Unlock()
	r.advance(sec)
	var sum int64
	for s := sec - 5; s < sec; s++ {
		sum += r.buckets[(s%int64(len(r.buckets))+int64(len(r.buckets)))%int64(len(r.buckets))]
	}
	return float64(sum) / 5
}
