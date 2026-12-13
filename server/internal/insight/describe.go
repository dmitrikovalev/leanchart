package insight

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"charts/internal/indicators"
	"charts/internal/market"
)

// Detail is the size of a description (plan §4.6): brief ~150 tokens,
// standard ~400, full ~1,500.
type Detail uint8

const (
	Standard Detail = iota
	Brief
	Full
)

// ParseDetail accepts "brief", "standard", "full" and "" (standard).
func ParseDetail(s string) (Detail, bool) {
	switch s {
	case "", "standard":
		return Standard, true
	case "brief":
		return Brief, true
	case "full":
		return Full, true
	}
	return Standard, false
}

func (d Detail) String() string { return [...]string{"standard", "brief", "full"}[d] }

// limits per detail: levels, events, events window (bars), range bars shown.
var limits = map[Detail]struct{ levels, events, window, bars int }{
	Brief:    {2, 0, 20, 0},
	Standard: {3, 3, 20, 8},
	Full:     {8, 12, 100, 48},
}

// Input is what Describe needs. Bars and Fine are read, never modified.
type Input struct {
	Symbol      string
	TF          market.TF
	Bars        []market.Bar // ascending; the last one may be forming
	Forming     bool         // the last bar is still forming (bar_complete false)
	AsOf        int64        // Unix seconds; 0 = the last bar's time
	Last        float64      // last price; 0 = the close of the last bar
	Precision   int          // price decimals (symbol.Info.Precision); <= 0 guesses from the bars
	Attribution string       // data credit for the response, "" for synthetic symbols (D4, D20)
	Detail      Detail
	Range       *Span // describe a period: events, bars, context and summary within [From, To)
	MTF         *MTF  // trends of other timeframes (MultiTimeframe), shown as "mtf"
	// Fine are optional 1-minute bars of at least the last day. They give the
	// exact day range and 24h change, and minute times for level touches and
	// for false breaks ("broke 46,500 at 13:01 UTC, low ... at 13:10").
	Fine   []market.Bar
	Day    indicators.Session // start of the trading day for the day's change; nil = 00:00 UTC
	Params Params
}

type prepared struct {
	in       Input
	a        *analysis
	f        formatter
	lim      struct{ levels, events, window, bars int }
	last     float64
	from, to int // event window [from, to) in bar indices
	tr       trendResult
}

func prepare(in Input) (*prepared, bool) {
	n := len(in.Bars)
	if n == 0 {
		return nil, false
	}
	closed := n
	if in.Forming {
		closed = n - 1
	}
	asOf := in.AsOf
	if asOf == 0 {
		asOf = in.Bars[n-1].T
	}
	prec := in.Precision
	if prec <= 0 {
		prec = guessPrecision(in.Bars)
	}
	pr := &prepared{in: in, f: formatter{prec: prec, asOf: asOf, tf: in.TF}, lim: limits[in.Detail]}
	pr.last = in.Last
	if pr.last == 0 {
		pr.last = in.Bars[n-1].C
	}
	pr.from, pr.to = max(0, closed-pr.lim.window), closed
	if in.Range != nil {
		idx := func(t Time) int {
			return sort.Search(n, func(i int) bool { return in.Bars[i].T >= int64(t) })
		}
		pr.from, pr.to = idx(in.Range.From), min(idx(in.Range.To), closed)
	}
	pr.a = analyze(in.Bars, in.Fine, closed, pr.f, in.Params.withDefaults(), pr.from)
	pr.tr = pr.a.trend(pr.last)
	return pr, true
}

