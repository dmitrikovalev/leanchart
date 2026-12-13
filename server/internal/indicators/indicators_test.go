package indicators

import (
	"math"
	"testing"
	"time"

	"charts/internal/market"
)

const tol = 1e-9

var N = math.NaN()

func closes(cs ...float64) []market.Bar {
	bars := make([]market.Bar, len(cs))
	for i, c := range cs {
		bars[i] = market.Bar{T: int64(i) * 3600, O: c, H: c, L: c, C: c, V: 1}
	}
	return bars
}

func same(a, b, eps float64) bool {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.IsNaN(a) && math.IsNaN(b)
	}
	return math.Abs(a-b) <= eps
}

func checkSeries(t *testing.T, name string, got, want []float64, eps float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", name, len(got), len(want))
	}
	for i := range want {
		if !same(got[i], want[i], eps) {
			t.Errorf("%s[%d] = %v, want %v", name, i, got[i], want[i])
		}
	}
}

// Hand-checked values; the first defined bar of each is the boundary case.
func TestHandChecked(t *testing.T) {
	bars := closes(1, 3, 2, 5, 4, 6)
	cases := []struct {
		name  string
		batch []float64
		inc   func(market.Bar) float64
		want  []float64
	}{
		// SMA(3): (1+3+2)/3, (3+2+5)/3, (2+5+4)/3, (5+4+6)/3.
		{"SMA3", SMASeries(nil, bars, 3), NewSMA(3).Close, []float64{N, N, 2, 10.0 / 3, 11.0 / 3, 5}},
		// EMA(3), α = 0.5: seed (1+3+2)/3 = 2, then 3.5, 3.75, 4.875.
		{"EMA3", EMASeries(nil, bars, 3), NewEMA(3).Close, []float64{N, N, 2, 3.5, 3.75, 4.875}},
		// EMA(2), α = 2/3: seed 2, then 2, 4, 4, 16/3.
		{"EMA2", EMASeries(nil, bars, 2), NewEMA(2).Close, []float64{N, 2, 2, 4, 4, 16.0 / 3}},
		// RMA(3): seed 2, then (2·2+5)/3 = 3, (3·2+4)/3 = 10/3, (10/3·2+6)/3 = 38/9.
		{"RMA3", RMAOf(nil, []float64{1, 3, 2, 5, 4, 6}, 3), NewRMA(3).Close, []float64{N, N, 2, 3, 10.0 / 3, 38.0 / 9}},
		// RSI(2): changes +2, −1, +3, −1, +2.
		// bar 2: up (2+0)/2 = 1, down (0+1)/2 = 0.5 → 100 − 100/3.
		// bar 3: up (1+3)/2 = 2, down (0.5+0)/2 = 0.25 → 100 − 100/9.
		// bar 4: up (2+0)/2 = 1, down (0.25+1)/2 = 0.625 → 100 − 100/2.6.
		// bar 5: up (1+2)/2 = 1.5, down (0.625+0)/2 = 0.3125 → 100 − 100/5.8.
		{"RSI2", RSISeries(nil, bars, 2), NewRSI(2).Close, []float64{N, N, 100 - 100.0/3, 100 - 100.0/9, 100 - 100/2.6, 100 - 100/(1+1.5/0.3125)}},
	}
	for _, c := range cases {
		checkSeries(t, c.name+" batch", c.batch, c.want, 1e-12)
		inc := make([]float64, len(bars))
		for i, b := range bars {
			inc[i] = c.inc(b)
		}
		checkSeries(t, c.name+" incremental", inc, c.want, 1e-12)
	}
}

func TestRSIZeroLossAndZeroGain(t *testing.T) {
	up := closes(1, 2, 3, 4, 5)
	if got := RSISeries(nil, up, 3); got[3] != 100 || got[4] != 100 {
		t.Errorf("rising RSI = %v, want 100 from bar 3", got)
	}
	down := closes(5, 4, 3, 2, 1)
	if got := RSISeries(nil, down, 3); got[3] != 0 || got[4] != 0 {
		t.Errorf("falling RSI = %v, want 0 from bar 3", got)
	}
	// Flat: no gain and no loss; the doc's order gives 100.
	if got := RSISeries(nil, closes(7, 7, 7, 7), 3); got[3] != 100 {
		t.Errorf("flat RSI = %v, want 100", got)
	}
}

