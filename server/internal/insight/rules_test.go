package insight

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"charts/internal/market"
)

const t0 = 1796256000 // 2026-12-03 00:00 UTC

func utc(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

// path builds 1h bars from closes: each bar opens at the previous close and
// trades 0.2 beyond its open and close, so the true range is |Δc| + 0.4.
func path(closes ...float64) []market.Bar {
	bars := make([]market.Bar, len(closes))
	prev := closes[0]
	for i, c := range closes {
		bars[i] = market.Bar{T: t0 + int64(i)*3600, O: prev, H: max(prev, c) + 0.2, L: min(prev, c) - 0.2, C: c,
			V: 10 + float64(i%3)}
		prev = c
	}
	return bars
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func steps(from, to, step float64) []float64 {
	var out []float64
	if step > 0 {
		for x := from + step; x <= to+1e-9; x += step {
			out = append(out, math.Round(x*100)/100)
		}
	} else {
		for x := from + step; x >= to-1e-9; x += step {
			out = append(out, math.Round(x*100)/100)
		}
	}
	return out
}

// box is a range: two tops at 110 (highs 110.2) and two bottoms at 104
// (lows 103.8), ending on the way up at 109.
func box() []float64 {
	c := []float64{100}
	c = append(c, steps(100, 110, 1)...)
	c = append(c, steps(110, 104, -1)...)
	c = append(c, steps(104, 110, 1)...)
	c = append(c, steps(110, 104, -1)...)
	return append(c, steps(104, 109, 1)...)
}

func describe(bars []market.Bar, d Detail) (Chart, *analysis) {
	in := Input{Symbol: "SYNTH:TEST", TF: market.H1, Bars: bars, Precision: 2, Detail: d}
	pr, _ := prepare(in)
	return Describe(in), pr.a
}

func eventsOf(a *analysis, typ string) []event {
	var out []event
	for _, e := range a.events {
		if e.typ == typ {
			out = append(out, e)
		}
	}
	return out
}

func TestZigzagAndLevelsOnABox(t *testing.T) {
	bars := path(box()...)
	_, a := describe(bars, Full)
	var got []float64
	for _, s := range a.swings {
		got = append(got, s.price)
	}
	// low 99.8 at the start is the first extreme; then the box.
	want := []float64{99.8, 110.2, 103.8, 110.2, 103.8}
	if len(got) < len(want) {
		t.Fatalf("swings %v, want at least %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("swings %v, want %v...", got, want)
		}
	}
	var top, bottom *level
	for _, l := range a.levels {
		switch {
		case near(l.price, 110.2):
			top = l
		case near(l.price, 103.8):
			bottom = l
		}
	}
	if top == nil || len(top.touches) != 2 || bottom == nil || len(bottom.touches) != 2 {
		t.Fatalf("levels: top %+v bottom %+v", top, bottom)
	}
}

func TestBreakoutThatHolds(t *testing.T) {
	c := append(box(), 110, 112, 113, 114, 115)
	_, a := describe(path(c...), Standard)
	ev := eventsOf(a, BreakoutUp)
	if len(ev) != 1 || !near(ev[0].price, 110.2) || a.bars[ev[0].i].C != 112 {
		t.Fatalf("breakouts = %+v, want one at the 112 close above 110.2", ev)
	}
	if len(eventsOf(a, FalseBreakout)) != 0 {
		t.Error("a breakout that held was called false")
	}
	if !strings.Contains(ev[0].text, "closed 112, more than 0.25*ATR") || !strings.Contains(ev[0].text, "2 prior touches of 110.2") {
		t.Errorf("evidence %q", ev[0].text)
	}
}

func TestFalseBreakoutCloseForm(t *testing.T) {
	c := append(box(), 110, 112, 111, 109.5, 108, 107)
	_, a := describe(path(c...), Standard)
	if ev := eventsOf(a, BreakoutUp); len(ev) != 0 {
		t.Errorf("the failed breakout is still reported: %+v", ev)
	}
	ev := eventsOf(a, FalseBreakout)
	if len(ev) != 1 || a.bars[ev[0].i].C != 112 {
		t.Fatalf("false breakouts = %+v, want one at the 112 bar", ev)
	}
	for _, s := range []string{"closed 112 above 110.2", "back below", "close 109.5"} {
		if !strings.Contains(ev[0].text, s) {
			t.Errorf("evidence %q lacks %q", ev[0].text, s)
		}
	}
}

func TestCloseBackAfterThreeBarsIsNotFalse(t *testing.T) {
	c := append(box(), 110, 112, 112.5, 113, 112.8, 109.5)
	_, a := describe(path(c...), Standard)
	if len(eventsOf(a, BreakoutUp)) != 1 || len(eventsOf(a, FalseBreakout)) != 0 {
		t.Fatalf("events = %+v", a.events)
	}
}

func TestFalseBreakoutWickForm(t *testing.T) {
	bars := path(append(box(), 109.5, 108, 107)...)
	k := len(bars) - 3 // the 109.5 bar: spikes to 111 and closes back below 110.2
	bars[k].H = 111
	_, a := describe(bars, Standard)
	ev := eventsOf(a, FalseBreakout)
	if len(ev) != 1 || ev[0].i != k || !near(ev[0].price, 110.2) {
		t.Fatalf("false breakouts = %+v, want the wick at bar %d", ev, k)
	}
	if !strings.Contains(ev[0].text, "high 111.00") || !strings.Contains(ev[0].text, "closed back below at 109.50") {
		t.Errorf("evidence %q", ev[0].text)
	}
}

func TestBreakdown(t *testing.T) {
	c := append(box(), 108, 107, 106, 105, 104, 102.5, 101, 100, 99)
	_, a := describe(path(c...), Standard)
	ev := eventsOf(a, BreakoutDown)
	if len(ev) != 1 || !near(ev[0].price, 103.8) || a.bars[ev[0].i].C != 102.5 {
		t.Fatalf("breakdowns = %+v", ev)
	}
}

func TestSpikes(t *testing.T) {
	bars := path(box()...)
	k := len(bars) - 2
	bars[k].V = 100
	ch, a := describe(bars, Standard)
	if ev := eventsOf(a, VolumeSpike); len(ev) != 1 || ev[0].i != k || !strings.Contains(ev[0].text, "volume 100.0") {
		t.Fatalf("volume spikes = %+v", ev)
	}
	found := false
	for _, e := range ch.Events {
		found = found || e.Type == VolumeSpike
	}
	if !found {
		t.Errorf("standard events lack the spike: %+v", ch.Events)
	}

	// Without volume: a range spike instead, never a volume spike.
	bars = path(box()...)
	for i := range bars {
		bars[i].V = market.NoVolume
		bars[i].H += float64(i%3) * 0.05 // true ranges that vary, so σ > 0
	}
	bars[k].H += 6
	_, a = describe(bars, Standard)
	if len(eventsOf(a, VolumeSpike)) != 0 {
		t.Fatal("a volume spike without volume")
	}
	if ev := eventsOf(a, RangeSpike); len(ev) != 1 || ev[0].i != k || !strings.Contains(ev[0].text, "no volume") {
		t.Fatalf("range spikes = %+v", ev)
	}
}

func TestBearishDivergence(t *testing.T) {
	c := []float64{100}
	c = append(c, steps(100, 115, 1)...) // a fast rally: RSI near 100
	c = append(c, steps(115, 110, -1)...)
	for x := 110.0; x < 116; x += 0.4 { // a slow grind to a higher high
		c = append(c, math.Round((x+0.5)*100)/100, math.Round((x+0.1)*100)/100)
	}
	c = append(c, steps(c[len(c)-1], c[len(c)-1]-6, -1)...)
	_, a := describe(path(c...), Full)
	ev := eventsOf(a, BearishDivergence)
	if len(ev) != 1 {
		t.Fatalf("divergences = %+v", a.events)
	}
	if !strings.Contains(ev[0].text, "higher high") || !strings.Contains(ev[0].text, "RSI lower high") {
		t.Errorf("evidence %q", ev[0].text)
	}
}

func TestSnap(t *testing.T) {
	for _, c := range []struct{ x, tol, want float64 }{
		{46498, 16, 46500},
		{46501.5, 16, 46500},
		{209.95, 0.09, 210},
		{47120, 15, 47120},
		{46913.93, 17, 46900},
		{1.23456, 0.0001, 1.2345},
		{110.2, 0.14, 110.2},
		{5, 0, 5},
	} {
		if got := snap(c.x, c.tol); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("snap(%v, %v) = %v, want %v", c.x, c.tol, got, c.want)
		}
	}
}

func TestFormatting(t *testing.T) {
	f := formatter{prec: 2, asOf: utc("2026-12-13T14:05:12Z"), tf: market.H1}
	for got, want := range map[string]string{
		f.P(46430):                          "46,430",
		f.P(48003.99):                       "48,003.99",
		f.P(-1234567.5):                     "-1,234,567.50",
		f.P(210):                            "210",
		f.I(46430):                          "46,430.00",
		f.when(utc("2026-12-13T09:00:00Z")): "09:00",
		f.when(utc("2026-12-12T20:00:00Z")): "Dec 12 20:00",
		formatter{2, f.asOf, market.D1}.when(utc("2026-12-11T00:00:00Z")): "Dec 11",
		vol(418.879):                      "418.9",
		vol(1234567.8):                    "1,234,568",
		ordinal(3):                        "third",
		ordinal(12):                       "12th",
		join([]string{"4h", "1D"}, "and"): "4h and 1D",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if p := guessPrecision([]market.Bar{{C: 0.3742}, {C: 0.37}}); p != 4 {
		t.Errorf("guessPrecision = %d", p)
	}
}

func TestAlign(t *testing.T) {
	var up MTF
	for _, tf := range DefaultMTF {
		up.Set(tf, Up)
	}
	if a := Align(up); !a.Aligned || a.Bias != Up || a.Summary != "all up (15m, 1h, 4h, 1D)" {
		t.Errorf("aligned = %+v", a)
	}
	var mixed MTF
	mixed.Set(market.M15, Down)
	mixed.Set(market.H1, Sideways)
	mixed.Set(market.H4, Down)
	if a := Align(mixed); a.Aligned || a.Bias != "mixed" || a.Summary != "15m and 4h down; 1h sideways" {
		t.Errorf("mixed = %+v", a)
	}
	if b, _ := json.Marshal(Align(MTF{})); string(b) != `{"trends":{},"aligned":false,"bias":"mixed","summary":""}` {
		t.Errorf("empty = %s", b)
	}
}

func randomWalk(n int, seed uint64, withVolume bool) []market.Bar {
	r := rand.New(rand.NewPCG(seed, 9))
	bars := make([]market.Bar, n)
	p := 100.0
	for i := range bars {
		o := p
		c := o * (1 + r.NormFloat64()*0.01)
		v := market.NoVolume
		if withVolume {
			v = r.Float64() * 1000
		}
		bars[i] = market.Bar{T: t0 + int64(i)*60, O: o, H: max(o, c) * (1 + r.Float64()*0.003),
			L: min(o, c) * (1 - r.Float64()*0.003), C: c, V: v}
		p = c
	}
	return bars
}

// Short, flat, volume-less and odd inputs never panic and always give
// valid JSON with a summary.
func TestRobustInputs(t *testing.T) {
	flat := make([]market.Bar, 50)
	for i := range flat {
		flat[i] = market.Bar{T: t0 + int64(i)*60, O: 5, H: 5, L: 5, C: 5, V: 0}
	}
	inputs := [][]market.Bar{nil, randomWalk(1, 1, true), randomWalk(2, 2, false), randomWalk(15, 3, true),
		randomWalk(60, 4, false), randomWalk(300, 5, true), flat}
	for k, bars := range inputs {
		for _, d := range []Detail{Brief, Standard, Full} {
			for _, forming := range []bool{false, true} {
				in := Input{Symbol: "SYNTH:X", TF: market.M1, Bars: bars, Forming: forming, Detail: d}
				if len(bars) > 4 {
					in.Range = &Span{From: Time(bars[1].T), To: Time(bars[4].T)}
				}
				for _, r := range []*Span{nil, in.Range} {
					in.Range = r
					c := Describe(in)
					b, err := json.Marshal(c)
					if err != nil || c.Summary == "" {
						t.Fatalf("input %d %s: %v, %s", k, d, err, b)
					}
					if strings.Contains(string(b), "NaN") {
						t.Fatalf("input %d %s: NaN in %s", k, d, b)
					}
				}
				GetLevels(in)
				TrendOf(market.M1, bars)
			}
		}
	}
	if c := Describe(Input{Symbol: "SYNTH:X", TF: market.M1, Bars: flat}); len(c.Levels) != 0 || c.Trend.Dir != Sideways {
		t.Errorf("flat market: %+v %+v", c.Levels, c.Trend)
	}
}