// Describe returns layers 2 and 3 of plan §4.6 for one symbol and timeframe:
// trend, levels, momentum, volatility, events with evidence, the
// multi-timeframe view and a one-sentence summary. It is deterministic and
// uses no model.
func Describe(in Input) Chart {
	c := Chart{Symbol: in.Symbol, TF: in.TF.String(), AsOf: Time(in.AsOf), BarComplete: !in.Forming,
		Range: in.Range, Attribution: in.Attribution}
	pr, ok := prepare(in)
	if !ok {
		c.Summary = fmt.Sprintf("%s %s: no bars.", in.Symbol, in.TF)
		return c
	}
	a, f, n, d := pr.a, pr.f, len(in.Bars), in.Detail
	c.AsOf = Time(f.asOf)

	c.Price = pr.price()
	if d == Brief {
		c.Price = &Price{Last: c.Price.Last, ChgTodayPct: c.Price.ChgTodayPct, Chg24hPct: Opt(math.NaN()),
			DayHigh: Opt(math.NaN()), DayLow: Opt(math.NaN())}
	}
	if in.Range != nil && pr.to-pr.from <= pr.lim.bars {
		for _, b := range in.Bars[pr.from:pr.to] {
			c.Bars = append(c.Bars, Bar{T: Time(b.T), O: b.O, H: b.H, L: b.L, C: b.C, V: Opt(b.V)})
		}
	}
	c.Trend = a.trendOut(pr.tr, pr.last, d)

	picked := a.pickLevels(pr.last, pr.lim.levels)
	c.Levels = make([]Level, 0, len(picked))
	for _, l := range picked {
		c.Levels = append(c.Levels, a.levelOut(l, pr.last, d, d == Full))
	}

	rsi := a.rsi[n-1]
	m := a.macd[n-1]
	c.Momentum = &Momentum{RSI14: Opt(round(rsi, 2)), MACD: Opt(math.NaN()), MACDSignal: Opt(math.NaN()),
		MACDHist: Opt(math.NaN())}
	if d != Brief {
		c.Momentum.State = momentumState(rsi, m.Hist, pr.tr.dir)
		c.Momentum.MACD, c.Momentum.MACDSignal, c.Momentum.MACDHist = f.ind(m.MACD), f.ind(m.Signal), f.ind(m.Hist)
		c.Indicators = &Indicators{EMA20: f.ind(a.ema20[n-1]), EMA50: f.ind(a.ema50[n-1]),
			BBUpper: Opt(math.NaN()), BBLower: Opt(math.NaN()), VWAP: Opt(math.NaN())}
		if d == Full {
			bb := indicators.BollingerSeries(nil, in.Bars[max(0, n-20):], 20, 2)
			c.Indicators.BBUpper, c.Indicators.BBLower = f.ind(bb[len(bb)-1].Upper), f.ind(bb[len(bb)-1].Lower)
			if in.TF < market.D1 {
				day := in.Day
				if day == nil {
					day = indicators.UTCDay
				}
				start := sort.Search(n, func(i int) bool { return day(in.Bars[i].T) >= day(in.Bars[n-1].T) })
				vw := indicators.VWAPSeries(nil, in.Bars[start:], day)
				c.Indicators.VWAP = f.ind(vw[len(vw)-1])
			}
		}
		c.Volatility = a.volatility()
		c.Events = a.eventsOut(pr.from, pr.to, pr.lim.events)
	}
	if d == Full {
		for _, s := range a.swings[max(0, len(a.swings)-10):] {
			kind := "low"
			if s.high {
				kind = "high"
			}
			c.Swings = append(c.Swings, Swing{T: Time(a.bars[s.i].T), Kind: kind, Price: f.price(s.price), Confirmed: s.conf >= 0})
		}
	}
	if in.MTF != nil {
		c.MTF = *in.MTF
	}
	if !c.MTF.IsZero() {
		c.MTF.Set(in.TF, pr.tr.dir) // this timeframe's own trend, so the two agree
	}
	if in.Range != nil {
		c.Context = pr.context()
		c.Summary = pr.rangeSummary()
		if d != Full { // a period question: its bars and events, the rest is in the context
			c.Price, c.Trend, c.Levels, c.Momentum, c.Indicators, c.Volatility = nil, nil, nil, nil, nil, nil
		}
	} else {
		c.Summary = pr.summary(picked, c.MTF)
	}
	return c
}

