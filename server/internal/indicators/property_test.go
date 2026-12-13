package indicators

import (
	"math"
	"math/rand/v2"
	"testing"

	"charts/internal/market"
)

// randomWalk is the 5,000-bar series of docs/indicators.md, "Test vectors".
// Every 97th bar has no volume, so the volume indicators see both cases.
func randomWalk(n int, start float64, seed uint64) []market.Bar {
	r := rand.New(rand.NewPCG(seed, 7))
	bars := make([]market.Bar, n)
	price := start
	for i := range bars {
		o := price
		c := o * (1 + r.NormFloat64()*0.004)
		h := max(o, c) * (1 + r.Float64()*0.002)
		l := min(o, c) * (1 - r.Float64()*0.002)
		v := r.Float64() * 100
		if i%97 == 0 {
			v = market.NoVolume
		}
		bars[i] = market.Bar{T: 1796256000 + int64(i)*900, O: o, H: h, L: l, C: c, V: v}
		price = c
	}
	return bars
}

// incremental drives one indicator bar by bar. For each closed bar it checks
// that Update(bar) before Close(bar) gives the same value as Close(bar), and
// that Update of a different forming bar leaves the state alone.
type incremental struct {
	name   string
	lines  int
	close  func(market.Bar, []float64)
	update func(market.Bar, []float64)
	batch  func([]market.Bar) [][]float64 // per line
}

func suite() []incremental {
	sma, ema, rsi, atr := NewSMA(20), NewEMA(20), NewRSI(14), NewATR(14)
	macd, bb, vwap, vsma := NewMACD(12, 26, 9), NewBollinger(20, 2), NewVWAP(nil), NewVolumeSMA(20)
	one := func(f func(market.Bar) float64) func(market.Bar, []float64) {
		return func(b market.Bar, out []float64) { out[0] = f(b) }
	}
	return []incremental{
		{"SMA20", 1, one(sma.Close), one(sma.Update), func(b []market.Bar) [][]float64 { return [][]float64{SMASeries(nil, b, 20)} }},
		{"EMA20", 1, one(ema.Close), one(ema.Update), func(b []market.Bar) [][]float64 { return [][]float64{EMASeries(nil, b, 20)} }},
		{"RSI14", 1, one(rsi.Close), one(rsi.Update), func(b []market.Bar) [][]float64 { return [][]float64{RSISeries(nil, b, 14)} }},
		{"ATR14", 1, one(atr.Close), one(atr.Update), func(b []market.Bar) [][]float64 { return [][]float64{ATRSeries(nil, b, 14)} }},
		{"VWAP", 1, one(vwap.Close), one(vwap.Update), func(b []market.Bar) [][]float64 { return [][]float64{VWAPSeries(nil, b, nil)} }},
		{"VolumeSMA20", 1, one(vsma.Close), one(vsma.Update), func(b []market.Bar) [][]float64 { return [][]float64{VolumeSMASeries(nil, b, 20)} }},
		{"MACD", 3,
			func(b market.Bar, out []float64) {
				v := macd.Close(b)
				out[0], out[1], out[2] = v.MACD, v.Signal, v.Hist
			},
			func(b market.Bar, out []float64) {
				v := macd.Update(b)
				out[0], out[1], out[2] = v.MACD, v.Signal, v.Hist
			},
			func(b []market.Bar) [][]float64 {
				m := MACDSeries(nil, b, 12, 26, 9)
				cols := [][]float64{make([]float64, len(m)), make([]float64, len(m)), make([]float64, len(m))}
				for i, v := range m {
					cols[0][i], cols[1][i], cols[2][i] = v.MACD, v.Signal, v.Hist
				}
				return cols
			}},
		{"BB20", 3,
			func(b market.Bar, out []float64) {
				v := bb.Close(b)
				out[0], out[1], out[2] = v.Basis, v.Upper, v.Lower
			},
			func(b market.Bar, out []float64) {
				v := bb.Update(b)
				out[0], out[1], out[2] = v.Basis, v.Upper, v.Lower
			},
			func(b []market.Bar) [][]float64 {
				m := BollingerSeries(nil, b, 20, 2)
				cols := [][]float64{make([]float64, len(m)), make([]float64, len(m)), make([]float64, len(m))}
				for i, v := range m {
					cols[0][i], cols[1][i], cols[2][i] = v.Basis, v.Upper, v.Lower
				}
				return cols
			}},
	}
}

