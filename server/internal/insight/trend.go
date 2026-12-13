package insight

import (
	"fmt"
	"math"
	"strings"

	"charts/internal/indicators"
	"charts/internal/market"
)

// trendResult is the trend with what it was derived from.
type trendResult struct {
	dir      string
	strength float64
	since    int   // bar where the current swing sequence began, or -1
	run      []int // swing indices of that sequence (lower highs or higher lows)
	other    []int // the matching sequence on the other side (lower lows, higher highs)
	emaN     int
	ema      []float64
	slope    float64 // EMA change per bar over the slope window
}

func clamp1(x float64) float64 { return max(-1, min(1, x)) }

func sign(x float64) float64 {
	switch {
	case x > 0:
		return 1
	case x < 0:
		return -1
	}
	return 0
}

// trend combines three signals into a score in [-1, 1]:
//   - structure (weight 0.4): the last two swing highs and the last two swing
//     lows, higher (+) or lower (−), including the moving last swing;
//   - EMA slope (0.35): EMA 20 change per bar over 5 bars, in units of
//     0.4·ATR;
//   - position (0.25): last price against EMA 20, in units of 2·ATR.
//
// Up from +0.2, down from −0.2, sideways between; strength is |score|.
// "since" is the first swing of the current run of lower highs (down) or
// higher lows (up); without such a run, the last swing high (low).
func (a *analysis) trend(last float64) trendResult {
	n := len(a.bars)
	t := trendResult{dir: Sideways, since: -1, emaN: 20, ema: a.ema20}
	if n < 2 {
		return t
	}
	if n < 40 { // short history (a young symbol, 1W, 1M): a shorter EMA
		t.emaN = max(2, n/2)
		t.ema = indicators.EMASeries(nil, a.bars, t.emaN)
	}
	e, atr := t.ema[n-1], a.atr[n-1]
	look := 5
	i0 := n - 1 - look
	for i0 < 0 || (i0 < n-1 && math.IsNaN(t.ema[i0])) {
		i0++
	}
	if look = n - 1 - i0; look > 0 && !math.IsNaN(e) {
		t.slope = (e - t.ema[i0]) / float64(look)
	}
	var slopeS, posS float64
	if atr > 0 && !math.IsNaN(e) {
		slopeS = clamp1(t.slope / (0.4 * atr))
		posS = clamp1((last - e) / (2 * atr))
	}

	var highs, lows []int
	for si, s := range a.swings {
		if s.high {
			highs = append(highs, si)
		} else {
			lows = append(lows, si)
		}
	}
	px := func(si int) float64 { return a.swings[si].price }
	st := 0.0
	if k := len(highs); k >= 2 {
		st += 0.5 * sign(px(highs[k-1])-px(highs[k-2]))
	}
	if k := len(lows); k >= 2 {
		st += 0.5 * sign(px(lows[k-1])-px(lows[k-2]))
	}
	score := 0.4*st + 0.35*slopeS + 0.25*posS
	t.strength = round(min(1, math.Abs(score)), 2)
	switch {
	case score >= 0.2:
		t.dir = Up
		t.run, t.other = run(lows, px, 1), run(highs, px, 1)
		if len(t.run) > 0 {
			t.since = a.swings[t.run[0]].i
		} else if len(lows) > 0 {
			t.since = a.swings[lows[len(lows)-1]].i
		}
	case score <= -0.2:
		t.dir = Down
		t.run, t.other = run(highs, px, -1), run(lows, px, -1)
		if len(t.run) > 0 {
			t.since = a.swings[t.run[0]].i
		} else if len(highs) > 0 {
			t.since = a.swings[highs[len(highs)-1]].i
		}
	}
	return t
}

// run returns the trailing swings that are each higher (dir +1) or lower
// (dir −1) than the one before; the swing they started from is not part of
// the run.
func run(sw []int, px func(int) float64, dir float64) []int {
	k := len(sw) - 1
	for k > 0 && sign(px(sw[k])-px(sw[k-1])) == dir {
		k--
	}
	return sw[k+1:]
}

// trendOut renders the trend; evidence: the swing sequence (both sides in
// full detail) and the close against the EMAs.
func (a *analysis) trendOut(t trendResult, last float64, d Detail) *Trend {
	out := &Trend{Dir: t.dir, Strength: t.strength}
	if t.since >= 0 {
		out.Since = Time(a.bars[t.since].T)
	}
	if d == Brief {
		return out
	}
	word := map[string][2]string{Up: {"higher lows", "higher highs"}, Down: {"lower highs", "lower lows"}}[t.dir]
	if s := a.swingList(word[0], t.run, 3); s != "" {
		out.Evidence = append(out.Evidence, s)
	}
	if d == Full {
		if s := a.swingList(word[1], t.other, 3); s != "" {
			out.Evidence = append(out.Evidence, s)
		}
	}
	if t.dir == Sideways {
		if s := a.lastSwings(); s != "" {
			out.Evidence = append(out.Evidence, s)
		}
	}
	if s := a.emaEvidence(t, last); s != "" {
		out.Evidence = append(out.Evidence, s)
	}
	return out
}