// GetLevels returns the support and resistance levels near the last price,
// each with touches, strength and evidence (get_levels).
func GetLevels(in Input) LevelsReport {
	out := LevelsReport{Symbol: in.Symbol, TF: in.TF.String(), AsOf: Time(in.AsOf), Levels: []Level{},
		Attribution: in.Attribution}
	in.Detail = Standard
	pr, ok := prepare(in)
	if !ok {
		return out
	}
	out.AsOf = Time(pr.f.asOf)
	for _, l := range pr.a.pickLevels(pr.last, 6) {
		out.Levels = append(out.Levels, pr.a.levelOut(l, pr.last, Standard, true))
	}
	return out
}

// ---------------------------------------------------------------------------

func (pr *prepared) price() *Price {
	a, f, last := pr.a, pr.f, pr.last
	nan := Opt(math.NaN())
	p := &Price{Last: f.price(last), Chg24hPct: nan, ChgTodayPct: nan, DayHigh: nan, DayLow: nan}
	day := pr.in.Day
	if day == nil {
		day = indicators.UTCDay
	}
	ds := day(f.asOf)
	src, spacing := a.bars, pr.in.TF.Seconds()
	switch {
	case len(a.fine) > 1 && a.fine[0].T <= ds:
		src, spacing = a.fine, a.fine[1].T-a.fine[0].T
	case pr.in.TF > market.D1:
		return p
	}
	if i := sort.Search(len(src), func(i int) bool { return src[i].T >= ds }); i < len(src) {
		hi, lo := last, last
		for _, b := range src[i:] {
			hi, lo = max(hi, b.H), min(lo, b.L)
		}
		if open := src[i].O; open > 0 {
			p.ChgTodayPct = Opt(round((last/open-1)*100, 2))
		}
		p.DayHigh, p.DayLow = Opt(f.price(hi)), Opt(f.price(lo))
	}
	if ref := f.asOf - 86400; spacing <= 900 && len(src) > 0 && src[0].T <= ref {
		if j := sort.Search(len(src), func(i int) bool { return src[i].T >= ref }); j < len(src) && src[j].O > 0 {
			p.Chg24hPct = Opt(round((last/src[j].O-1)*100, 2))
		}
	}
	return p
}

func (a *analysis) volatility() *Volatility {
	n := len(a.bars)
	cur := a.atrRaw[n-1]
	v := &Volatility{ATR14: a.f.ind(cur), ATRPercentile: Opt(math.NaN())}
	if math.IsNaN(cur) {
		return v
	}
	count, below := 0, 0
	for _, x := range a.atrRaw {
		if !math.IsNaN(x) {
			count++
			if x <= cur {
				below++
			}
		}
	}
	v.ATRPercentileWindowBars = count
	v.ATRPercentile = Opt(math.Round(100 * float64(below) / float64(count)))
	return v
}

func momentumState(rsi, hist float64, dir string) string {
	switch {
	case math.IsNaN(rsi):
		return ""
	case rsi >= 70:
		return "overbought"
	case rsi <= 30:
		return "oversold"
	case dir == Up && hist < 0:
		return "pullback within uptrend"
	case dir == Down && hist > 0:
		return "bounce within downtrend"
	case hist < 0:
		return "bearish"
	case hist > 0:
		return "bullish"
	}
	return "neutral"
}

// ---------------------------------------------------------------------------
// Levels

// strength grows with touches (1 − 0.5^touches) and decays with the bars
// since the last touch (to 60% of that after a long time).
func (a *analysis) strength(l *level) float64 {
	age := float64(len(a.bars) - 1 - l.last)
	touch := 1 - math.Pow(0.5, float64(len(l.touches)))
	return round(touch*(0.6+0.4*math.Exp(-age/recencyBars)), 2)
}

