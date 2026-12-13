package insight

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"charts/internal/indicators"
	"charts/internal/market"
)

// Params are the thresholds of the rules; zero fields take the defaults.
type Params struct {
	ZigzagK     float64 // a swing needs a reversal of ZigzagK·ATR (1.5)
	ClusterK    float64 // swing prices within ClusterK·ATR form one level (0.5)
	BreakK      float64 // a break goes beyond a level by more than BreakK·ATR (0.25)
	FalseBars   int     // a close back within FalseBars bars makes a breakout false (3)
	SpikeZ      float64 // z-score of a volume or range spike (2.5)
	SpikeWindow int     // bars a spike is measured against (20)
}

func (p Params) withDefaults() Params {
	def := func(v *float64, d float64) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&p.ZigzagK, 1.5)
	def(&p.ClusterK, 0.5)
	def(&p.BreakK, 0.25)
	def(&p.SpikeZ, 2.5)
	if p.FalseBars <= 0 {
		p.FalseBars = 3
	}
	if p.SpikeWindow <= 1 {
		p.SpikeWindow = 20
	}
	return p
}

const (
	atrPeriod = 14
	rsiPeriod = 14
	// A level needs this many touches before a break of it is an event, so a
	// new high above a single swing is not reported as a breakout.
	minEventTouches = 2
	// Divergence needs at least this RSI difference between the two swings.
	minDivergence = 2.0
	// Level strength decays with the bars since the last touch.
	recencyBars = 100.0
)

type swing struct {
	i     int     // bar of the extreme
	price float64 //
	high  bool
	conf  int    // bar at which the reversal confirmed it; -1 for the last, moving pivot
	lvl   *level // the level it belongs to
}

type level struct {
	price   float64
	touches []int // swing indices, in confirmation order
	last    int   // bar of the latest touch

	pending   int // bar of a close breakout still inside the FalseBars window, or -1
	pendDir   int // +1 up, -1 down
	pendEvent int // index of that breakout in analysis.events
}

type event struct {
	i     int
	typ   string
	lvl   *level
	price float64 // level price at the event
	text  string
}

// analysis is everything computed from one bar series.
type analysis struct {
	p      Params
	f      formatter
	tf     market.TF
	bars   []market.Bar
	fine   []market.Bar
	closed int // bars[:closed] are closed

	tr, atr, atrRaw   []float64 // atr fills ATR's warm-up with the mean true range so far
	ema20, ema50, rsi []float64
	macd              []indicators.MACDValue

	swings  []swing
	levels  []*level
	events  []event
	scratch []float64
}

// analyze runs the indicators, the zigzag, the level clustering and, for the
// closed bars from index from on, the events.
func analyze(bars, fine []market.Bar, closed int, f formatter, p Params, from int) *analysis {
	a := analyzeTrendOnly(bars, f, p)
	a.fine, a.closed = fine, closed
	a.rsi = indicators.RSISeries(nil, bars, rsiPeriod)
	a.macd = indicators.MACDSeries(nil, bars, 12, 26, 9)
	a.walk(max(from, 1))
	return a
}

// analyzeTrendOnly computes what the trend needs: ATR, EMAs and swings.
func analyzeTrendOnly(bars []market.Bar, f formatter, p Params) *analysis {
	n := len(bars)
	a := &analysis{p: p, f: f, tf: f.tf, bars: bars, closed: n}
	a.tr = indicators.TrueRangeSeries(nil, bars)
	a.atrRaw = indicators.ATRSeries(nil, bars, atrPeriod)
	a.atr = make([]float64, n)
	sum := 0.0
	for i := range bars {
		sum += a.tr[i]
		a.atr[i] = a.atrRaw[i]
		if math.IsNaN(a.atr[i]) {
			a.atr[i] = sum / float64(i+1)
		}
	}
	a.ema20 = indicators.EMASeries(nil, bars, 20)
	a.ema50 = indicators.EMASeries(nil, bars, 50)
	a.zigzag()
	return a
}

// ---------------------------------------------------------------------------
// Swings

func bullish(b market.Bar) bool { return b.C >= b.O }

