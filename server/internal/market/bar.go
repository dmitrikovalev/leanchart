package market

import (
	"math"
	"strconv"
)

// Bar is one candle. V is NaN when the data source has no volume (crypto and
// FX on Twelve Data may have none): missing volume is never zero (plan §4.2).
type Bar struct {
	T          int64 // open time, Unix seconds
	O, H, L, C float64
	V          float64
}

// Tick is one price from a feed.
type Tick struct {
	Symbol string
	TS     int64   // exchange time, Unix ms
	Price  float64 //
	Volume float64 // traded volume since the previous tick; NaN if unknown
	Recv   int64   // server receive time, Unix ms (tick-to-pixel, plan D15)
}

// NoVolume is the V of a bar from a source without volume.
var NoVolume = math.NaN()

// HasVolume reports whether v carries a volume.
func HasVolume(v float64) bool { return !math.IsNaN(v) }

// Aggregate builds bars of tf from finer, ascending bars. Bars of the result
// open at tf.Start of their first input bar's open time. The volume of a
// result bar is NaN when every input bar has none.
func Aggregate(bars []Bar, tf TF) []Bar {
	out := make([]Bar, 0, len(bars)/2+1)
	for _, b := range bars {
		open := tf.Start(b.T)
		if n := len(out); n > 0 && out[n-1].T == open {
			a := &out[n-1]
			a.H = max(a.H, b.H)
			a.L = min(a.L, b.L)
			a.C = b.C
			a.V = addVolume(a.V, b.V)
			continue
		}
		out = append(out, Bar{T: open, O: b.O, H: b.H, L: b.L, C: b.C, V: b.V})
	}
	return out
}

func addVolume(acc, v float64) float64 {
	switch {
	case math.IsNaN(v):
		return acc
	case math.IsNaN(acc):
		return v
	default:
		return acc + v
	}
}

// AppendBarJSON appends b as the JSON array [t,o,h,l,c,v]; v is null when the
// bar has no volume. It allocates nothing beyond growing dst.
func AppendBarJSON(dst []byte, b Bar) []byte {
	dst = append(dst, '[')
	dst = strconv.AppendInt(dst, b.T, 10)
	for _, f := range [...]float64{b.O, b.H, b.L, b.C} {
		dst = append(dst, ',')
		dst = AppendFloatJSON(dst, f)
	}
	dst = append(dst, ',')
	dst = AppendFloatJSON(dst, b.V)
	return append(dst, ']')
}

// AppendFloatJSON appends f in the shortest form that round-trips, or null
// for NaN and infinities (which JSON cannot carry).
func AppendFloatJSON(dst []byte, f float64) []byte {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return append(dst, "null"...)
	}
	return strconv.AppendFloat(dst, f, 'f', -1, 64)
}