// pickLevels returns up to maxN levels, nearest first: the nearest support
// and the nearest resistance, then the strongest of the others within
// 5·ATR of the last price.
func (a *analysis) pickLevels(last float64, maxN int) []*level {
	var sup, res *level
	for _, l := range a.levels {
		if l.price <= last {
			if sup == nil || l.price > sup.price {
				sup = l
			}
		} else if res == nil || l.price < res.price {
			res = l
		}
	}
	var out []*level
	for _, l := range []*level{sup, res} {
		if l != nil && len(out) < maxN {
			out = append(out, l)
		}
	}
	reach := 5 * a.atr[len(a.atr)-1]
	var rest []*level
	for _, l := range a.levels {
		if l != sup && l != res && math.Abs(l.price-last) <= reach {
			rest = append(rest, l)
		}
	}
	slices.SortStableFunc(rest, func(x, y *level) int {
		if d := a.strength(y) - a.strength(x); d != 0 {
			return int(sign(d))
		}
		return int(sign(math.Abs(x.price-last) - math.Abs(y.price-last)))
	})
	for _, l := range rest {
		if len(out) >= maxN {
			break
		}
		out = append(out, l)
	}
	slices.SortStableFunc(out, func(x, y *level) int {
		return int(sign(math.Abs(x.price-last) - math.Abs(y.price-last)))
	})
	return out
}

func kindOf(l *level, last float64) string {
	if l.price <= last {
		return "support"
	}
	return "resistance"
}

// touchTime is the minute of the extreme inside the touch bar when fine bars
// cover it, else the bar's open time.
func (a *analysis) touchTime(s swing) Time {
	b := a.bars[s.i]
	fine := a.fineIn(b.T, a.tf.Next(b.T))
	if len(fine) == 0 {
		return Time(b.T)
	}
	best := 0
	for j, x := range fine {
		if (s.high && x.H > fine[best].H) || (!s.high && x.L < fine[best].L) {
			best = j
		}
	}
	return Time(fine[best].T)
}

var eventWords = map[string]string{
	FalseBreakdown: "false breakdown", FalseBreakout: "false breakout",
	BreakoutUp: "breakout", BreakoutDown: "breakdown",
}

// levelOut renders a level; withTimes adds touched_at (full detail and
// get_levels; standard leaves it out for its token budget, the evidence has
// the times).
func (a *analysis) levelOut(l *level, last float64, d Detail, withTimes bool) Level {
	f := a.f
	out := Level{Price: f.price(l.price), Kind: kindOf(l, last), Touches: len(l.touches)}
	if d == Brief {
		return out
	}
	out.Strength = a.strength(l)
	touches := slices.Clone(l.touches)
	slices.SortFunc(touches, func(x, y int) int { return a.swings[x].i - a.swings[y].i })
	show := touches[max(0, len(touches)-map[Detail]int{Standard: 3, Full: 10}[d]):]
	allHigh, allLow := true, true
	for _, t := range touches {
		allHigh = allHigh && a.swings[t].high
		allLow = allLow && !a.swings[t].high
	}
	parts := make([]string, len(show))
	for k, t := range show {
		s := a.swings[t]
		if withTimes {
			out.TouchedAt = append(out.TouchedAt, a.touchTime(s))
		}
		note := ""
		for _, e := range a.events {
			if e.lvl == l && e.i == s.i && eventWords[e.typ] != "" {
				note = ", " + eventWords[e.typ]
				break
			}
		}
		word := ""
		if !allHigh && !allLow {
			word = map[bool]string{true: "high ", false: "low "}[s.high]
		}
		parts[k] = fmt.Sprintf("%s%s (%s bar%s)", word, f.P(s.price), f.when(a.bars[s.i].T), note)
	}
	var b strings.Builder
	switch {
	case allHigh && out.Kind == "support":
		b.WriteString("former resistance: ")
	case allLow && out.Kind == "resistance":
		b.WriteString("former support: ")
	}
	switch {
	case len(touches) == 1 && allHigh:
		b.WriteString("swing high ")
	case len(touches) == 1:
		b.WriteString("swing low ")
	case len(touches) > len(show):
		fmt.Fprintf(&b, "%d touches, last ", len(touches))
		fallthrough
	default:
		if allHigh {
			b.WriteString("highs ")
		} else if allLow {
			b.WriteString("lows ")
		}
	}
	b.WriteString(strings.Join(parts, ", "))
	for _, e := range a.events {
		if e.lvl == l && (e.typ == BreakoutUp || e.typ == BreakoutDown) {
			fmt.Fprintf(&b, "; broken at %s", f.whenUTC(a.bars[e.i].T))
			break
		}
	}
	out.Evidence = b.String()
	return out
}

