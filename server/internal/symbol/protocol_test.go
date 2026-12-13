package symbol

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"

	"charts/internal/market"
)

var update = flag.Bool("update", false, "rewrite testdata/protocol")

type recorder struct {
	mu   sync.Mutex
	msgs [][]byte
}

func (r *recorder) Push(_ Key, msg []byte) { r.mu.Lock(); r.msgs = append(r.msgs, msg); r.mu.Unlock() }
func (r *recorder) PushOrdered(msg []byte) { r.Push(Key{}, msg) }

// The wire messages are pinned by fixtures in testdata/protocol, which
// web/src/data/protocol.test.ts parses with the TypeScript types.
func TestProtocolFixtures(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reg := NewRegistry(ctx)
	book := market.NewBook("SYNTH:WALK", true, 100)
	book.SeedFrom1m([]market.Bar{
		{T: 1797163920, O: 46580.1, H: 46601.5, L: 46571, C: 46590.85, V: 12.5},
		{T: 1797163980, O: 46590.85, H: 46592, L: 46588.2, C: 46591.4, V: 1.25},
	}, nil)
	a := reg.Add(Info{Symbol: "SYNTH:WALK", Kind: KindSynthetic, HasVolume: true, Precision: 2}, book)
	rec := &recorder{}
	if err := a.Attach(ctx, rec, market.M1, 500, 1); err != nil {
		t.Fatal(err)
	}
	reg.Route(market.Tick{Symbol: "SYNTH:WALK", TS: 1797164012345, Price: 46593.1, Volume: 0.5, Recv: 1797164012351})
	a.Do(ctx, func(*market.Book) {}) // wait for the tick

	srv := regexp.MustCompile(`"srv":\d+`)
	fixtures := map[string][]byte{
		"snap.json": srv.ReplaceAll(rec.msgs[0], []byte(`"srv":1797164012400`)),
		"bar.json":  rec.msgs[1],
	}
	for name, got := range fixtures {
		var pretty any
		if err := json.Unmarshal(got, &pretty); err != nil {
			t.Fatalf("%s is not JSON: %s", name, got)
		}
		path := filepath.Join("..", "..", "..", "testdata", "protocol", name)
		if *update {
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.WriteFile(path, append(got, '\n'), 0o644)
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run with -update)", err)
		}
		if string(want) != string(got)+"\n" {
			t.Errorf("%s changed:\n got %s\nwant %s", name, got, want)
		}
	}
}
