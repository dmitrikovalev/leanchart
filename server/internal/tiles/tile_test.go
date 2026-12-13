package tiles

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"charts/internal/market"
)

func TestRoundTripAndAlignment(t *testing.T) {
	in := Tile{From: 0, To: 300000, Flags: FlagComplete, Bars: []market.Bar{
		{T: 60, O: 1, H: 2, L: 0.5, C: 1.5, V: market.NoVolume},
		{T: 120, O: 1.5, H: 3, L: 1, C: 2, V: market.NoVolume},
	}}
	buf := Encode(in)
	if len(buf) != HeaderSize+6*8*2 || HeaderSize%8 != 0 {
		t.Fatalf("length %d", len(buf))
	}
	out, err := Decode(buf)
	if err != nil {
		t.Fatal(err)
	}
	if out.From != 0 || out.To != 300000 || out.Flags != FlagComplete || len(out.Bars) != 2 ||
		out.Bars[1].H != 3 || !math.IsNaN(out.Bars[0].V) {
		t.Fatalf("decoded %+v", out)
	}
	if _, err := Decode(buf[:len(buf)-1]); err == nil {
		t.Fatal("truncated tile decoded")
	}
}

func TestStoreCachesCompleteTilesAndSharesCalls(t *testing.T) {
	calls := 0
	release := make(chan struct{})
	s := &Store{Dir: t.TempDir(), Fetch: func(ctx context.Context, symbol string, tf market.TF, from, to int64) ([]market.Bar, error) {
		calls++
		<-release
		return []market.Bar{{T: from, O: 1, H: 1, L: 1, C: 1, V: market.NoVolume}}, nil
	}}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			bars, err := s.Get(context.Background(), "BTC/USD", market.H1, 7, true)
			if err != nil || len(bars) != 1 {
				t.Errorf("get: %v %v", bars, err)
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls != 1 {
		t.Fatalf("%d upstream calls for one tile, want 1", calls)
	}
	// From disk now, no call.
	if _, err := s.Get(context.Background(), "BTC/USD", market.H1, 7, true); err != nil || calls != 1 {
		t.Fatalf("cached get: %v, calls %d", err, calls)
	}
	// An incomplete tile is never cached.
	s.Get(context.Background(), "BTC/USD", market.H1, 8, false)
	s.Get(context.Background(), "BTC/USD", market.H1, 8, false)
	if calls != 3 {
		t.Fatalf("incomplete tile calls = %d, want 3", calls)
	}
}

func TestStoreNeverCachesAnEmptyTile(t *testing.T) {
	calls := 0
	s := &Store{Dir: t.TempDir(), Fetch: func(context.Context, string, market.TF, int64, int64) ([]market.Bar, error) {
		calls++
		return nil, nil
	}}
	s.Get(context.Background(), "BTC/USD", market.H1, 1, true)
	s.Get(context.Background(), "BTC/USD", market.H1, 1, true)
	if calls != 2 {
		t.Fatalf("an empty complete tile was served from the cache (%d upstream calls)", calls)
	}
}