func (a *analysis) eventsOut(from, to, limit int) []Event {
	out := []Event{}
	for _, e := range a.events {
		if len(out) >= limit {
			break
		}
		if e.i < from || e.i >= to {
			continue
		}
		lv := Opt(math.NaN())
		if e.lvl != nil {
			lv = Opt(a.f.price(e.price))
		}
		out = append(out, Event{T: Time(a.bars[e.i].T), Type: e.typ, Level: lv, Evidence: e.text})
	}
	return out
}

// ---------------------------------------------------------------------------
// Summary (layer 3): one sentence from a template.

// eventPhrase describes e briefly: "false breakdown to 46,430 at 13:00 UTC".
func (a *analysis) eventPhrase(e event) string {
	f, b := a.f, a.bars[e.i]
	at := " at " + f.whenUTC(b.T)
	switch e.typ {
	case FalseBreakdown:
		if b.C > e.price { // wick form
			return "false breakdown below " + f.P(e.price) + " to " + f.P(b.L) + at
		}
		return "false breakdown of " + f.P(e.price) + at
	case FalseBreakout:
		if b.C < e.price {
			return "false breakout above " + f.P(e.price) + " to " + f.P(b.H) + at
		}
		return "false breakout of " + f.P(e.price) + at
	case BreakoutUp:
		return "broke above " + f.P(e.price) + at
	case BreakoutDown:
		return "broke below " + f.P(e.price) + at
	case BullishDivergence:
		return "bullish RSI divergence" + at
	case BearishDivergence:
		return "bearish RSI divergence" + at
	case VolumeSpike:
		return fmt.Sprintf("volume spike %sx%s", f1(a.volumeMultiple(e.i)), at)
	case RangeSpike:
		return "range spike" + at
	}
	return e.typ + at
}

// headline picks the newest event in [from, to), preferring level and
// divergence events on the same bar, and adds the volume of that bar.
func (a *analysis) headline(from, to int) string {
	for k, e := range a.events {
		if e.i < from || e.i >= to {
			continue
		}
		s := a.eventPhrase(e)
		if e.typ != VolumeSpike {
			for _, o := range a.events[k+1:] {
				if o.i == e.i && o.typ == VolumeSpike {
					s += fmt.Sprintf(" on %sx volume", f1(a.volumeMultiple(e.i)))
					break
				}
			}
		}
		return s
	}
	return ""
}

func (pr *prepared) summary(picked []*level, mtf MTF) string {
	a, f, t := pr.a, pr.f, pr.tr
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: ", pr.in.Symbol, pr.in.TF)
	switch t.dir {
	case Up:
		b.WriteString("uptrend")
	case Down:
		b.WriteString("downtrend")
	default:
		b.WriteString("sideways")
	}
	if t.since >= 0 && t.dir != Sideways {
		b.WriteString(" since " + f.whenUTC(a.bars[t.since].T))
	}
	if len(t.run) >= 2 {
		word := map[string]string{Up: "higher lows", Down: "lower highs"}[t.dir]
		var ps []string
		for _, si := range t.run[max(0, len(t.run)-3):] {
			ps = append(ps, f.P(a.swings[si].price))
		}
		fmt.Fprintf(&b, " (%s %s)", word, strings.Join(ps, " / "))
	}
	// The level in the trend's way: support in a downtrend, resistance in an
	// uptrend, the nearest one otherwise.
	var target *level
	for _, l := range picked {
		k := kindOf(l, pr.last)
		if (t.dir == Down && k == "support") || (t.dir == Up && k == "resistance") || t.dir == Sideways {
			target = l
			break
		}
	}
	if target != nil {
		touches := fmt.Sprintf("%d touch", len(target.touches))
		if len(target.touches) > 1 {
			touches += "es"
		}
		desc := fmt.Sprintf("%s %s (%s)", f.P(target.price), kindOf(target, pr.last), touches)
		switch {
		case math.Abs(target.price-pr.last) > 1.5*a.atr[len(a.atr)-1]:
			b.WriteString("; next " + desc)
		case t.dir == Sideways:
			b.WriteString(" near " + desc)
		default:
			b.WriteString(" into " + desc)
		}
	}
	if h := a.headline(max(0, a.closed-5), a.closed); h != "" {
		b.WriteString("; " + h)
	}
	if rsi := a.rsi[len(a.rsi)-1]; !math.IsNaN(rsi) {
		b.WriteString("; RSI " + f1(rsi))
	}
	b.WriteString(mtfPhrase(mtf, pr.in.TF, t.dir))
	b.WriteString(".")
	return b.String()
}

