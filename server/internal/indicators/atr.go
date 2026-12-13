package indicators

import (
	"math"

	"charts/internal/market"
)

// ---------------------------------------------------------------------------
// True range and ATR (docs/indicators.md, "ATR(14)")

// TrueRange returns the true range of b after a bar that closed at prevClose;
// for the first bar of a series (first == true) it is h − l.
func TrueRange(b market.Bar, prevClose float64, first bool) float64 {
	hl := b.H - b.L
	if first {
		return hl
	}
	return max(hl, math.Abs(b.H-prevClose), math.Abs(b.L-prevClose))
}

// TrueRangeSeries returns the true range of every bar.
func TrueRangeSeries(dst []float64, bars []market.Bar) []float64 {
	out := resize(dst, len(bars))
	for i, b := range bars {
		if i == 0 {
			out[i] = TrueRange(b, 0, true)
		} else {
			out[i] = TrueRange(b, bars[i-1].C, false)
		}
	}
	return out
}

// ATR is the average true range: the RMA(n) of the true range, defined from
// bar n − 1.
type ATR struct {
	prev float64
	has  bool
	rma  smoother
}

// NewATR returns an ATR of period n (n >= 1).
func NewATR(n int) *ATR { return &ATR{rma: newSmoother(n, true)} }

// Close appends a closed bar and returns the ATR at it.
func (a *ATR) Close(b market.Bar) float64 {
	tr := TrueRange(b, a.prev, !a.has)
	a.prev, a.has = b.C, true
	return a.rma.closeValue(tr)
}

// Update returns the provisional ATR with b as the forming bar.
func (a *ATR) Update(b market.Bar) float64 {
	return a.rma.updateValue(TrueRange(b, a.prev, !a.has))
}

// Reset forgets every bar.
func (a *ATR) Reset() {
	a.prev, a.has = 0, false
	a.rma.reset()
}

// ATRSeries returns the ATR(n) of bars.
func ATRSeries(dst []float64, bars []market.Bar, n int) []float64 {
	checkPeriod(n)
	out := resize(dst, len(bars))
	nf := float64(n)
	sum, atr := 0.0, nan
	for i, b := range bars {
		var tr float64
		if i == 0 {
			tr = b.H - b.L
		} else {
			pc := bars[i-1].C
			tr = max(b.H-b.L, math.Abs(b.H-pc), math.Abs(b.L-pc))
		}
		switch {
		case i < n-1:
			sum += tr
		case i == n-1:
			atr = (sum + tr) / nf
		default:
			atr = (atr*(nf-1) + tr) / nf
		}
		out[i] = atr
	}
	return out
}
