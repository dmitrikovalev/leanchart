package insight

import (
	"math"
	"strconv"
	"time"

	"charts/internal/market"
)

// The output follows the agent-facing fixtures in testdata/insight (plan
// §4.6: "the contract is the fixture"): field names, ISO 8601 UTC times and
// evidence strings with timestamps and prices. Struct field order is the
// JSON key order.

// Event types.
const (
	BreakoutUp        = "breakout_up"     // a close above a level by more than BreakK·ATR
	BreakoutDown      = "breakout_down"   // a close below a level by more than BreakK·ATR
	FalseBreakout     = "false_breakout"  // above a level and back below: wick or close form
	FalseBreakdown    = "false_breakdown" // below a level and back above: wick or close form
	VolumeSpike       = "volume_spike"    // volume z-score above SpikeZ
	RangeSpike        = "range_spike"     // true-range z-score above SpikeZ, for symbols without volume
	BullishDivergence = "bullish_divergence"
	BearishDivergence = "bearish_divergence"
)

// Trend directions.
const (
	Up       = "up"
	Down     = "down"
	Sideways = "sideways"
)

// Time is a Unix time in seconds, written as ISO 8601 UTC
// ("2026-12-13T14:05:12Z").
type Time int64

// MarshalJSON writes t as an ISO 8601 UTC string.
func (t Time) MarshalJSON() ([]byte, error) {
	return time.Unix(int64(t), 0).UTC().AppendFormat(make([]byte, 0, 22), `"2006-01-02T15:04:05Z"`), nil
}

// IsZero reports an unset time, for omitzero.
func (t Time) IsZero() bool { return t == 0 }

func (t Time) String() string { return time.Unix(int64(t), 0).UTC().Format(time.RFC3339) }

// Opt is a number that may be undefined (NaN). An undefined Opt is left out
// of the JSON (omitzero), never written as 0.
type Opt float64

// IsZero reports an undefined value, for omitzero.
func (o Opt) IsZero() bool { return math.IsNaN(float64(o)) || math.IsInf(float64(o), 0) }

// MarshalJSON writes the number, or null if it is undefined.
func (o Opt) MarshalJSON() ([]byte, error) {
	if o.IsZero() {
		return []byte("null"), nil
	}
	return strconv.AppendFloat(nil, float64(o), 'f', -1, 64), nil
}

// Span is a time range [From, To).
type Span struct {
	From Time `json:"from"`
	To   Time `json:"to"`
}

// Chart is the description of a symbol and timeframe: layers 2 and 3 of
// plan §4.6 (describe_chart; describe_view embeds the same parts).
type Chart struct {
	Symbol      string      `json:"symbol"`
	TF          string      `json:"tf"`
	Range       *Span       `json:"range,omitempty"`
	AsOf        Time        `json:"as_of"`
	BarComplete bool        `json:"bar_complete"`
	Price       *Price      `json:"price,omitempty"`
	Bars        []Bar       `json:"bars,omitempty"`
	Trend       *Trend      `json:"trend,omitempty"`
	Levels      []Level     `json:"levels,omitzero"` // [] when there are none; left out in brief
	Momentum    *Momentum   `json:"momentum,omitempty"`
	Indicators  *Indicators `json:"indicators,omitempty"`
	Volatility  *Volatility `json:"volatility,omitempty"`
	Events      []Event     `json:"events,omitzero"` // [] when there are none; left out in brief
	Swings      []Swing     `json:"swings,omitempty"`
	MTF         MTF         `json:"mtf,omitzero"`
	Context     string      `json:"context,omitempty"`
	Summary     string      `json:"summary"`
	Attribution string      `json:"attribution,omitempty"`
}

// Price is the last price and the day's statistics.
type Price struct {
	Last        float64 `json:"last"`
	Chg24hPct   Opt     `json:"chg_24h_pct,omitzero"`
	ChgTodayPct Opt     `json:"chg_today_pct,omitzero"`
	DayHigh     Opt     `json:"day_high,omitzero"`
	DayLow      Opt     `json:"day_low,omitzero"`
}

// Bar is one candle of a described range.
type Bar struct {
	T Time    `json:"t"`
	O float64 `json:"o"`
	H float64 `json:"h"`
	L float64 `json:"l"`
	C float64 `json:"c"`
	V Opt     `json:"v,omitzero"`
}

