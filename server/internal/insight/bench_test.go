package insight

import (
	"slices"
	"testing"
	"time"

	"charts/internal/market"
)

func benchInput(d Detail) Input {
	return Input{Symbol: "SYNTH:BENCH", TF: market.M1, Bars: randomWalk(5000, 42, true), Forming: true, Precision: 2, Detail: d}
}

func BenchmarkDescribe5000(b *testing.B) {
	for _, d := range []Detail{Brief, Standard, Full} {
		in := benchInput(d)
		b.Run(d.String(), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				Describe(in)
			}
		})
	}
}

// The budget of the task: describe over 5,000 bars in under 5 ms on the
// Mac. Measured without the race detector, which slows it several times.
func TestDescribeBudget(t *testing.T) {
	if raceEnabled || testing.Short() {
		t.Skip("timing is not meaningful under -race or -short")
	}
	in := benchInput(Full)
	Describe(in)
	var runs []time.Duration
	for range 21 {
		start := time.Now()
		Describe(in)
		runs = append(runs, time.Since(start))
	}
	slices.Sort(runs)
	if med := runs[len(runs)/2]; med > 5*time.Millisecond {
		t.Fatalf("describe over 5,000 bars: median %v, budget 5 ms", med)
	}
}