// zigzag finds swing points: a high (low) is a swing once price reverses
// from it by at least ZigzagK·ATR. Inside one bar the order of high and low
// is taken from the bar's direction (a bearish bar made its high first).
// The last, still moving extreme is kept as an unconfirmed swing.
func (a *analysis) zigzag() {
	bars := a.bars
	if len(bars) == 0 {
		return
	}
	k := a.p.ZigzagK
	moved := func(d float64, i int) bool { return d > 0 && d >= k*a.atr[i] }
	push := func(i int, high bool, conf int) {
		price := bars[i].L
		if high {
			price = bars[i].H
		}
		a.swings = append(a.swings, swing{i: i, price: price, high: high, conf: conf})
	}
	dir, hi, lo := 0, 0, 0 // dir +1: tracking a high from the last low; -1: a low
	for i := 1; i < len(bars); i++ {
		b := bars[i]
		switch dir {
		case 0:
			if b.H > bars[hi].H {
				hi = i
			}
			if b.L < bars[lo].L {
				lo = i
			}
			if moved(bars[hi].H-bars[lo].L, i) {
				if lo < hi || (lo == hi && bullish(b)) {
					push(lo, false, i)
					dir = 1
				} else {
					push(hi, true, i)
					dir = -1
				}
			}
		case 1:
			if b.H > bars[hi].H {
				hi = i
				if !bullish(b) && moved(b.H-b.L, i) { // high, then the low of the same bar
					push(hi, true, i)
					dir, lo = -1, i
				}
				continue
			}
			if moved(bars[hi].H-b.L, i) {
				push(hi, true, i)
				dir, lo = -1, i
				if bullish(b) && moved(b.H-b.L, i) { // low, then the high of the same bar
					push(i, false, i)
					dir, hi = 1, i
				}
			}
		case -1:
			if b.L < bars[lo].L {
				lo = i
				if bullish(b) && moved(b.H-b.L, i) {
					push(lo, false, i)
					dir, hi = 1, i
				}
				continue
			}
			if moved(b.H-bars[lo].L, i) {
				push(lo, false, i)
				dir, hi = 1, i
				if !bullish(b) && moved(b.H-b.L, i) {
					push(i, true, i)
					dir, lo = -1, i
				}
			}
		}
	}
	switch dir {
	case 1:
		push(hi, true, -1)
	case -1:
		push(lo, false, -1)
	}
}

// ---------------------------------------------------------------------------
// Levels and events

// walk adds the swings to levels in the order they were confirmed and, for
// every closed bar from from on, checks the levels known before that bar
// (no look-ahead) and the spike rules. The unconfirmed last swing joins the
// levels at the end, so the description includes it as a touch.
func (a *analysis) walk(from int) {
	si := 0
	addConfirmed := func(before int) {
		for si < len(a.swings) && a.swings[si].conf >= 0 && a.swings[si].conf < before {
			a.addSwing(si)
			si++
		}
	}
	for i := from; i < a.closed; i++ {
		addConfirmed(i)
		a.checkLevels(i)
		a.checkSpike(i)
	}
	for ; si < len(a.swings); si++ {
		a.addSwing(si)
	}
	a.checkDivergences(from)
	a.dedupe()
}

func (a *analysis) addSwing(si int) {
	s := &a.swings[si]
	tol := a.p.ClusterK * a.atr[s.i]
	var best *level
	bestD := math.Inf(1)
	for _, l := range a.levels {
		if d := math.Abs(l.price - s.price); d < bestD {
			best, bestD = l, d
		}
	}
	if best == nil || bestD > tol {
		best = &level{pending: -1}
		a.levels = append(a.levels, best)
	}
	best.touches = append(best.touches, si)
	best.last = max(best.last, s.i)
	s.lvl = best
	if len(best.touches) == 1 {
		best.price = s.price
		return
	}
	// Several touches: the median price, moved to the roundest number within
	// 0.1·ATR (46,498 → 46,500), the way traders draw levels.
	a.scratch = a.scratch[:0]
	for _, t := range best.touches {
		a.scratch = append(a.scratch, a.swings[t].price)
	}
	slices.Sort(a.scratch)
	m := len(a.scratch)
	med := a.scratch[m/2]
	if m%2 == 0 {
		med = (a.scratch[m/2-1] + a.scratch[m/2]) / 2
	}
	best.price = snap(med, 0.1*a.atr[s.i])
}