func checkBatchEqualsIncremental(t *testing.T, bars []market.Bar) {
	t.Helper()
	for _, ind := range suite() {
		batch := ind.batch(bars)
		got, upd, other := make([]float64, ind.lines), make([]float64, ind.lines), make([]float64, ind.lines)
		for i, b := range bars {
			// A forming bar that differs from the final one, then the final one.
			forming := b
			forming.C, forming.H = b.C*1.01, max(b.H, b.C*1.01)
			ind.update(forming, other)
			ind.update(b, upd)
			ind.close(b, got)
			for k := range got {
				if !same(got[k], batch[k][i], tol) {
					t.Fatalf("%s line %d bar %d: incremental %v, batch %v", ind.name, k, i, got[k], batch[k][i])
				}
				if !same(upd[k], got[k], tol) {
					t.Fatalf("%s line %d bar %d: Update %v, Close %v", ind.name, k, i, upd[k], got[k])
				}
			}
		}
		// Update of a forming bar equals the batch over history + that bar.
		forming := bars[len(bars)-1]
		forming.T += 900
		forming.O, forming.H, forming.L, forming.C = forming.C, forming.C*1.003, forming.C*0.999, forming.C*1.002
		ind.update(forming, upd)
		ext := ind.batch(append(bars[:len(bars):len(bars)], forming))
		for k := range upd {
			if !same(upd[k], ext[k][len(bars)], tol) {
				t.Fatalf("%s line %d forming: Update %v, batch %v", ind.name, k, upd[k], ext[k][len(bars)])
			}
		}
	}
}

func TestBatchEqualsIncrementalRandomWalk(t *testing.T) {
	checkBatchEqualsIncremental(t, randomWalk(5000, 100, 1))
	checkBatchEqualsIncremental(t, randomWalk(5000, 46000, 2)) // BTC scale
}

func TestBatchEqualsIncrementalOnFixture(t *testing.T) {
	checkBatchEqualsIncremental(t, loadCandles(t))
}

func TestResetReplays(t *testing.T) {
	bars := randomWalk(300, 100, 3)
	// Reset on concrete types: replaying gives the same values.
	e, s, b := NewEMA(20), NewSMA(20), NewBollinger(20, 2)
	var v1, v2 [3]float64
	for _, bar := range bars {
		v1[0], v1[1], v1[2] = e.Close(bar), s.Close(bar), b.Close(bar).Upper
	}
	e.Reset()
	s.Reset()
	b.Reset()
	for _, bar := range bars {
		v2[0], v2[1], v2[2] = e.Close(bar), s.Close(bar), b.Close(bar).Upper
	}
	if v1 != v2 {
		t.Fatalf("after Reset: %v, want %v", v2, v1)
	}
}

func TestHotPathAllocatesNothing(t *testing.T) {
	bars := randomWalk(100, 100, 4)
	sma, ema, rsi, atr := NewSMA(20), NewEMA(20), NewRSI(14), NewATR(14)
	macd, bb, vwap, vsma := NewMACD(12, 26, 9), NewBollinger(20, 2), NewVWAP(nil), NewVolumeSMA(20)
	i := 0
	allocs := testing.AllocsPerRun(1000, func() {
		b := bars[i%len(bars)]
		b.T = int64(i) * 900
		i++
		sma.Update(b)
		ema.Update(b)
		rsi.Update(b)
		atr.Update(b)
		macd.Update(b)
		bb.Update(b)
		vwap.Update(b)
		vsma.Update(b)
		sma.Close(b)
		ema.Close(b)
		rsi.Close(b)
		atr.Close(b)
		macd.Close(b)
		bb.Close(b)
		vwap.Close(b)
		vsma.Close(b)
	})
	if allocs != 0 {
		t.Fatalf("Close/Update allocate %v times per bar", allocs)
	}
}

func BenchmarkCloseAll(b *testing.B) {
	bars := randomWalk(5000, 100, 5)
	sma, ema, rsi, atr := NewSMA(20), NewEMA(20), NewRSI(14), NewATR(14)
	macd, bb, vwap := NewMACD(12, 26, 9), NewBollinger(20, 2), NewVWAP(nil)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		bar := bars[i%len(bars)]
		sma.Close(bar)
		ema.Close(bar)
		rsi.Close(bar)
		atr.Close(bar)
		macd.Close(bar)
		bb.Close(bar)
		vwap.Close(bar)
	}
}

var sink float64

func BenchmarkBatch5000(b *testing.B) {
	bars := randomWalk(5000, 100, 6)
	f := make([]float64, len(bars))
	m := make([]MACDValue, len(bars))
	bb := make([]Band, len(bars))
	b.ReportAllocs()
	for b.Loop() {
		EMASeries(f, bars, 20)
		RSISeries(f, bars, 14)
		ATRSeries(f, bars, 14)
		MACDSeries(m, bars, 12, 26, 9)
		BollingerSeries(bb, bars, 20, 2)
		sink += f[len(f)-1] + math.Abs(m[len(m)-1].Hist)
	}
}