// Trend is the direction of the market with its evidence.
type Trend struct {
	Dir      string   `json:"dir"`            // up, down or sideways
	Since    Time     `json:"since,omitzero"` // first swing of the current sequence
	Strength float64  `json:"strength"`       // 0..1
	Evidence []string `json:"evidence,omitempty"`
}

// Level is a support or resistance level: a cluster of swing prices.
type Level struct {
	Price     float64 `json:"price"`
	Kind      string  `json:"kind"` // support (below the last price) or resistance
	Touches   int     `json:"touches"`
	Strength  float64 `json:"strength,omitzero"` // 0..1, from touches and recency; left out in brief
	TouchedAt []Time  `json:"touched_at,omitempty"`
	Evidence  string  `json:"evidence,omitempty"`
}

// Momentum holds the oscillators.
type Momentum struct {
	RSI14      Opt    `json:"rsi14,omitzero"`
	MACD       Opt    `json:"macd,omitzero"`
	MACDSignal Opt    `json:"macd_signal,omitzero"`
	MACDHist   Opt    `json:"macd_hist,omitzero"`
	State      string `json:"state,omitempty"`
}

// Indicators holds the overlay values at the last bar.
type Indicators struct {
	EMA20   Opt `json:"ema20,omitzero"`
	EMA50   Opt `json:"ema50,omitzero"`
	BBUpper Opt `json:"bb_upper,omitzero"`
	BBLower Opt `json:"bb_lower,omitzero"`
	VWAP    Opt `json:"vwap,omitzero"`
}

// Volatility is the ATR and its percentile in the history held.
type Volatility struct {
	ATR14                   Opt `json:"atr14,omitzero"`
	ATRPercentileWindowBars int `json:"atr_percentile_window_bars,omitempty"`
	ATRPercentile           Opt `json:"atr_percentile,omitzero"`
}

// Event is a structural event on a closed bar.
type Event struct {
	T        Time   `json:"t"`
	Type     string `json:"type"`
	Level    Opt    `json:"level,omitzero"`
	Evidence string `json:"evidence"`
}

// Swing is a zigzag pivot (full detail only).
type Swing struct {
	T         Time    `json:"t"`
	Kind      string  `json:"kind"` // high or low
	Price     float64 `json:"price"`
	Confirmed bool    `json:"confirmed"` // false for the last, still moving pivot
}

// MTF holds the trend direction per timeframe; it is written as an object
// in ladder order ({"15m":"down","1h":"down","4h":"up","1D":"up"}).
type MTF struct {
	dir [market.NumTF]string
}

// Set records the trend direction of tf.
func (m *MTF) Set(tf market.TF, dir string) {
	if tf < market.NumTF {
		m.dir[tf] = dir
	}
}

// Dir returns the direction recorded for tf, or "".
func (m MTF) Dir(tf market.TF) string {
	if tf < market.NumTF {
		return m.dir[tf]
	}
	return ""
}

// IsZero reports whether no timeframe is set, for omitzero.
func (m MTF) IsZero() bool { return m == MTF{} }

// MarshalJSON writes the set timeframes in ladder order.
func (m MTF) MarshalJSON() ([]byte, error) {
	b := []byte{'{'}
	for _, tf := range market.All {
		if m.dir[tf] == "" {
			continue
		}
		if len(b) > 1 {
			b = append(b, ',')
		}
		b = strconv.AppendQuote(b, tf.String())
		b = append(b, ':')
		b = strconv.AppendQuote(b, m.dir[tf])
	}
	return append(b, '}'), nil
}

// LevelsReport is the get_levels response.
type LevelsReport struct {
	Symbol      string  `json:"symbol"`
	TF          string  `json:"tf"`
	AsOf        Time    `json:"as_of"`
	Levels      []Level `json:"levels"`
	Attribution string  `json:"attribution,omitempty"`
}

// Alignment is the multi_timeframe response body: the trend per timeframe
// and whether they agree.
type Alignment struct {
	Trends  MTF    `json:"trends"`
	Aligned bool   `json:"aligned"` // every timeframe up, or every one down
	Bias    string `json:"bias"`    // up, down or mixed
	Summary string `json:"summary"`
}