// snap returns the multiple of the coarsest step (10^k or 5·10^k) within tol
// of x.
func snap(x, tol float64) float64 {
	if !(tol > 0) || !(x > 0) {
		return x
	}
	step := math.Pow(10, math.Ceil(math.Log10(x)))
	for range 40 {
		for _, s := range [...]float64{step, step / 2} {
			if r := math.Round(x/s) * s; math.Abs(r-x) <= tol {
				return r
			}
		}
		step /= 10
	}
	return x
}

func (a *analysis) add(e event) int {
	a.events = append(a.events, e)
	return len(a.events) - 1
}

// checkLevels applies the break rules of plan §4.6 to closed bar i:
//   - breakout: a close beyond the level by more than BreakK·ATR, coming from
//     the other side (one of the 3 previous closes was there);
//   - false breakout, wick form: the bar trades beyond by more than
//     BreakK·ATR and closes back on the side it came from;
//   - false breakout, close form: a breakout followed by a close back on the
//     original side within FalseBars bars; it replaces the breakout event.
func (a *analysis) checkLevels(i int) {
	if i < 1 {
		return
	}
	k := a.p.BreakK * a.atr[i]
	b, pc := a.bars[i], a.bars[i-1].C
	lo, hi := pc, pc
	for j := max(0, i-3); j < i; j++ {
		lo, hi = min(lo, a.bars[j].C), max(hi, a.bars[j].C)
	}
	for _, l := range a.levels {
		if len(l.touches) < minEventTouches {
			continue
		}
		lp := l.price
		if l.pending >= 0 {
			if (l.pendDir > 0 && b.C < lp) || (l.pendDir < 0 && b.C > lp) {
				a.falseByClose(l, i)
				continue
			}
			if i-l.pending >= a.p.FalseBars {
				l.pending = -1 // the breakout held
			}
		}
		switch {
		case b.C > lp+k && pc <= lp+k && lo <= lp:
			l.pending, l.pendDir = i, 1
			l.pendEvent = a.add(event{i: i, typ: BreakoutUp, lvl: l, price: lp, text: a.breakoutText(l, i, k)})
		case b.C < lp-k && pc >= lp-k && hi >= lp:
			l.pending, l.pendDir = i, -1
			l.pendEvent = a.add(event{i: i, typ: BreakoutDown, lvl: l, price: lp, text: a.breakoutText(l, i, k)})
		case b.H > lp+k && b.C < lp && pc < lp:
			a.add(event{i: i, typ: FalseBreakout, lvl: l, price: lp, text: a.wickText(l, i, k, true)})
		case b.L < lp-k && b.C > lp && pc > lp:
			a.add(event{i: i, typ: FalseBreakdown, lvl: l, price: lp, text: a.wickText(l, i, k, false)})
		}
	}
}

// falseByClose turns the pending breakout of l into a false breakout: the
// close at bar i went back to the original side.
func (a *analysis) falseByClose(l *level, i int) {
	e := &a.events[l.pendEvent]
	j, lp, f := e.i, e.price, a.f
	side, back := "above", "below"
	e.typ = FalseBreakout
	if l.pendDir < 0 {
		side, back = "below", "above"
		e.typ = FalseBreakdown
	}
	e.text = fmt.Sprintf("%s bar closed %s %s %s (over %s %s), back %s at %s (close %s)",
		f.when(a.bars[j].T), f.P(a.bars[j].C), side, f.P(lp), a.kATR(), f.I(a.p.BreakK*a.atr[j]),
		back, f.whenUTC(a.bars[i].T), f.P(a.bars[i].C))
	l.pending = -1
}

