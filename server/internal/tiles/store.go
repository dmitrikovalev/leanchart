package tiles

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"charts/internal/market"
)

// Fetcher loads the bars of [from, to) from upstream (Twelve Data REST).
type Fetcher func(ctx context.Context, symbol string, tf market.TF, from, to int64) ([]market.Bar, error)

// Store serves history tiles of live symbols: complete tiles from a disk cache
// that survives deploys (/opt/charts/data/tiles, plan D13), the rest from
// upstream. Concurrent requests for one tile share one upstream call.
type Store struct {
	Dir   string
	Fetch Fetcher

	mu       sync.Mutex
	inflight map[string]*call
}

type call struct {
	done chan struct{}
	bars []market.Bar
	err  error
}

// Get returns the bars of tile i. complete says the range is closed, so the
// result may be cached for good.
func (s *Store) Get(ctx context.Context, symbol string, tf market.TF, i int64, complete bool) ([]market.Bar, error) {
	path := s.path(symbol, tf, i)
	if complete && path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if t, err := Decode(data); err == nil {
				return t.Bars, nil
			}
		}
	}

	key := fmt.Sprintf("%s|%s|%d", symbol, tf, i)
	s.mu.Lock()
	if s.inflight == nil {
		s.inflight = map[string]*call{}
	}
	if c, ok := s.inflight[key]; ok {
		s.mu.Unlock()
		select {
		case <-c.done:
			return c.bars, c.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	c := &call{done: make(chan struct{})}
	s.inflight[key] = c
	s.mu.Unlock()

	from, to := market.TileSpan(tf, i)
	// The upstream call outlives one impatient client: others may be waiting.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	c.bars, c.err = s.Fetch(fctx, symbol, tf, from, to)
	cancel()
	// Only a complete tile with bars is cached for good. An empty answer may
	// be a passing upstream problem (a 400 for the plan, a typo), and a
	// cached empty tile would blank that history across deploys.
	if c.err == nil && complete && len(c.bars) > 0 && path != "" {
		_ = writeAtomic(path, Encode(Tile{From: from, To: to, Flags: FlagComplete, Bars: c.bars})) // a cache failure is not the client's problem
	}
	close(c.done)
	s.mu.Lock()
	delete(s.inflight, key)
	s.mu.Unlock()
	return c.bars, c.err
}

func (s *Store) path(symbol string, tf market.TF, i int64) string {
	if s.Dir == "" {
		return ""
	}
	safe := strings.NewReplacer("/", "_", ":", "_", "\\", "_", "..", "_").Replace(symbol)
	return filepath.Join(s.Dir, safe, tf.String(), fmt.Sprintf("%d.bin", i))
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
