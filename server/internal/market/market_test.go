package market

import (
	"encoding/json"
	"flag"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/")

func utc(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

func TestStartBoundaries(t *testing.T) {
	cases := []struct {
		tf   TF
		at   string
		want string
	}{
		{M1, "2026-12-13T12:12:59Z", "2026-12-13T12:12:00Z"},
		{M1, "2026-12-13T12:13:00Z", "2026-12-13T12:13:00Z"},
		{M5, "2026-12-13T12:14:59Z", "2026-12-13T12:10:00Z"},
		{H4, "2026-12-13T03:59:59Z", "2026-12-13T00:00:00Z"},
		{H4, "2026-12-13T04:00:00Z", "2026-12-13T04:00:00Z"},
		{D1, "2026-12-13T23:59:59Z", "2026-12-13T00:00:00Z"},
		// 2026-12-13 is a Sunday: its week opened on Monday 2026-12-07.
		{W1, "2026-12-13T23:59:59Z", "2026-12-07T00:00:00Z"},
		{W1, "2026-12-14T00:00:00Z", "2026-12-14T00:00:00Z"},
		{MN1, "2026-12-31T23:59:59Z", "2026-12-01T00:00:00Z"},
		{MN1, "2027-01-01T00:00:00Z", "2027-01-01T00:00:00Z"},
	}
	for _, c := range cases {
		if got := c.tf.Start(utc(c.at)); got != utc(c.want) {
			t.Errorf("%s.Start(%s) = %s, want %s", c.tf, c.at, time.Unix(got, 0).UTC().Format(time.RFC3339), c.want)
		}
	}
	if got := MN1.Next(utc("2026-12-01T00:00:00Z")); got != utc("2027-01-01T00:00:00Z") {
		t.Errorf("MN1.Next = %d", got)
	}
}

func TestParseTF(t *testing.T) {
	for _, tf := range All {
		if got, ok := ParseTF(tf.String()); !ok || got != tf {
			t.Errorf("ParseTF(%q) = %v, %v", tf.String(), got, ok)
		}
	}
	for s, want := range map[string]TF{"D": D1, "W": W1, "1d": D1} {
		if got, ok := ParseTF(s); !ok || got != want {
			t.Errorf("ParseTF(%q) = %v, %v", s, got, ok)
		}
	}
	if _, ok := ParseTF("2m"); ok {
		t.Error("ParseTF accepted 2m")
	}
}

func TestTilesCoverEveryBarOnce(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, tf := range All {
		for range 2000 {
			at := r.Int64N(utc("2040-01-01T00:00:00Z"))
			open := tf.Start(at)
			i := TileIndex(tf, open)
			from, to := TileSpan(tf, i)
			if open < from || open >= to {
				t.Fatalf("%s: bar %d in tile %d [%d, %d)", tf, open, i, from, to)
			}
			if tf.Start(from) != from {
				t.Fatalf("%s: tile %d starts off a bar boundary: %d", tf, i, from)
			}
			if nf, _ := TileSpan(tf, i+1); nf != to {
				t.Fatalf("%s: tiles %d and %d do not touch", tf, i, i+1)
			}
		}
	}
}

func ms(s string) int64 { return utc(s) * 1000 }

func TestSeriesBoundaryGapAndLateTicks(t *testing.T) {
	s := NewSeries(M1, true, 0)
	apply := func(at string, offsetMs int64, price, vol float64) (Bar, bool) {
		return s.Apply(ms(at)+offsetMs, price, vol)
	}

	apply("2026-12-13T12:00:00Z", 0, 100, 1)
	apply("2026-12-13T12:00:30Z", 0, 103, 1)
	apply("2026-12-13T12:00:59Z", 999, 101, 1) // last millisecond of the minute
	if b, _ := s.Forming(); b.T != utc("2026-12-13T12:00:00Z") || b.C != 101 || b.H != 103 || b.V != 3 {
		t.Fatalf("forming 12:00 = %+v", b)
	}

	// Exactly on the boundary: a new bar.
	apply("2026-12-13T12:01:00Z", 0, 102, 2)
	if s.Len() != 1 {
		t.Fatalf("closed bars = %d, want 1", s.Len())
	}

	// A gap: nothing in 12:02, the next tick is at 12:03.
	apply("2026-12-13T12:03:10Z", 0, 99, 1)
	bars := s.Tail(nil, 10)
	if len(bars) != 2 || bars[1].T != utc("2026-12-13T12:01:00Z") {
		t.Fatalf("closed = %+v, want 12:00 and 12:01 with no bar for 12:02", bars)
	}

	// Out of order inside the forming bar: high/low move, close does not.
	apply("2026-12-13T12:03:05Z", 0, 90, 1)
	if b, _ := s.Forming(); b.C != 99 || b.L != 90 || b.V != 2 {
		t.Fatalf("forming after out-of-order tick = %+v", b)
	}

	// Late tick for the bar that just closed (12:01): updates it and reports it.
	b, ok := apply("2026-12-13T12:01:50Z", 0, 110, 1)
	if !ok || b.T != utc("2026-12-13T12:01:00Z") || b.H != 110 || b.C != 110 || b.V != 3 {
		t.Fatalf("late update = %+v, %v", b, ok)
	}
	// An older late tick for the same bar keeps its close.
	b, _ = apply("2026-12-13T12:01:20Z", 0, 95, 1)
	if b.C != 110 || b.L != 95 {
		t.Fatalf("older late tick moved the close: %+v", b)
	}

	// Late tick for a minute with no bar (the gap): dropped.
	if _, ok := apply("2026-12-13T12:02:30Z", 0, 100, 1); ok || s.Dropped != 1 {
		t.Fatalf("tick into the gap: ok=%v dropped=%d", ok, s.Dropped)
	}
	// Late tick beyond LateBars closed bars: dropped.
	apply("2026-12-13T12:04:00Z", 0, 100, 1)
	apply("2026-12-13T12:05:00Z", 0, 100, 1)
	if _, ok := apply("2026-12-13T12:00:10Z", 0, 100, 1); ok || s.Dropped != 2 {
		t.Fatalf("too-late tick: ok=%v dropped=%d", ok, s.Dropped)
	}
}

func TestOpenComesFromTheEarliestTick(t *testing.T) {
	s := NewSeries(M1, false, 0)
	s.Apply(ms("2026-12-13T12:00:20Z"), 5, NoVolume)
	b, _ := s.Apply(ms("2026-12-13T12:00:05Z"), 4, NoVolume) // happened first, arrived second
	if b.O != 4 || b.C != 5 {
		t.Fatalf("bar %+v: want open 4 (earliest), close 5 (latest)", b)
	}
	// A loaded bar keeps the source's open.
	l := NewSeries(M1, false, 0)
	l.Seed(nil, &Bar{T: utc("2026-12-13T12:00:00Z"), O: 10, H: 10, L: 10, C: 10, V: NoVolume})
	if b, _ := l.Apply(ms("2026-12-13T12:00:01Z"), 9, NoVolume); b.O != 10 || b.C != 9 {
		t.Fatalf("loaded bar %+v: want open 10, close 9", b)
	}
}

func TestSeriesWithoutVolumeStaysNaN(t *testing.T) {
	s := NewSeries(M1, false, 0)
	s.Apply(ms("2026-12-13T12:00:00Z"), 100, 5) // a stray volume is ignored
	s.Apply(ms("2026-12-13T12:00:01Z"), 101, math.NaN())
	if b, _ := s.Forming(); !math.IsNaN(b.V) {
		t.Fatalf("volume = %v, want NaN", b.V)
	}
	if got := string(AppendBarJSON(nil, Bar{T: 60, O: 1, H: 2, L: 0.5, C: 1.25, V: NoVolume})); got != "[60,1,2,0.5,1.25,null]" {
		t.Fatalf("JSON = %s", got)
	}
}

func TestSeriesUpsertAndTrim(t *testing.T) {
	s := NewSeries(M1, true, 4)
	for i := range 10 {
		s.Apply(int64(i)*60_000, float64(i), 1)
	}
	if s.Len() > 5 {
		t.Fatalf("kept %d closed bars, max 4 (+25%%)", s.Len())
	}
	first, _ := s.First()
	s.Upsert(Bar{T: first, O: 1, H: 1, L: 1, C: 1, V: 7})
	if got := s.Range(nil, first, first+60); len(got) != 1 || got[0].V != 7 {
		t.Fatalf("upsert replaced %+v", got)
	}
	s.Upsert(Bar{T: 9 * 60, O: 9, H: 20, L: 9, C: 15, V: 1})
	if b, _ := s.Forming(); b.H != 20 {
		t.Fatalf("upsert of the forming bar: %+v", b)
	}
}

func TestBookUpdatesWholeLadder(t *testing.T) {
	b := NewBook("SYNTH:TEST", true, 0)
	var seen []TF
	b.Apply(Tick{TS: ms("2026-12-13T12:00:00Z"), Price: 1, Volume: 1}, func(tf TF, _ Bar) { seen = append(seen, tf) })
	if len(seen) != int(NumTF) {
		t.Fatalf("changed %d timeframes, want %d", len(seen), NumTF)
	}
}

// golden is the shared aggregation vector: TypeScript's local aggregation
// (web/src/data/market.test.ts) must produce the same bars (plan D3, D10).
type golden struct {
	Note   string                `json:"note"`
	Input  columns               `json:"input_1m"`
	Expect map[string]columns    `json:"expect"`
	Starts map[string][][2]int64 `json:"starts"` // [time, expected open] per timeframe
}

type columns struct {
	T []int64    `json:"t"`
	O []float64  `json:"o"`
	H []float64  `json:"h"`
	L []float64  `json:"l"`
	C []float64  `json:"c"`
	V []*float64 `json:"v"`
}

func toColumns(bars []Bar) columns {
	var c columns
	for _, b := range bars {
		c.T = append(c.T, b.T)
		c.O = append(c.O, b.O)
		c.H = append(c.H, b.H)
		c.L = append(c.L, b.L)
		c.C = append(c.C, b.C)
		if HasVolume(b.V) {
			v := b.V
			c.V = append(c.V, &v)
		} else {
			c.V = append(c.V, nil)
		}
	}
	return c
}

func goldenInput() []Bar {
	r := rand.New(rand.NewPCG(20261213, 1212))
	// Three days of 1m bars from Friday 2026-12-11 22:00 UTC, across a week and
	// month boundary-free span but over two midnights, with gaps and a
	// stretch without volume.
	start := utc("2026-12-11T22:00:00Z")
	price := 46000.0
	var bars []Bar
	for i := range 3 * 1440 {
		if r.IntN(50) == 0 {
			continue // a gap
		}
		o := price
		c := o + (r.Float64()-0.5)*40
		h := max(o, c) + r.Float64()*10
		l := min(o, c) - r.Float64()*10
		v := math.Round(r.Float64()*1000) / 100
		if i >= 1500 && i < 1600 {
			v = NoVolume
		}
		round := func(f float64) float64 { return math.Round(f*100) / 100 }
		bars = append(bars, Bar{T: start + int64(i)*60, O: round(o), H: round(h), L: round(l), C: round(c), V: v})
		price = c
	}
	return bars
}

func TestAggregationGolden(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "aggregation", "ladder.json")
	in := goldenInput()
	got := golden{
		Note:   "Generated by server/internal/market (go test -run TestAggregationGolden -update). Input 1m bars; expected bars per timeframe; bar open times for sample instants.",
		Input:  toColumns(in),
		Expect: map[string]columns{},
		Starts: map[string][][2]int64{},
	}
	probes := []string{"2026-12-13T12:12:59Z", "2026-12-14T00:00:00Z", "2026-12-31T23:59:59Z", "2027-01-01T00:00:00Z", "2028-02-29T13:00:00Z", "1970-01-01T00:00:00Z"}
	for _, tf := range All[1:] {
		got.Expect[tf.String()] = toColumns(Aggregate(in, tf))
	}
	for _, tf := range All {
		for _, p := range probes {
			got.Starts[tf.String()] = append(got.Starts[tf.String()], [2]int64{utc(p), tf.Start(utc(p))})
		}
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if string(want) != string(data) {
		t.Fatalf("%s differs from the current aggregation; rerun with -update only if the change is intended", path)
	}

	// Spot checks by hand, so -update cannot hide a wrong rule.
	h1 := Aggregate(in, H1)
	var first []Bar
	for _, b := range in {
		if b.T < h1[0].T+3600 {
			first = append(first, b)
		}
	}
	want0 := first[0]
	for _, b := range first[1:] {
		want0.H, want0.L, want0.C = max(want0.H, b.H), min(want0.L, b.L), b.C
	}
	if h1[0].O != want0.O || h1[0].H != want0.H || h1[0].L != want0.L || h1[0].C != want0.C {
		t.Fatalf("first hour = %+v, want %+v", h1[0], want0)
	}
}