func (a *analysis) breakoutText(l *level, i int, k float64) string {
	f, b := a.f, a.bars[i]
	var times []string
	for _, t := range l.touches {
		if s := a.swings[t]; s.conf >= 0 && s.conf < i {
			times = append(times, f.when(a.bars[s.i].T))
		}
	}
	if len(times) > 3 {
		times = times[len(times)-3:]
	}
	side := "above"
	if b.C < l.price {
		side = "below"
	}
	text := fmt.Sprintf("%d prior touches of %s (%s bars); %s bar closed %s, more than %s (%s) %s it",
		len(times), f.P(l.price), strings.Join(times, ", "), f.when(b.T), f.P(b.C), a.kATR(), f.I(k), side)
	if m := a.volumeMultiple(i); m >= 1.5 {
		text += fmt.Sprintf(", on %sx the 20-bar average volume", f1(m))
	}
	return text
}

func (a *analysis) wickText(l *level, i int, k float64, up bool) string {
	f, b, lp := a.f, a.bars[i], l.price
	if text, ok := a.wickTextFine(lp, i, up); ok {
		return text
	}
	if up {
		return fmt.Sprintf("%s bar high %s, %s above %s (over %s %s), closed back below at %s",
			f.when(b.T), f.I(b.H), f.I(b.H-lp), f.P(lp), a.kATR(), f.I(k), f.I(b.C))
	}
	return fmt.Sprintf("%s bar low %s, %s below %s (over %s %s), closed back above at %s",
		f.when(b.T), f.I(b.L), f.I(lp-b.L), f.P(lp), a.kATR(), f.I(k), f.I(b.C))
}

// wickTextFine tells the break with minute times from the fine bars, as in
// testdata/insight: "broke 46,500 at 13:01 UTC, low 46,430.00 at 13:10, back
// above 46,500 from 13:36, bar closed 46,556.97".
func (a *analysis) wickTextFine(lp float64, i int, up bool) (string, bool) {
	b := a.bars[i]
	fine := a.fineIn(b.T, a.tf.Next(b.T))
	if len(fine) < 2 {
		return "", false
	}
	beyond := func(x market.Bar) bool { return x.L < lp }
	ext, word, back := 0, "low", "above"
	if up {
		beyond = func(x market.Bar) bool { return x.H > lp }
		word, back = "high", "below"
	}
	broke := -1
	for j, x := range fine {
		if broke < 0 && beyond(x) {
			broke = j
		}
		if (up && x.H > fine[ext].H) || (!up && x.L < fine[ext].L) {
			ext = j
		}
	}
	if broke < 0 {
		return "", false
	}
	extP := fine[ext].L
	if up {
		extP = fine[ext].H
	}
	f := a.f
	text := fmt.Sprintf("broke %s at %s UTC, %s %s at %s", f.P(lp), clock(fine[broke].T), word,
		f.I(extP), clock(fine[ext].T))
	// The first minute after the extreme from which price stayed back.
	from := len(fine)
	for from > ext+1 && !beyond(fine[from-1]) {
		from--
	}
	if from < len(fine) {
		text += fmt.Sprintf(", back %s %s from %s", back, f.P(lp), clock(fine[from].T))
	}
	unit := "bar"
	if a.tf == market.H1 {
		unit = "hour"
	}
	return text + ", " + unit + " closed " + f.I(b.C), true
}

func (a *analysis) fineIn(from, to int64) []market.Bar {
	i := sort.Search(len(a.fine), func(i int) bool { return a.fine[i].T >= from })
	j := sort.Search(len(a.fine), func(i int) bool { return a.fine[i].T >= to })
	return a.fine[i:j]
}

// window returns the mean and population σ of x(j) for j in [i-w, i), or
// ok == false if any value is undefined.
func window(i, w int, x func(int) float64) (mean, sd float64, ok bool) {
	sum := 0.0
	for j := i - w; j < i; j++ {
		v := x(j)
		if math.IsNaN(v) {
			return 0, 0, false
		}
		sum += v
	}
	mean = sum / float64(w)
	ss := 0.0
	for j := i - w; j < i; j++ {
		d := x(j) - mean
		ss += d * d
	}
	return mean, math.Sqrt(ss / float64(w)), true
}

func (a *analysis) volumeMultiple(i int) float64 {
	w := a.p.SpikeWindow
	if i < w || !market.HasVolume(a.bars[i].V) {
		return 0
	}
	mean, _, ok := window(i, w, func(j int) float64 { return a.bars[j].V })
	if !ok || mean <= 0 {
		return 0
	}
	return a.bars[i].V / mean
}