func TestMACDHandChecked(t *testing.T) {
	// MACD(2, 3, 2) over 1, 3, 2, 5, 4, 6: EMA2 = _, 2, 2, 4, 4, 16/3;
	// EMA3 = _, _, 2, 3.5, 3.75, 4.875; MACD = _, _, 0, 0.5, 0.25, 11/24;
	// signal (EMA2 of MACD) seeded at bar 3 with (0+0.5)/2 = 0.25, then
	// 2/3·0.25 + 1/3·0.25 = 0.25, then 2/3·11/24 + 1/3·0.25 = 7/18.
	bars := closes(1, 3, 2, 5, 4, 6)
	want := []MACDValue{
		{N, N, N}, {N, N, N}, {0, N, N}, {0.5, 0.25, 0.25}, {0.25, 0.25, 0}, {11.0 / 24, 7.0 / 18, 11.0/24 - 7.0/18},
	}
	inc := NewMACD(2, 3, 2)
	for i, got := range MACDSeries(nil, bars, 2, 3, 2) {
		g2 := inc.Close(bars[i])
		for _, g := range []MACDValue{got, g2} {
			if !same(g.MACD, want[i].MACD, 1e-12) || !same(g.Signal, want[i].Signal, 1e-12) || !same(g.Hist, want[i].Hist, 1e-12) {
				t.Errorf("MACD[%d] = %+v, want %+v", i, g, want[i])
			}
		}
	}
}

func TestBollingerHandChecked(t *testing.T) {
	// Window 1, 2, 3: mean 2, population σ = sqrt(2/3).
	bars := closes(1, 2, 3, 6)
	sd := math.Sqrt(2.0 / 3)
	// Window 2, 3, 6: mean 11/3, deviations −5/3, −2/3, 7/3 → σ² = 78/27.
	sd2 := math.Sqrt(78.0 / 27)
	want := []Band{{N, N, N}, {N, N, N}, {2, 2 + 2*sd, 2 - 2*sd}, {11.0 / 3, 11.0/3 + 2*sd2, 11.0/3 - 2*sd2}}
	inc := NewBollinger(3, 2)
	for i, got := range BollingerSeries(nil, bars, 3, 2) {
		g2 := inc.Close(bars[i])
		for _, g := range []Band{got, g2} {
			if !same(g.Basis, want[i].Basis, 1e-12) || !same(g.Upper, want[i].Upper, 1e-12) || !same(g.Lower, want[i].Lower, 1e-12) {
				t.Errorf("BB[%d] = %+v, want %+v", i, g, want[i])
			}
		}
	}
}

func TestATRHandChecked(t *testing.T) {
	bars := []market.Bar{
		{H: 10, L: 8, C: 9},     // TR = h − l = 2 (first bar)
		{H: 11, L: 9, C: 10},    // max(2, |11−9|, |9−9|) = 2
		{H: 15, L: 14, C: 14.5}, // gap: max(1, |15−10|, |14−10|) = 5
		{H: 14, L: 12.5, C: 13}, // max(1.5, |14−14.5|, |12.5−14.5|) = 2
	}
	checkSeries(t, "TR", TrueRangeSeries(nil, bars), []float64{2, 2, 5, 2}, 0)
	// ATR(2): seed (2+2)/2 = 2, then (2+5)/2 = 3.5, then (3.5+2)/2 = 2.75.
	want := []float64{N, 2, 3.5, 2.75}
	checkSeries(t, "ATR batch", ATRSeries(nil, bars, 2), want, 1e-12)
	a := NewATR(2)
	for i, b := range bars {
		if got := a.Close(b); !same(got, want[i], 1e-12) {
			t.Errorf("ATR incremental[%d] = %v, want %v", i, got, want[i])
		}
	}
}

