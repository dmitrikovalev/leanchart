// Package market holds the shared contract of the server: bars, ticks, the
// timeframe ladder, candle aggregation and tile addressing.
//
// Times: a bar's T is its open time in Unix seconds (UTC). Tick times are
// Unix milliseconds. Twelve Data stamps ticks with whole seconds
// (docs/twelvedata-api.md); synthetic feeds use the full resolution.
//
// web/src/data/market.ts mirrors this file; the vectors in
// testdata/aggregation keep the two in step (plan D3).
package market

import (
	"time"
)

// TF is a timeframe of the ladder (plan §4.2).
type TF uint8

const (
	M1 TF = iota
	M5
	M15
	M30
	H1
	H4
	D1
	W1
	MN1
	NumTF
)

var (
	tfNames   = [NumTF]string{"1m", "5m", "15m", "30m", "1h", "4h", "1D", "1W", "1M"}
	tdNames   = [NumTF]string{"1min", "5min", "15min", "30min", "1h", "4h", "1day", "1week", "1month"}
	tfSeconds = [NumTF]int64{60, 300, 900, 1800, 3600, 14400, 86400, 604800, 0}
)

// weekOrigin moves the Unix epoch (a Thursday) to Monday 1970-01-05, so weeks
// open on Monday 00:00 UTC. Twelve Data's own 1week boundary is checked on the
// day (docs/twelvedata-api.md, "Check in the first 15 minutes").
const weekOrigin = 4 * 86400

// All lists the ladder from the finest timeframe to the coarsest.
var All = [NumTF]TF{M1, M5, M15, M30, H1, H4, D1, W1, MN1}

// ParseTF accepts the ladder names ("1m", "1h", "1D") and, case-insensitively
// for the multi-letter ones, a few aliases ("D", "W", "M", "1d", "1w").
func ParseTF(s string) (TF, bool) {
	for i, n := range tfNames {
		if s == n {
			return TF(i), true
		}
	}
	switch s {
	case "D", "1d", "d":
		return D1, true
	case "W", "1w", "w":
		return W1, true
	case "M", "1mo", "1mon":
		return MN1, true
	}
	return 0, false
}

func (tf TF) String() string {
	if tf >= NumTF {
		return "?"
	}
	return tfNames[tf]
}

// TwelveData is the interval name of Twelve Data's REST API.
func (tf TF) TwelveData() string { return tdNames[tf] }

// Seconds is the nominal length; a month counts as 30 days.
func (tf TF) Seconds() int64 {
	if tf == MN1 {
		return 30 * 86400
	}
	return tfSeconds[tf]
}

// Start returns the open time of the bar that contains t (Unix seconds).
func (tf TF) Start(t int64) int64 {
	switch tf {
	case MN1:
		y, m, _ := time.Unix(t, 0).UTC().Date()
		return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).Unix()
	case W1:
		return floorDiv(t-weekOrigin, tfSeconds[W1])*tfSeconds[W1] + weekOrigin
	default:
		s := tfSeconds[tf]
		return floorDiv(t, s) * s
	}
}

// Next returns the open time of the bar after the one that opens at open.
func (tf TF) Next(open int64) int64 {
	if tf == MN1 {
		return time.Unix(open, 0).UTC().AddDate(0, 1, 0).Unix()
	}
	return open + tfSeconds[tf]
}

// TileBars is the number of bar slots in one history tile: one Twelve Data
// request with outputsize=5000 (plan D7).
const TileBars = 5000

// TileIndex returns the index of the tile that holds the bar opening at t.
// Tiles cover fixed, time-aligned ranges, so an index never shifts when bars
// arrive (plan D7).
func TileIndex(tf TF, t int64) int64 {
	switch tf {
	case MN1:
		y, m, _ := time.Unix(t, 0).UTC().Date()
		return floorDiv(int64(y)*12+int64(m)-1, TileBars)
	case W1:
		return floorDiv(t-weekOrigin, tfSeconds[W1]*TileBars)
	default:
		return floorDiv(t, tfSeconds[tf]*TileBars)
	}
}

// TileSpan returns the open-time range [from, to) covered by tile i.
func TileSpan(tf TF, i int64) (from, to int64) {
	switch tf {
	case MN1:
		month := func(n int64) int64 {
			return time.Date(int(floorDiv(n, 12)), time.Month(n-floorDiv(n, 12)*12+1), 1, 0, 0, 0, 0, time.UTC).Unix()
		}
		return month(i * TileBars), month((i + 1) * TileBars)
	case W1:
		span := tfSeconds[W1] * TileBars
		return i*span + weekOrigin, (i+1)*span + weekOrigin
	default:
		span := tfSeconds[tf] * TileBars
		return i * span, (i + 1) * span
	}
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}
