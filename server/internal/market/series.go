package market

import (
	"math"
	"sort"
)

// LateBars is how many closed bars a late tick may still update. A tick
// older than that is dropped and counted (Series.Dropped).
const LateBars = 2

// Series is the candle history of one symbol in one timeframe: closed bars in
// ascending order plus the forming bar. It is owned by one goroutine (the
// symbol actor, plan D6) and is not safe for concurrent use.
type Series struct {
	tf       TF
	volume   bool
	closed   []Bar
	spans    []span // per closed bar: times of its earliest and latest tick
	forming  Bar
	formSpan span
	has      bool
	max      int

	Dropped int // late ticks older than LateBars closed bars
}

// NewSeries returns an empty series. maxBars bounds the closed bars kept in
// memory; older ones are trimmed.
func NewSeries(tf TF, hasVolume bool, maxBars int) *Series {
	return &Series{tf: tf, volume: hasVolume, max: maxBars}
}

// TF returns the series' timeframe.
func (s *Series) TF() TF { return s.tf }

// span holds the times (Unix ms) of the earliest and latest tick applied to a
// bar. A bar loaded from history has loaded: its open came from the source
// and is never replaced, and any tick may set its close.
type span struct{ first, last int64 }

var loaded = span{first: math.MinInt64, last: 0}

// Seed replaces the series with history: closed bars (ascending) and,
// optionally, the forming bar (from Twelve Data's incomplete last bar).
func (s *Series) Seed(closed []Bar, forming *Bar) {
	s.closed = append(s.closed[:0], closed...)
	s.spans = make([]span, len(s.closed), cap(s.closed))
	for i := range s.spans {
		s.spans[i] = loaded
	}
	s.has = forming != nil
	if forming != nil {
		s.forming = *forming
		s.formSpan = loaded
	}
	s.trim()
}

// Apply merges one tick and returns the bar it changed: the forming bar, or a
// recently closed bar for a late tick. ok is false when the tick was dropped.
//
// Rules (golden vectors in testdata/aggregation):
//   - a bar opens at tf.Start of the tick time; a tick exactly on a boundary
//     opens the next bar;
//   - minutes without ticks produce no bar (a gap, not a flat bar);
//   - high, low and volume take every tick; close takes the tick with the
//     latest time, so an out-of-order tick never moves the close backwards;
//     open takes the tick with the earliest time (a loaded bar keeps its
//     open);
//   - a tick for one of the last LateBars closed bars updates that bar;
//     older ticks are dropped.
func (s *Series) Apply(ts int64, price, volume float64) (b Bar, ok bool) {
	open := s.tf.Start(floorDiv(ts, 1000))
	switch {
	case !s.has:
		s.start(open, ts, price, volume)
		return s.forming, true
	case open == s.forming.T:
		s.merge(&s.forming, &s.formSpan, ts, price, volume)
		return s.forming, true
	case open > s.forming.T:
		s.closed = append(s.closed, s.forming)
		s.spans = append(s.spans, s.formSpan)
		s.start(open, ts, price, volume)
		s.trim()
		return s.forming, true
	}
	n := len(s.closed)
	for i := n - 1; i >= 0 && i >= n-LateBars; i-- {
		if s.closed[i].T == open {
			s.merge(&s.closed[i], &s.spans[i], ts, price, volume)
			return s.closed[i], true
		}
	}
	s.Dropped++
	return Bar{}, false
}

// Upsert replaces or inserts a whole bar (reconciliation with REST, plan
// §4.2). A bar at or after the forming bar's open replaces the forming bar.
func (s *Series) Upsert(b Bar) {
	if !s.has || b.T >= s.forming.T {
		if s.has && b.T > s.forming.T {
			s.closed = append(s.closed, s.forming)
			s.spans = append(s.spans, s.formSpan)
		}
		s.forming, s.formSpan, s.has = b, loaded, true
		s.trim()
		return
	}
	i := sort.Search(len(s.closed), func(i int) bool { return s.closed[i].T >= b.T })
	if i < len(s.closed) && s.closed[i].T == b.T {
		s.closed[i] = b
		return
	}
	s.closed = append(s.closed, Bar{})
	copy(s.closed[i+1:], s.closed[i:])
	s.closed[i] = b
	s.spans = append(s.spans, loaded)
	copy(s.spans[i+1:], s.spans[i:])
	s.spans[i] = loaded
}

// Get returns the bar that opens at t, closed or forming.
func (s *Series) Get(t int64) (Bar, bool) {
	if s.has && s.forming.T == t {
		return s.forming, true
	}
	i := sort.Search(len(s.closed), func(i int) bool { return s.closed[i].T >= t })
	if i < len(s.closed) && s.closed[i].T == t {
		return s.closed[i], true
	}
	return Bar{}, false
}

