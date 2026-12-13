package insight

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"charts/internal/market"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

var contract = filepath.Join("..", "..", "..", "testdata")

const (
	fixtureAsOf = "2026-12-13T14:05:12Z"
	attribution = "Data provided by Twelve Data (https://twelvedata.com)"
)

// fixture is the BTC/USD 1h series of testdata/indicators: the candles the
// facts in testdata/insight were generated from. Its last bar (14:00) is
// forming, as of 14:05:12.
type fixture struct {
	bars    []market.Bar
	forming bool
	prec    int
}

func loadFixture(t testing.TB) fixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contract, "indicators", "BTC-USD_1h.candles.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		T        []int64    `json:"t"`
		O        []float64  `json:"o"`
		H        []float64  `json:"h"`
		L        []float64  `json:"l"`
		C        []float64  `json:"c"`
		V        []*float64 `json:"v"`
		Complete []bool     `json:"complete"`
		Prec     int        `json:"price_decimals"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	f := fixture{prec: c.Prec, forming: !c.Complete[len(c.Complete)-1]}
	for i := range c.T {
		v := market.NoVolume
		if c.V[i] != nil {
			v = *c.V[i]
		}
		f.bars = append(f.bars, market.Bar{T: c.T[i], O: c.O[i], H: c.H[i], L: c.L[i], C: c.C[i], V: v})
	}
	return f
}

func (f fixture) input(d Detail) Input {
	return Input{
		Symbol: "BTC/USD", TF: market.H1, Bars: f.bars, Forming: f.forming, AsOf: utc(fixtureAsOf),
		Precision: f.prec, Attribution: attribution, Detail: d,
	}
}

// tree is decoded JSON, addressed by dotted paths ("levels.0.price").
type tree = map[string]any

func toTree(t testing.TB, v any) tree {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m tree
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func readTree(t testing.TB, name string) tree {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(contract, "insight", name))
	if err != nil {
		t.Fatal(err)
	}
	var m tree
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func get(m any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch x := m.(type) {
		case map[string]any:
			m = x[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i >= len(x) {
				return nil
			}
			m = x[i]
		default:
			return nil
		}
	}
	return m
}

// The facts of testdata/insight, reproduced from the fixture candles: the 1h
// downtrend since 07:00, support at 46,500 with 3 touches (09:00, 11:00,
// 13:00 bars), the wick false breakdown on the 13:00 bar with its volume
// spike, and the indicator values.
func TestFixtureFacts(t *testing.T) {
	f := loadFixture(t)
	c := Describe(f.input(Standard))
	got := toTree(t, c)
	want := readTree(t, "describe_view_v_demo.json")

	for _, p := range []string{
		"as_of", "bar_complete",
		"price.last", "price.chg_today_pct", "price.day_high", "price.day_low",
		"trend.dir", "trend.since", "trend.evidence.0",
		"levels.0.price", "levels.0.kind", "levels.0.touches", "levels.0.evidence",
		"momentum.rsi14", "momentum.macd", "momentum.macd_signal", "momentum.macd_hist", "momentum.state",
		"indicators.ema20", "indicators.ema50",
		"volatility.atr14", "volatility.atr_percentile_window_bars", "volatility.atr_percentile",
		"events.0.t", "events.0.type", "events.0.level",
		"events.1.t", "events.1.type", "events.1.evidence",
		"attribution",
	} {
		if g, w := get(got, p), get(want, p); !reflect.DeepEqual(g, w) {
			t.Errorf("%s = %v, fixture has %v", p, g, w)
		}
	}

	// The rules as the task states them, independent of rounding.
	if c.Trend.Dir != Down || c.Trend.Since != Time(utc("2026-12-13T07:00:00Z")) {
		t.Errorf("trend = %+v, want down since 07:00", c.Trend)
	}
	atr := float64(c.Volatility.ATR14)
	var support *Level
	for i, l := range c.Levels {
		if l.Kind == "support" && math.Abs(l.Price-46500) <= 0.5*atr {
			support = &c.Levels[i]
		}
	}
	if support == nil || support.Touches != 3 {
		t.Fatalf("no support within 0.5·ATR (%v) of 46,500 with 3 touches: %+v", 0.5*atr, c.Levels)
	}
	fb := c.Events[0]
	if fb.Type != FalseBreakdown || fb.T != Time(utc("2026-12-13T13:00:00Z")) || math.Abs(float64(fb.Level)-46500) > 0.5*atr {
		t.Errorf("first event = %+v, want the false breakdown of 46,500 on the 13:00 bar", fb)
	}
	for _, s := range []string{"46,430.00", "46,500", "13:00", "46,556.97"} {
		if !strings.Contains(fb.Evidence, s) {
			t.Errorf("false breakdown evidence %q lacks %q", fb.Evidence, s)
		}
	}
	for _, s := range []string{"downtrend since 07:00 UTC", "lower highs 47,120 / 46,950 / 46,810",
		"46,500 support (3 touches)", "false breakdown below 46,500 to 46,430 at 13:00 UTC on 3.9x volume", "RSI 39.4"} {
		if !strings.Contains(c.Summary, s) {
			t.Errorf("summary %q lacks %q", c.Summary, s)
		}
	}
}

// The 13:00 question (describe_chart with a range), as in
// describe_chart_BTC-USD_13h.json: the bar, both events and the context.
func TestFixtureRange(t *testing.T) {
	f := loadFixture(t)
	in := f.input(Standard)
	in.Range = &Span{From: Time(utc("2026-12-13T13:00:00Z")), To: Time(utc("2026-12-13T14:00:00Z"))}
	c := Describe(in)
	want := readTree(t, "describe_chart_BTC-USD_13h.json")
	if c.Context != get(want, "context") {
		t.Errorf("context = %q, fixture has %q", c.Context, get(want, "context"))
	}
	if len(c.Bars) != 1 || c.Bars[0].T != Time(utc("2026-12-13T13:00:00Z")) || c.Bars[0].L != 46430 {
		t.Errorf("bars = %+v, want the 13:00 bar", c.Bars)
	}
	if len(c.Events) != 2 || c.Events[0].Type != FalseBreakdown || c.Events[1].Evidence != get(want, "events.1.evidence") {
		t.Errorf("events = %+v", c.Events)
	}
	if !strings.HasPrefix(c.Summary, "13:00–14:00 UTC: false breakdown below 46,500 to 46,430") {
		t.Errorf("summary = %q", c.Summary)
	}
	if c.Trend != nil || c.Levels != nil {
		t.Error("a standard range description carries the whole-chart trend and levels")
	}
}

// minutes builds 1-minute bars through anchors (minute, price) inside the
// hour bar b, linear in between: each 1-minute bar is one price, like the
// minute path the fixtures were generated from.
func minutes(b market.Bar, n int, anchors ...[2]float64) []market.Bar {
	out := make([]market.Bar, n)
	for m := range n {
		k := 0
		for k+1 < len(anchors)-1 && anchors[k+1][0] <= float64(m) {
			k++
		}
		a0, a1 := anchors[k], anchors[min(k+1, len(anchors)-1)]
		p := a0[1]
		if a1[0] > a0[0] {
			p = a0[1] + (a1[1]-a0[1])*(float64(m)-a0[0])/(a1[0]-a0[0])
		}
		if float64(m) >= a1[0] {
			p = a1[1]
		}
		p = math.Round(p*100) / 100
		out[m] = market.Bar{T: b.T + int64(m)*60, O: p, H: p, L: p, C: p, V: 1}
	}
	return out
}

// fineFixture is a minute path for the last 26 hours of the fixture that
// agrees with every hour bar, with the scenario's minutes: lows at 09:20,
// 11:35 and 13:10; 46,500 broken at 13:01 and held from 13:36.
func fineFixture(f fixture) []market.Bar {
	var fine []market.Bar
	n := len(f.bars)
	for i := n - 26; i < n; i++ {
		b := f.bars[i]
		var a [][2]float64
		switch clock(b.T) {
		case "09:00":
			a = [][2]float64{{0, b.O}, {20, b.L}, {59, b.C}}
		case "11:00":
			a = [][2]float64{{0, b.O}, {35, b.L}, {59, b.C}}
		case "13:00":
			a = [][2]float64{{0, b.O}, {10, b.L}, {35, 46499.5}, {36, 46503}, {50, b.H}, {59, b.C}}
		case "14:00": // forming: 14:00–14:05
			fine = append(fine, minutes(b, 6, [2]float64{0, b.O}, [2]float64{5, b.C})...)
			continue
		default:
			if bullish(b) {
				a = [][2]float64{{0, b.O}, {15, b.L}, {45, b.H}, {59, b.C}}
			} else {
				a = [][2]float64{{0, b.O}, {15, b.H}, {45, b.L}, {59, b.C}}
			}
		}
		fine = append(fine, minutes(b, 60, a...)...)
	}
	return fine
}

func TestFineBarsGiveMinuteTimes(t *testing.T) {
	f := loadFixture(t)
	in := f.input(Full)
	in.Fine = fineFixture(f)
	c := Describe(in)
	want := readTree(t, "describe_view_v_demo.json")

	if got := toTree(t, c.Levels[0]); !reflect.DeepEqual(get(got, "touched_at"), get(want, "levels.0.touched_at")) {
		t.Errorf("touched_at = %v, fixture has %v", get(got, "touched_at"), get(want, "levels.0.touched_at"))
	}
	if c.Events[0].Evidence != get(want, "events.0.evidence") {
		t.Errorf("false breakdown evidence\n got %q\nwant %q", c.Events[0].Evidence, get(want, "events.0.evidence"))
	}
	if c.Price.Chg24hPct.IsZero() || float64(c.Price.ChgTodayPct) != -2.1 || float64(c.Price.DayLow) != 46430 {
		t.Errorf("price = %+v", c.Price)
	}
}

// keyPaths lists every key path of a JSON value; array elements are "[]".
func keyPaths(v any, prefix string, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			p := k
			if prefix != "" {
				p = prefix + "." + k
			}
			out[p] = true
			keyPaths(e, p, out)
		}
	case []any:
		for _, e := range x {
			keyPaths(e, prefix+"[]", out)
		}
	}
}

// TestOutputShape checks the field names against the fixtures the chat
// model was evaluated on, and the whole output against golden files.
func TestOutputShape(t *testing.T) {
	f := loadFixture(t)
	known := map[string]bool{}
	for _, name := range []string{"describe_view_v_demo.json", "describe_chart_BTC-USD_4h.json",
		"describe_chart_BTC-USD_13h.json", "describe_chart_ETH-USD_1h.json", "describe_chart_SOL-USD_1h.json",
		"get_levels_BTC-USD_1h.json"} {
		m := readTree(t, name)
		delete(m, "view") // describe_view's own part, not insight's
		keyPaths(m, "", known)
	}
	var mtf MTF
	for tf, d := range map[market.TF]string{market.M15: Down, market.H4: Up, market.D1: Up} {
		mtf.Set(tf, d)
	}
	std := f.input(Standard)
	std.MTF = &mtf
	brief := f.input(Brief)
	brief.MTF = &mtf
	rng := f.input(Standard)
	rng.Range = &Span{From: Time(utc("2026-12-13T12:30:00Z")), To: Time(utc("2026-12-13T14:00:00Z"))}
	outputs := map[string]any{
		"standard":   Describe(std),
		"brief":      Describe(brief),
		"range":      Describe(rng),
		"get_levels": GetLevels(f.input(Standard)),
	}
	for name, v := range outputs {
		ours := map[string]bool{}
		keyPaths(toTree(t, v), "", ours)
		for p := range ours {
			if !known[p] {
				t.Errorf("%s: field %q is not in the testdata/insight fixtures", name, p)
			}
		}
	}
	if c := outputs["standard"].(Chart); c.MTF.Dir(market.H1) != Down {
		t.Errorf("mtf 1h = %q, want the chart's own trend", c.MTF.Dir(market.H1))
	}

	outputs["full"] = Describe(f.input(Full))
	got, err := json.MarshalIndent(outputs, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "describe_btc_1h.golden.json")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != string(got)+"\n" {
		t.Errorf("%s differs from the output; rerun with -update only if the change is intended:\n%s", path, got)
	}
}

// TestTokenBudget keeps the detail levels near their budgets (plan §4.6:
// brief ~150, standard ~400, full ~1,500 tokens), counted as compact JSON
// at ~4 bytes per token. For scale: the describe_view fixture the chat model
// was evaluated on is 2,013 bytes.
func TestTokenBudget(t *testing.T) {
	f := loadFixture(t)
	var mtf MTF
	for _, tf := range DefaultMTF {
		mtf.Set(tf, Up)
	}
	for d, maxBytes := range map[Detail]int{Brief: 700, Standard: 1650, Full: 6000} {
		in := f.input(d)
		in.MTF = &mtf
		b, _ := json.Marshal(Describe(in))
		if len(b) > maxBytes {
			t.Errorf("%s: %d bytes of JSON (~%d tokens), budget %d bytes", d, len(b), len(b)/4, maxBytes)
		}
	}
}

func TestGetLevels(t *testing.T) {
	f := loadFixture(t)
	r := GetLevels(f.input(Standard))
	if r.Symbol != "BTC/USD" || r.TF != "1h" || r.Attribution != attribution || len(r.Levels) < 3 {
		t.Fatalf("report = %+v", r)
	}
	l := r.Levels[0]
	want := []Time{Time(utc("2026-12-13T09:00:00Z")), Time(utc("2026-12-13T11:00:00Z")), Time(utc("2026-12-13T13:00:00Z"))}
	if l.Price != 46500 || l.Kind != "support" || !slices.Equal(l.TouchedAt, want) {
		t.Errorf("nearest level = %+v", l)
	}
	last := f.bars[len(f.bars)-1].C
	for i := 1; i < len(r.Levels); i++ {
		if math.Abs(r.Levels[i].Price-last) < math.Abs(r.Levels[i-1].Price-last) {
			t.Errorf("levels not nearest first: %+v", r.Levels)
		}
	}
}

// The fixture's multi-timeframe facts: 1h down, 4h and 1D up.
func TestMultiTimeframeOnFixture(t *testing.T) {
	f := loadFixture(t)
	series := map[market.TF][]market.Bar{
		market.H1: f.bars,
		market.H4: market.Aggregate(f.bars, market.H4),
		market.D1: market.Aggregate(f.bars, market.D1),
	}
	m := MultiTimeframe(func(tf market.TF) []market.Bar { return series[tf] })
	for tf, want := range map[market.TF]string{market.H1: Down, market.H4: Up, market.D1: Up, market.M15: ""} {
		if got := m.Dir(tf); got != want {
			t.Errorf("%s trend = %q, want %q", tf, got, want)
		}
	}
	a := Align(m)
	if a.Aligned || a.Bias != "mixed" || a.Summary != "1h down; 4h and 1D up" {
		t.Errorf("alignment = %+v", a)
	}
	if b, _ := json.Marshal(m); string(b) != `{"1h":"down","4h":"up","1D":"up"}` {
		t.Errorf("mtf JSON = %s", b)
	}
	tr := TrendOf(market.H4, series[market.H4])
	if tr.Dir != Up || tr.Strength <= 0 || len(tr.Evidence) == 0 {
		t.Errorf("4h trend = %+v", tr)
	}
}
