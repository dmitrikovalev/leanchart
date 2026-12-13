package indicators

import (
	"math"

	"charts/internal/market"
)

// ---------------------------------------------------------------------------
// RSI (docs/indicators.md, "RSI(14)")

// RSI is Wilder's relative strength index of the close: the RMA(n) of gains
// and of losses over the change series (defined from bar 1), so it is
// defined from bar n. It is 100 when the average loss is 0 and 0 when the
// average gain is 0.
type RSI struct {
	prev     float64
	has      bool
	up, down smoother
}

// NewRSI returns an RSI of period n (n >= 1).
func NewRSI(n int) *RSI {
	return &RSI{up: newSmoother(n, true), down: newSmoother(n, true)}
}

// Close appends a closed bar and returns the RSI at it.
func (r *RSI) Close(b market.Bar) float64 {
	if !r.has {
		r.prev, r.has = b.C, true
		return nan
	}
	ch := b.C - r.prev
	r.prev = b.C
	return rsiOf(r.up.closeValue(max(ch, 0)), r.down.closeValue(max(-ch, 0)))
}

// Update returns the provisional RSI with b as the forming bar.
func (r *RSI) Update(b market.Bar) float64 {
	if !r.has {
		return nan
	}
	ch := b.C - r.prev
	return rsiOf(r.up.updateValue(max(ch, 0)), r.down.updateValue(max(-ch, 0)))
}

// Reset forgets every bar.
func (r *RSI) Reset() {
	r.prev, r.has = 0, false
	r.up.reset()
	r.down.reset()
}

func rsiOf(up, down float64) float64 {
	switch {
	case math.IsNaN(up) || math.IsNaN(down):
		return nan
	case down == 0:
		return 100
	case up == 0:
		return 0
	}
	return 100 - 100/(1+up/down)
}

// RSISeries returns the RSI(n) of bars.
func RSISeries(dst []float64, bars []market.Bar, n int) []float64 {
	checkPeriod(n)
	out := resize(dst, len(bars))
	nf := float64(n)
	up, down := 0.0, 0.0
	for i := range bars {
		if i == 0 {
			out[i] = nan
			continue
		}
		ch := bars[i].C - bars[i-1].C
		g, l := max(ch, 0), max(-ch, 0)
		switch {
		case i < n: // changes 1..n-1: accumulate the seed
			up += g
			down += l
			out[i] = nan
			continue
		case i == n:
			up = (up + g) / nf
			down = (down + l) / nf
		default:
			up = (up*(nf-1) + g) / nf
			down = (down*(nf-1) + l) / nf
		}
		out[i] = rsiOf(up, down)
	}
	return out
}

// ---------------------------------------------------------------------------
// MACD (docs/indicators.md, "MACD(12, 26, 9)")

// MACDValue is one bar of MACD.
type MACDValue struct {
	MACD   float64 // EMA(fast) − EMA(slow)
	Signal float64 // EMA(signal) of MACD, seeded with the SMA of its first defined values
	Hist   float64 // MACD − Signal
}

// MACD is the moving average convergence divergence of the close. With
// (12, 26, 9), MACD is defined from bar 25 and the signal from bar 33.
type MACD struct {
	fast, slow, signal smoother
}

// NewMACD returns a MACD(fast, slow, signal); the usual one is (12, 26, 9).
func NewMACD(fast, slow, signal int) *MACD {
	return &MACD{
		fast:   newSmoother(fast, false),
		slow:   newSmoother(slow, false),
		signal: newSmoother(signal, false),
	}
}

// Close appends a closed bar and returns the MACD at it.
func (m *MACD) Close(b market.Bar) MACDValue {
	v := m.fast.closeValue(b.C) - m.slow.closeValue(b.C)
	s := m.signal.closeValue(v)
	return MACDValue{v, s, v - s}
}

// Update returns the provisional MACD with b as the forming bar.
func (m *MACD) Update(b market.Bar) MACDValue {
	v := m.fast.updateValue(b.C) - m.slow.updateValue(b.C)
	s := m.signal.updateValue(v)
	return MACDValue{v, s, v - s}
}

// Reset forgets every bar.
func (m *MACD) Reset() {
	m.fast.reset()
	m.slow.reset()
	m.signal.reset()
}

// MACDSeries returns the MACD(fast, slow, signal) of bars.
func MACDSeries(dst []MACDValue, bars []market.Bar, fast, slow, signal int) []MACDValue {
	out := resize(dst, len(bars))
	at := func(i int) float64 { return bars[i].C }
	f, s, m := make([]float64, len(bars)), make([]float64, len(bars)), make([]float64, len(bars))
	smoothInto(f, fast, false, at)
	smoothInto(s, slow, false, at)
	for i := range m {
		m[i] = f[i] - s[i]
	}
	sig := smoothInto(f, signal, false, func(i int) float64 { return m[i] }) // f is no longer needed
	for i := range out {
		out[i] = MACDValue{m[i], sig[i], m[i] - sig[i]}
	}
	return out
}