// Within returns the first and last bars with from <= T < to, closed or
// forming; ok is false when there are none.
func (s *Series) Within(from, to int64) (first, last Bar, ok bool) {
	i := sort.Search(len(s.closed), func(i int) bool { return s.closed[i].T >= from })
	j := sort.Search(len(s.closed), func(i int) bool { return s.closed[i].T >= to })
	if i < j {
		first, last, ok = s.closed[i], s.closed[j-1], true
	}
	if s.has && s.forming.T >= from && s.forming.T < to {
		if !ok {
			first = s.forming
		}
		last, ok = s.forming, true
	}
	return first, last, ok
}

// Forming returns the forming bar, if any.
func (s *Series) Forming() (Bar, bool) { return s.forming, s.has }

// Len returns the number of closed bars held.
func (s *Series) Len() int { return len(s.closed) }

// Tail copies the last n closed bars into dst and returns it.
func (s *Series) Tail(dst []Bar, n int) []Bar {
	from := max(0, len(s.closed)-n)
	return append(dst, s.closed[from:]...)
}

// Range copies the closed bars with from <= T < to into dst and returns it.
func (s *Series) Range(dst []Bar, from, to int64) []Bar {
	i := sort.Search(len(s.closed), func(i int) bool { return s.closed[i].T >= from })
	j := sort.Search(len(s.closed), func(i int) bool { return s.closed[i].T >= to })
	return append(dst, s.closed[i:j]...)
}

// First returns the open time of the oldest closed bar held, or the forming
// bar's if there are none; ok is false for an empty series.
func (s *Series) First() (t int64, ok bool) {
	if len(s.closed) > 0 {
		return s.closed[0].T, true
	}
	return s.forming.T, s.has
}

func (s *Series) start(open, ts int64, price, volume float64) {
	v := NoVolume
	if s.volume {
		v = 0
		if !math.IsNaN(volume) {
			v = volume
		}
	}
	s.forming = Bar{T: open, O: price, H: price, L: price, C: price, V: v}
	s.formSpan = span{first: ts, last: ts}
	s.has = true
}

func (s *Series) merge(b *Bar, sp *span, ts int64, price, volume float64) {
	b.H = max(b.H, price)
	b.L = min(b.L, price)
	if ts < sp.first {
		b.O = price
		sp.first = ts
	}
	if ts >= sp.last {
		b.C = price
		sp.last = ts
	}
	if s.volume && !math.IsNaN(volume) {
		if math.IsNaN(b.V) {
			b.V = 0
		}
		b.V += volume
	}
}

func (s *Series) trim() {
	if s.max <= 0 || len(s.closed) <= s.max+s.max/4 {
		return
	}
	drop := len(s.closed) - s.max
	s.closed = append(s.closed[:0], s.closed[drop:]...)
	s.spans = append(s.spans[:0], s.spans[drop:]...)
}

// Book holds the series of every timeframe of one symbol.
type Book struct {
	Symbol    string
	HasVolume bool
	Series    [NumTF]*Series
}

// NewBook returns empty series for the whole ladder.
func NewBook(symbol string, hasVolume bool, maxBars int) *Book {
	b := &Book{Symbol: symbol, HasVolume: hasVolume}
	for _, tf := range All {
		b.Series[tf] = NewSeries(tf, hasVolume, maxBars)
	}
	return b
}

// Apply merges a tick into every timeframe and calls changed for each bar it
// changed, finest timeframe first.
func (b *Book) Apply(t Tick, changed func(tf TF, bar Bar)) {
	for _, tf := range All {
		if bar, ok := b.Series[tf].Apply(t.TS, t.Price, t.Volume); ok {
			changed(tf, bar)
		}
	}
}

// SeedFrom1m seeds every timeframe from 1-minute history plus, optionally,
// coarser history that ends where the 1-minute bars begin (hourly bars for
// the long view). Coarser timeframes are aggregated, so they agree exactly
// with the finer ones over the range both cover.
func (b *Book) SeedFrom1m(m1 []Bar, h1 []Bar) {
	for _, tf := range All {
		var bars []Bar
		switch {
		case tf == M1:
			bars = m1
		case tf < H1:
			bars = Aggregate(m1, tf)
		default:
			bars = Aggregate(append(append([]Bar(nil), h1...), Aggregate(m1, H1)...), tf)
		}
		var forming *Bar
		if n := len(bars); n > 0 {
			f := bars[n-1]
			forming = &f
			bars = bars[:n-1]
		}
		b.Series[tf].Seed(bars, forming)
	}
}
