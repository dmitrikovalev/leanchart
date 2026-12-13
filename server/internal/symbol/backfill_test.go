package symbol

import (
	"context"
	"strings"
	"testing"

	"charts/internal/market"
)

// After an upstream outage the REST bars of the window fill the gap in the
// minutes and widen the hour they fall in; subscribers get both as bar
// messages (late bars).
func TestBackfillFillsTheGapAndMergesCoarserBars(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := NewRegistry(ctx)
	h := int64(1797163200) // 12:00 UTC
	bar := func(min int64, o, hi, lo, c, v float64) market.Bar {
		return market.Bar{T: h + min*60, O: o, H: hi, L: lo, C: c, V: v}
	}
	book := market.NewBook("BTC/USD", true, 1000)
	// 12:00 and 12:01 seen live; the feed died; 12:05 is forming after the reconnect.
	book.SeedFrom1m([]market.Bar{bar(0, 100, 101, 99, 100, 1), bar(1, 100, 102, 100, 101, 1), bar(5, 104, 104, 104, 104, 1)}, nil)
	a := reg.Add(Info{Symbol: "BTC/USD", Kind: KindLive, HasVolume: true, Attribution: true}, book)
	rec := &recorder{}
	if err := a.Attach(ctx, rec, market.M1, 10, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.Attach(ctx, rec, market.H1, 10, 2); err != nil {
		t.Fatal(err)
	}
	rec.msgs = nil

	n, err := a.Backfill(ctx, []market.Bar{
		bar(1, 100, 102, 100, 101, 1), // unchanged: skipped
		bar(2, 101, 110, 101, 109, 4), // the outage
		bar(3, 109, 109, 95, 96, 3),
		bar(4, 96, 104, 96, 103, 2),
	})
	if err != nil || n != 3 {
		t.Fatalf("backfill changed %d bars, err %v; want 3", n, err)
	}
	var h1, m1 []market.Bar
	a.Do(ctx, func(b *market.Book) {
		m1 = b.Series[market.M1].Range(nil, h, h+3600)
		if f, ok := b.Series[market.M1].Forming(); ok {
			m1 = append(m1, f)
		}
		f, _ := b.Series[market.H1].Forming()
		h1 = []market.Bar{f}
	})
	if len(m1) != 6 {
		t.Fatalf("minutes after the backfill: %d, want 6 (gap closed)", len(m1))
	}
	got := h1[0]
	if got.H != 110 || got.L != 95 || got.V != 1+1+1+4+3+2 || got.C != 104 || got.O != 100 {
		t.Fatalf("hour after the backfill: %+v", got)
	}
	var sawMinute, sawHour bool
	for _, m := range rec.msgs {
		s := string(m)
		// Every bar of a backfill is marked, so clients merge it as history.
		if !strings.HasSuffix(s, `,"bf":1}`) {
			t.Fatalf("a backfilled bar without the backfill mark: %s", s)
		}
		sawMinute = sawMinute || strings.Contains(s, `"tf":"1m","b":[1797163320`)
		sawHour = sawHour || strings.Contains(s, `"tf":"1h","b":[1797163200,100,110,95`)
	}
	if !sawMinute || !sawHour {
		t.Fatalf("subscribers did not get the late bars: %q", rec.msgs)
	}
}