// swingList is "lower highs 07:00 47,120, 10:00 46,950, 12:00 46,810" over
// the last max swings of seq (at least two).
func (a *analysis) swingList(word string, seq []int, maxN int) string {
	if len(seq) < 2 || word == "" {
		return ""
	}
	seq = seq[max(0, len(seq)-maxN):]
	parts := make([]string, len(seq))
	for k, si := range seq {
		s := a.swings[si]
		parts[k] = a.f.when(a.bars[s.i].T) + " " + a.f.P(s.price)
	}
	return word + " " + strings.Join(parts, ", ")
}

func (a *analysis) lastSwings() string {
	var parts []string
	for _, high := range []bool{true, false} {
		for k := len(a.swings) - 1; k >= 0; k-- {
			if s := a.swings[k]; s.high == high {
				kind := "low"
				if high {
					kind = "high"
				}
				parts = append(parts, fmt.Sprintf("last swing %s %s (%s)", kind, a.f.P(s.price), a.f.when(a.bars[s.i].T)))
				break
			}
		}
	}
	return strings.Join(parts, ", ")
}

// emaEvidence is "close below EMA 20 (46,890.24, falling), above EMA 50
// (46,549.52)".
func (a *analysis) emaEvidence(t trendResult, last float64) string {
	n := len(a.bars)
	e := t.ema[n-1]
	if math.IsNaN(e) {
		return ""
	}
	side := func(v float64) string {
		if last < v {
			return "below"
		}
		return "above"
	}
	slope := "flat"
	if atr := a.atr[n-1]; t.slope > 0.05*atr {
		slope = "rising"
	} else if t.slope < -0.05*atr {
		slope = "falling"
	}
	s := fmt.Sprintf("close %s EMA %d (%s, %s)", side(e), t.emaN, a.f.I(e), slope)
	if e50 := a.ema50[n-1]; t.emaN == 20 && !math.IsNaN(e50) {
		s += fmt.Sprintf(", %s EMA 50 (%s)", side(e50), a.f.I(e50))
	}
	return s
}

// TrendOf returns the trend of bars on timeframe tf (the last bar may be
// forming), without the rest of a description.
func TrendOf(tf market.TF, bars []market.Bar) Trend {
	if len(bars) == 0 {
		return Trend{Dir: Sideways}
	}
	last := bars[len(bars)-1]
	f := formatter{prec: guessPrecision(bars), asOf: last.T, tf: tf}
	a := analyzeTrendOnly(bars, f, Params{}.withDefaults())
	return *a.trendOut(a.trend(last.C), last.C, Standard)
}

// DefaultMTF is the ladder of describe_view and multi_timeframe (plan §4.6).
var DefaultMTF = []market.TF{market.M15, market.H1, market.H4, market.D1}

// MultiTimeframe returns the trend direction on each of tfs (DefaultMTF if
// none) from the bars that bars(tf) returns; a timeframe without bars is
// left out.
func MultiTimeframe(bars func(market.TF) []market.Bar, tfs ...market.TF) MTF {
	if len(tfs) == 0 {
		tfs = DefaultMTF
	}
	var m MTF
	for _, tf := range tfs {
		if b := bars(tf); len(b) > 0 {
			m.Set(tf, TrendOf(tf, b).Dir)
		}
	}
	return m
}

// Align reports whether the timeframes of m agree.
func Align(m MTF) Alignment {
	out := Alignment{Trends: m, Bias: "mixed"}
	groups := map[string][]string{}
	var order []string
	n := 0
	for _, tf := range market.All {
		d := m.Dir(tf)
		if d == "" {
			continue
		}
		if _, ok := groups[d]; !ok {
			order = append(order, d)
		}
		groups[d] = append(groups[d], tf.String())
		n++
	}
	if len(order) == 1 && order[0] != Sideways && n >= 2 {
		out.Aligned, out.Bias = true, order[0]
		out.Summary = "all " + order[0] + " (" + strings.Join(groups[order[0]], ", ") + ")"
		return out
	}
	parts := make([]string, len(order))
	for k, d := range order {
		parts[k] = join(groups[d], "and") + " " + d
	}
	out.Summary = strings.Join(parts, "; ")
	return out
}