// mtfPhrase is "; 4h and 1D up" for the timeframes that disagree with dir,
// or "; 15m, 4h and 1D agree".
func mtfPhrase(m MTF, self market.TF, dir string) string {
	groups := map[string][]string{}
	var order, agree []string
	for _, tf := range market.All {
		d := m.Dir(tf)
		if tf == self || d == "" {
			continue
		}
		if d == dir {
			agree = append(agree, tf.String())
			continue
		}
		if _, ok := groups[d]; !ok {
			order = append(order, d)
		}
		groups[d] = append(groups[d], tf.String())
	}
	if len(order) == 0 {
		if len(agree) == 0 {
			return ""
		}
		return "; " + join(agree, "and") + " agree"
	}
	parts := make([]string, len(order))
	for k, d := range order {
		parts[k] = join(groups[d], "and") + " " + d
	}
	return "; " + strings.Join(parts, "; ")
}

// context places a described range in the bigger picture: "third test of
// 46,500 support since 09:00 UTC; downtrend since 07:00 UTC".
func (pr *prepared) context() string {
	a, f := pr.a, pr.f
	var parts []string
	var best *level
	bestK := 0
	for _, l := range a.levels {
		touches := slices.Clone(l.touches)
		slices.SortFunc(touches, func(x, y int) int { return a.swings[x].i - a.swings[y].i })
		for k, t := range touches { // the level with most touches tested inside the range
			if i := a.swings[t].i; i >= pr.from && i < pr.to && len(touches) >= 2 &&
				(best == nil || len(l.touches) > len(best.touches)) {
				best, bestK = l, k+1
			}
		}
	}
	if best != nil {
		touches := slices.Clone(best.touches)
		slices.SortFunc(touches, func(x, y int) int { return a.swings[x].i - a.swings[y].i })
		first := a.bars[a.swings[touches[0]].i].T
		parts = append(parts, fmt.Sprintf("%s test of %s %s since %s", ordinal(bestK), f.P(best.price),
			kindOf(best, pr.last), f.whenUTC(first)))
	}
	if t := pr.tr; t.dir != Sideways && t.since >= 0 {
		parts = append(parts, fmt.Sprintf("%strend on %s since %s", t.dir, pr.in.TF, f.whenUTC(a.bars[t.since].T)))
	}
	return strings.Join(parts, "; ")
}

// rangeSummary is "13:00–14:00 UTC: false breakdown to 46,430 at 13:00 UTC
// on 3.9x volume." or, without events, the move over the range.
func (pr *prepared) rangeSummary() string {
	a, f := pr.a, pr.f
	r := pr.in.Range
	head := f.when(int64(r.From)) + "–" + f.whenUTC(int64(r.To))
	if h := a.headline(pr.from, pr.to); h != "" {
		return head + ": " + h + "."
	}
	if pr.from >= pr.to {
		return head + ": no closed bars in this range."
	}
	bars := a.bars[pr.from:pr.to]
	hi, lo := bars[0].H, bars[0].L
	for _, b := range bars {
		hi, lo = max(hi, b.H), min(lo, b.L)
	}
	o, c := bars[0].O, bars[len(bars)-1].C
	verb := "rose"
	if c < o {
		verb = "fell"
	}
	return fmt.Sprintf("%s: price %s from %s to %s (%+.2f%%), range %s–%s.", head, verb, f.P(o), f.P(c),
		(c/o-1)*100, f.P(lo), f.P(hi))
}
