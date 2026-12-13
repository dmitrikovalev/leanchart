package feed

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"charts/internal/market"
)

func TestHistoryEndsAtStartAndIsConsistent(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 34, 56, 0, time.UTC)
	for _, s := range DefaultSynthetics() {
		m1, h1 := s.History(now)
		last := m1[len(m1)-1]
		if last.C != s.Start || last.T != market.M1.Start(now.Unix()) {
			t.Errorf("%s: last bar %+v, want close %v at the current minute", s.Symbol, last, s.Start)
		}
		if h1[len(h1)-1].T+3600 != m1[0].T {
			t.Errorf("%s: hourly history does not end where minutes begin", s.Symbol)
		}
		for _, b := range append(h1, m1...) {
			if b.L > min(b.O, b.C) || b.H < max(b.O, b.C) || b.L <= 0 || math.IsNaN(b.V) {
				t.Fatalf("%s: malformed bar %+v", s.Symbol, b)
			}
		}
		again, _ := s.History(now)
		if again[0] != m1[0] {
			t.Errorf("%s: history is not deterministic", s.Symbol)
		}
	}
}

func TestRunEmitsOrderedTicksForItsSymbol(t *testing.T) {
	s := &Synthetic{Symbol: "SYNTH:T", Start: 100, Rate: 2000, Sigma: 0.0002, Precision: 2, Seed: 9}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var ticks []market.Tick
	s.Run(ctx, func(tk market.Tick) {
		mu.Lock()
		ticks = append(ticks, tk)
		mu.Unlock()
	})
	if len(ticks) < 200 {
		t.Fatalf("%d ticks in 300 ms at 2000/s", len(ticks))
	}
	for i, tk := range ticks {
		if tk.Symbol != "SYNTH:T" || tk.Price <= 0 || tk.Recv == 0 {
			t.Fatalf("tick %+v", tk)
		}
		if i > 0 && tk.TS < ticks[i-1].TS {
			t.Fatalf("tick %d goes back in time", i)
		}
	}
}
