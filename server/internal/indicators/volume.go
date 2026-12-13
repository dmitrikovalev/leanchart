package indicators

import (
	"math"
	"time"

	"charts/internal/market"
)

// ---------------------------------------------------------------------------
// VWAP (docs/indicators.md, "VWAP (session)")

// Session maps a bar's open time (Unix seconds) to the open time of its
// VWAP session.
type Session func(t int64) int64

// UTCDay is the session of crypto and FX: 00:00 UTC.
func UTCDay(t int64) int64 {
	d := t / 86400
	if t%86400 < 0 {
		d--
	}
	return d * 86400
}

// DailySession returns sessions that start at local midnight in loc: the
// trading day of an exchange in that timezone (equities). A nil loc or UTC
// gives UTCDay.
func DailySession(loc *time.Location) Session {
	if loc == nil || loc == time.UTC {
		return UTCDay
	}
	return func(t int64) int64 {
		y, m, d := time.Unix(t, 0).In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc).Unix()
	}
}

// VWAP is the session volume-weighted average of hlc3 = (h + l + c) / 3.
// It is undefined while the session's volume is 0, and for the rest of the
// session once a bar without volume (V = NaN) is seen. It is meant for
// intraday timeframes only.
type VWAP struct {
	session Session
	start   int64
	has     bool
	pv, vol float64
}

// NewVWAP returns a VWAP that resets at every session start; a nil session
// means UTCDay.
func NewVWAP(session Session) *VWAP {
	if session == nil {
		session = UTCDay
	}
	return &VWAP{session: session}
}

// Close appends a closed bar and returns the VWAP at it.
func (v *VWAP) Close(b market.Bar) float64 {
	if s := v.session(b.T); !v.has || s != v.start {
		v.start, v.has, v.pv, v.vol = s, true, 0, 0
	}
	v.pv += hlc3(b) * b.V
	v.vol += b.V
	return vwapOf(v.pv, v.vol)
}

// Update returns the provisional VWAP with b as the forming bar.
func (v *VWAP) Update(b market.Bar) float64 {
	pv, vol := v.pv, v.vol
	if s := v.session(b.T); !v.has || s != v.start {
		pv, vol = 0, 0
	}
	return vwapOf(pv+hlc3(b)*b.V, vol+b.V)
}

// Reset forgets every bar.
func (v *VWAP) Reset() {
	v.start, v.has, v.pv, v.vol = 0, false, 0, 0
}

func hlc3(b market.Bar) float64 { return (b.H + b.L + b.C) / 3 }

func vwapOf(pv, vol float64) float64 {
	if math.IsNaN(vol) || vol == 0 {
		return nan
	}
	return pv / vol
}

// VWAPSeries returns the session VWAP of bars; a nil session means UTCDay.
func VWAPSeries(dst []float64, bars []market.Bar, session Session) []float64 {
	if session == nil {
		session = UTCDay
	}
	out := resize(dst, len(bars))
	var start int64
	pv, vol := 0.0, 0.0
	for i, b := range bars {
		if s := session(b.T); i == 0 || s != start {
			start, pv, vol = s, 0, 0
		}
		pv += (b.H + b.L + b.C) / 3 * b.V
		vol += b.V
		if math.IsNaN(vol) || vol == 0 {
			out[i] = nan
		} else {
			out[i] = pv / vol
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Volume SMA (docs/indicators.md, "Volume SMA(20)")

// VolumeSMA is the SMA(n) of the volume. It is undefined while any bar in
// its window has no volume.
type VolumeSMA struct{ s SMA }

// NewVolumeSMA returns a volume SMA of period n (n >= 1).
func NewVolumeSMA(n int) *VolumeSMA { return &VolumeSMA{s: *NewSMA(n)} }

// Close appends a closed bar and returns the volume SMA at it.
func (v *VolumeSMA) Close(b market.Bar) float64 { return v.s.CloseValue(b.V) }

// Update returns the provisional volume SMA with b as the forming bar.
func (v *VolumeSMA) Update(b market.Bar) float64 { return v.s.UpdateValue(b.V) }

// Reset forgets every bar.
func (v *VolumeSMA) Reset() { v.s.Reset() }

// VolumeSMASeries returns the SMA(n) of the volumes of bars.
func VolumeSMASeries(dst []float64, bars []market.Bar, n int) []float64 {
	return smaInto(resize(dst, len(bars)), n, func(i int) float64 { return bars[i].V })
}
