package feed

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"charts/internal/market"
)

// ReplayPrefix marks replayed symbols (plan D4): REPLAY:BTC/USD is the
// recorded BTC/USD stream, never mixed into the live BTC/USD.
const ReplayPrefix = "REPLAY:"

// Replay re-emits a recording made by Recorder as REPLAY:<symbol> ticks,
// shifted to the present and sped up: a tick recorded d after the first one
// is emitted at start + d/Speed and stamped with that time, so the replayed
// bars form now. It loops at the end of the file.
type Replay struct {
	File  string
	Speed float64 // 1–100
	// Symbols limits the replayed symbols (original names); empty means all.
	Symbols map[string]bool
	// Ticks, if set, are used instead of loading File again.
	Ticks []RecordedTick
}

// RecordedTick is one price event of a recording.
type RecordedTick struct {
	At     int64 // receive time when recorded, ms
	Symbol string
	Price  float64
	Volume float64
}

// Load reads the recording and returns its price ticks in order.
func (r *Replay) Load() ([]RecordedTick, error) {
	f, err := os.Open(r.File)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	parser := &TwelveDataWS{}
	var out []RecordedTick
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var line struct {
			R int64           `json:"r"`
			M json.RawMessage `json:"m"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil {
			continue
		}
		t, ok := parser.parse(line.M, line.R)
		if !ok || (len(r.Symbols) > 0 && !r.Symbols[t.Symbol]) {
			continue
		}
		// Twelve Data stamps whole seconds; the receive time orders ticks
		// within a second and keeps their real spacing.
		out = append(out, RecordedTick{At: line.R, Symbol: t.Symbol, Price: t.Price, Volume: t.Volume})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("replay: no price events in " + r.File)
	}
	return out, nil
}

// Run emits the recording until ctx is done.
func (r *Replay) Run(ctx context.Context, emit Emit) error {
	ticks := r.Ticks
	if ticks == nil {
		var err error
		if ticks, err = r.Load(); err != nil {
			return err
		}
	}
	speed := min(100, max(1, r.Speed))
	for ctx.Err() == nil {
		start := time.Now()
		t0 := ticks[0].At
		for _, t := range ticks {
			due := start.Add(time.Duration(float64(t.At-t0)/speed) * time.Millisecond)
			if d := time.Until(due); d > 0 {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(d):
				}
			}
			now := time.Now().UnixMilli()
			emit(market.Tick{Symbol: ReplayPrefix + t.Symbol, TS: max(now, due.UnixMilli()), Price: t.Price, Volume: t.Volume, Recv: now})
		}
	}
	return nil
}