// checkSpike applies the spike rule to closed bar i: a z-score above SpikeZ
// against the previous SpikeWindow bars (population σ). A bar without volume
// is tested on its true range instead (range_spike).
func (a *analysis) checkSpike(i int) {
	w := a.p.SpikeWindow
	if i < w {
		return
	}
	b := a.bars[i]
	if market.HasVolume(b.V) {
		mean, sd, ok := window(i, w, func(j int) float64 { return a.bars[j].V })
		if !ok || !(sd > 0) || !(mean > 0) {
			return
		}
		if z := (b.V - mean) / sd; z > a.p.SpikeZ {
			a.add(event{i: i, typ: VolumeSpike, text: fmt.Sprintf("volume %s = %sx the %d-bar average (z=%s)",
				vol(b.V), f1(b.V/mean), w, f1(z))})
		}
		return
	}
	mean, sd, ok := window(i, w, func(j int) float64 { return a.tr[j] })
	if !ok || !(sd > 0) || !(mean > 0) {
		return
	}
	if z := (a.tr[i] - mean) / sd; z > a.p.SpikeZ {
		a.add(event{i: i, typ: RangeSpike, text: fmt.Sprintf("true range %s = %sx the %d-bar average (z=%s); no volume for this symbol",
			a.f.I(a.tr[i]), f1(a.tr[i]/mean), w, f1(z))})
	}
}

// checkDivergences compares RSI at consecutive swing highs (and lows) whose
// second swing is a closed bar from from on: a higher high with a lower RSI
// is bearish, a lower low with a higher RSI bullish.
func (a *analysis) checkDivergences(from int) {
	prev := [2]int{-1, -1} // last swing low, last swing high
	for si, s := range a.swings {
		if s.i >= a.closed {
			continue
		}
		side := 0
		if s.high {
			side = 1
		}
		if p := prev[side]; p >= 0 && s.i >= from {
			q := a.swings[p]
			r1, r2 := a.rsi[q.i], a.rsi[s.i]
			f := a.f
			switch {
			case math.IsNaN(r1) || math.IsNaN(r2):
			case s.high && s.price > q.price && r2 <= r1-minDivergence:
				a.add(event{i: s.i, typ: BearishDivergence, text: fmt.Sprintf(
					"higher high %s (%s) after %s (%s), RSI lower high %s vs %s",
					f.P(s.price), f.when(a.bars[s.i].T), f.P(q.price), f.when(a.bars[q.i].T), f1(r2), f1(r1))})
			case !s.high && s.price < q.price && r2 >= r1+minDivergence:
				a.add(event{i: s.i, typ: BullishDivergence, text: fmt.Sprintf(
					"lower low %s (%s) after %s (%s), RSI higher low %s vs %s",
					f.P(s.price), f.when(a.bars[s.i].T), f.P(q.price), f.when(a.bars[q.i].T), f1(r2), f1(r1))})
			}
		}
		prev[side] = si
	}
}

var eventRank = map[string]int{
	FalseBreakdown: 0, FalseBreakout: 0, BreakoutUp: 1, BreakoutDown: 1,
	BullishDivergence: 2, BearishDivergence: 2, VolumeSpike: 3, RangeSpike: 3,
}

// dedupe sorts the events newest first (by rank within a bar) and keeps one
// event per bar and type: the one on the level with the most touches.
func (a *analysis) dedupe() {
	touches := func(e event) int {
		if e.lvl == nil {
			return 0
		}
		return len(e.lvl.touches)
	}
	slices.SortStableFunc(a.events, func(x, y event) int {
		return cmp.Or(cmp.Compare(y.i, x.i), cmp.Compare(eventRank[x.typ], eventRank[y.typ]),
			cmp.Compare(x.typ, y.typ), cmp.Compare(touches(y), touches(x)))
	})
	a.events = slices.CompactFunc(a.events, func(x, y event) bool { return x.i == y.i && x.typ == y.typ })
}

// kATR names the break threshold, "0.25*ATR".
func (a *analysis) kATR() string {
	return strconv.FormatFloat(a.p.BreakK, 'f', -1, 64) + "*ATR"
}
