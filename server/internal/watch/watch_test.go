package watch

import (
	"context"
	"sync"
	"testing"
	"time"

	"charts/internal/market"
	"charts/internal/symbol"
)

func ptr(f float64) *float64 { return &f }

func TestWatchFiresOncePerCrossing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := symbol.NewRegistry(ctx)
	book := market.NewBook("SYNTH:T", false, 1000)
	base := time.Now().Unix()/60*60 - 30*60
	var m1 []market.Bar
	for i := range 30 {
		m1 = append(m1, market.Bar{T: base + int64(i)*60, O: 101, H: 102, L: 100, C: 101, V: market.NoVolume})
	}
	book.SeedFrom1m(m1, nil)
	reg.Add(symbol.Info{Symbol: "SYNTH:T", Kind: symbol.KindSynthetic, Precision: 2}, book)

	var mu sync.Mutex
	var events []Event
	e := &Engine{Symbols: reg, Fired: func(ev Event) { mu.Lock(); events = append(events, ev); mu.Unlock() }}
	below, err := e.Create(Watch{Symbol: "SYNTH:T", TF: "1m", Condition: Condition{Type: "cross_below", Level: ptr(100)}, ViewID: "v1", KeyID: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Create(Watch{Symbol: "SYNTH:T", TF: "1m", Condition: Condition{Type: "cross_above"}}); err == nil {
		t.Fatal("a cross without a level was accepted")
	}
	if _, err := e.Create(Watch{Symbol: "SYNTH:T", TF: "1W", Condition: Condition{Type: "volume_spike"}}); err == nil {
		t.Fatal("1W accepted")
	}
	// Already true at creation: no firing until the next crossing.
	e.Create(Watch{Symbol: "SYNTH:T", TF: "1m", Condition: Condition{Type: "cross_above", Level: ptr(50)}})
	e.Create(Watch{Symbol: "SYNTH:T", TF: "1m", Condition: Condition{Type: "volume_spike"}}) // no volume: a range spike rule, never a panic

	tick := func(p float64) {
		reg.Route(market.Tick{Symbol: "SYNTH:T", TS: time.Now().UnixMilli(), Price: p, Volume: market.NoVolume, Recv: time.Now().UnixMilli()})
		reg.Get("SYNTH:T").Do(ctx, func(*market.Book) {})
		e.check(ctx)
	}
	e.check(ctx) // baseline
	tick(100.5)
	tick(99.5) // crosses below 100: fires
	tick(99.0) // still below: no
	tick(100.5)
	tick(99.5) // crosses again, but within the one-bar rest: no
	mu.Lock()
	defer mu.Unlock()
	if len(events) != 1 {
		t.Fatalf("%d events, want 1: %+v", len(events), events)
	}
	ev := events[0]
	if ev.WatchID != below.ID || ev.Event != "watch_fired" || ev.Price != 99.5 || ev.ViewID != "v1" || ev.DataSource == "" || ev.Attribution != "" {
		t.Fatalf("event %+v", ev)
	}
	if got := e.List("k1"); len(got) != 1 || got[0].Fired != 1 {
		t.Fatalf("list %+v", got)
	}
}

func TestDeadKeysWatchesStopAndPerKeyCap(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := symbol.NewRegistry(ctx)
	book := market.NewBook("SYNTH:T", false, 100)
	now := time.Now().Unix() / 60 * 60
	book.SeedFrom1m([]market.Bar{{T: now - 60, O: 1, H: 1, L: 1, C: 1, V: market.NoVolume}, {T: now, O: 1, H: 1, L: 1, C: 1, V: market.NoVolume}}, nil)
	reg.Add(symbol.Info{Symbol: "SYNTH:T", Kind: symbol.KindSynthetic}, book)
	live := true
	fired := 0
	e := &Engine{Symbols: reg, KeyLive: func(string) bool { return live }, Fired: func(Event) { fired++ }}
	for i := range maxWatchesPerKey {
		if _, err := e.Create(Watch{Symbol: "SYNTH:T", TF: "1m", KeyID: "k1", Condition: Condition{Type: "cross_above", Level: ptr(float64(i) + 0.5)}}); err != nil {
			t.Fatalf("watch %d: %v", i, err)
		}
	}
	if _, err := e.Create(Watch{Symbol: "SYNTH:T", TF: "1m", KeyID: "k1", Condition: Condition{Type: "cross_above", Level: ptr(1)}}); err == nil {
		t.Fatal("a key went past its watch limit")
	}
	e.check(ctx) // baseline
	live = false // the key is revoked
	reg.Route(market.Tick{Symbol: "SYNTH:T", TS: time.Now().UnixMilli(), Price: 1000, Volume: market.NoVolume, Recv: time.Now().UnixMilli()})
	reg.Get("SYNTH:T").Do(ctx, func(*market.Book) {})
	e.check(ctx)
	if fired != 0 || len(e.List("")) != 0 {
		t.Fatalf("a revoked key's watches fired %d times; %d left", fired, len(e.List("")))
	}
}
