package indicators

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"charts/internal/market"
)

// The reference vectors of docs/indicators.md, "Test vectors": computed by
// tools/llm-eval/generate.py from the same document and rounded to 6
// decimals, so they are compared at 1e-6.
const refTol = 1e-6

var refDir = filepath.Join("..", "..", "..", "testdata", "indicators")

func loadCandles(t testing.TB) []market.Bar {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(refDir, "BTC-USD_1h.candles.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		T []int64    `json:"t"`
		O []float64  `json:"o"`
		H []float64  `json:"h"`
		L []float64  `json:"l"`
		C []float64  `json:"c"`
		V []*float64 `json:"v"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	bars := make([]market.Bar, len(c.T))
	for i := range bars {
		v := market.NoVolume
		if c.V[i] != nil {
			v = *c.V[i]
		}
		bars[i] = market.Bar{T: c.T[i], O: c.O[i], H: c.H[i], L: c.L[i], C: c.C[i], V: v}
	}
	return bars
}

func loadReference(t *testing.T) map[string][]float64 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(refDir, "BTC-USD_1h.indicators.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cols map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cols); err != nil {
		t.Fatal(err)
	}
	out := map[string][]float64{}
	for _, k := range []string{"ema20", "ema50", "rsi14", "atr14", "macd", "macd_signal", "macd_hist", "bb_basis", "bb_upper", "bb_lower"} {
		var vals []*float64
		if err := json.Unmarshal(cols[k], &vals); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		f := make([]float64, len(vals))
		for i, v := range vals {
			f[i] = math.NaN()
			if v != nil {
				f[i] = *v
			}
		}
		out[k] = f
	}
	return out
}

func TestReferenceVectors(t *testing.T) {
	bars := loadCandles(t)
	ref := loadReference(t)

	macd := MACDSeries(nil, bars, 12, 26, 9)
	bb := BollingerSeries(nil, bars, 20, 2)
	col := func(n int, f func(i int) float64) []float64 {
		out := make([]float64, n)
		for i := range out {
			out[i] = f(i)
		}
		return out
	}
	batch := map[string][]float64{
		"ema20":       EMASeries(nil, bars, 20),
		"ema50":       EMASeries(nil, bars, 50),
		"rsi14":       RSISeries(nil, bars, 14),
		"atr14":       ATRSeries(nil, bars, 14),
		"macd":        col(len(bars), func(i int) float64 { return macd[i].MACD }),
		"macd_signal": col(len(bars), func(i int) float64 { return macd[i].Signal }),
		"macd_hist":   col(len(bars), func(i int) float64 { return macd[i].Hist }),
		"bb_basis":    col(len(bars), func(i int) float64 { return bb[i].Basis }),
		"bb_upper":    col(len(bars), func(i int) float64 { return bb[i].Upper }),
		"bb_lower":    col(len(bars), func(i int) float64 { return bb[i].Lower }),
	}

	// The incremental forms, bar by bar.
	e20, e50, rsi, atr := NewEMA(20), NewEMA(50), NewRSI(14), NewATR(14)
	m, b := NewMACD(12, 26, 9), NewBollinger(20, 2)
	inc := map[string][]float64{}
	for _, bar := range bars {
		mv, bv := m.Close(bar), b.Close(bar)
		for k, v := range map[string]float64{
			"ema20": e20.Close(bar), "ema50": e50.Close(bar), "rsi14": rsi.Close(bar), "atr14": atr.Close(bar),
			"macd": mv.MACD, "macd_signal": mv.Signal, "macd_hist": mv.Hist,
			"bb_basis": bv.Basis, "bb_upper": bv.Upper, "bb_lower": bv.Lower,
		} {
			inc[k] = append(inc[k], v)
		}
	}

	for k, want := range ref {
		checkSeries(t, k+" batch", batch[k], want, refTol)
		checkSeries(t, k+" incremental", inc[k], want, refTol)
	}

	// The first defined bar of each, as docs/indicators.md states.
	first := map[string]int{"ema20": 19, "ema50": 49, "rsi14": 14, "atr14": 13, "macd": 25, "macd_signal": 33, "bb_basis": 19}
	for k, want := range first {
		got := -1
		for i, v := range batch[k] {
			if !math.IsNaN(v) {
				got = i
				break
			}
		}
		if got != want {
			t.Errorf("%s first defined at bar %d, want %d", k, got, want)
		}
	}
}