func TestVWAPSessionsAndMissingVolume(t *testing.T) {
	day := int64(86400)
	bars := []market.Bar{
		{T: 0, H: 3, L: 1, C: 2, V: 10},                    // hlc3 2 → 2
		{T: 3600, H: 6, L: 3, C: 3, V: 30},                 // hlc3 4 → (20+120)/40 = 3.5
		{T: day, H: 10, L: 10, C: 10, V: 0},                // new session, zero volume → undefined
		{T: day + 3600, H: 12, L: 9, C: 9, V: 5},           // hlc3 10 → 10
		{T: 2 * day, H: 5, L: 5, C: 5, V: market.NoVolume}, // no volume → undefined
		{T: 2*day + 3600, H: 6, L: 6, C: 6, V: 4},          // still undefined for this session
		{T: 3 * day, H: 7, L: 7, C: 7, V: 1},               // next session recovers
	}
	want := []float64{2, 3.5, N, 10, N, N, 7}
	checkSeries(t, "VWAP batch", VWAPSeries(nil, bars, nil), want, 1e-12)
	v := NewVWAP(nil)
	for i, b := range bars {
		if got := v.Close(b); !same(got, want[i], 1e-12) {
			t.Errorf("VWAP incremental[%d] = %v, want %v", i, got, want[i])
		}
	}
}

func TestDailySessionInExchangeTimezone(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	s := DailySession(ny)
	// 2026-12-14 03:00 UTC is 2026-12-13 22:00 in New York (UTC−5).
	at := time.Date(2026, 12, 14, 3, 0, 0, 0, time.UTC).Unix()
	if got, want := s(at), time.Date(2026, 12, 13, 0, 0, 0, 0, ny).Unix(); got != want {
		t.Errorf("session = %v, want %v", time.Unix(got, 0).UTC(), time.Unix(want, 0).UTC())
	}
	if got := UTCDay(-1); got != -86400 {
		t.Errorf("UTCDay(-1) = %d", got)
	}
}

func TestNoVolumeIsUndefinedNeverZero(t *testing.T) {
	bars := closes(1, 2, 3, 4, 5)
	for i := range bars {
		bars[i].V = market.NoVolume
	}
	for i, v := range VolumeSMASeries(nil, bars, 2) {
		if !math.IsNaN(v) {
			t.Fatalf("volume SMA[%d] = %v, want undefined", i, v)
		}
	}
	for i, v := range VWAPSeries(nil, bars, nil) {
		if !math.IsNaN(v) {
			t.Fatalf("VWAP[%d] = %v, want undefined", i, v)
		}
	}
	s := NewVolumeSMA(2)
	for _, b := range bars {
		if v := s.Close(b); !math.IsNaN(v) {
			t.Fatalf("incremental volume SMA = %v, want undefined", v)
		}
	}
	// One bar without volume makes every window containing it undefined.
	mixed := closes(1, 2, 3, 4, 5)
	mixed[2].V = market.NoVolume
	checkSeries(t, "mixed volume SMA", VolumeSMASeries(nil, mixed, 2), []float64{N, 1, N, N, 1}, 0)
}

func TestEMASkipsLeadingUndefined(t *testing.T) {
	// The MACD signal case: the seed is the SMA of the first n defined values.
	x := []float64{N, N, 2, 4, 6, 8}
	want := []float64{N, N, N, 3, 4.5, 6.25} // EMA(2): seed (2+4)/2 = 3, α = 2/3
	want[4] = 2.0/3*6 + 1.0/3*3
	want[5] = 2.0/3*8 + 1.0/3*want[4]
	checkSeries(t, "EMAOf", EMAOf(nil, x, 2), want, 1e-12)
	e := NewEMA(2)
	for i, v := range x {
		if got := e.CloseValue(v); !same(got, want[i], 1e-12) {
			t.Errorf("EMA incremental[%d] = %v, want %v", i, got, want[i])
		}
	}
}

func TestPeriodMustBePositive(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewSMA(0) did not panic")
		}
	}()
	NewSMA(0)
}
