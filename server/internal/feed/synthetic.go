// Package feed holds the tick sources (plan D4): synthetic, replay, Twelve
// Data and, once its format is known, the organizers' feed.
package feed

import (
	"context"
	"math"
	"math/rand/v2"
	"sort"
	"time"

	"charts/internal/market"
)

// Emit receives ticks from a source. It may block briefly (backpressure).
type Emit func(market.Tick)

// Synthetic is a labelled SYNTH:* symbol (plan D4): a geometric random walk
// with occasional bursts. It is never Twelve Data's data and is never shown
// with Twelve Data's attribution.
type Synthetic struct {
	Symbol    string
	Name      string
	Start     float64 // price at "now" (history is scaled to end here)
	Rate      float64 // mean ticks per second
	Sigma     float64 // volatility of log price per sqrt(second)
	Precision int     // decimals
	// Burst: every BurstEvery on average, for BurstFor, ticks arrive
	// BurstRate times faster and volatility doubles ("the feed spikes").
	BurstEvery time.Duration
	BurstFor   time.Duration
	BurstRate  float64
	Seed       uint64
	HistoryM1  time.Duration // span of 1-minute history
	HistoryH1  time.Duration // span of hourly history before that

	price float64
}

// Defaults: SYNTH:WALK looks like a quiet BTC/USD, SYNTH:FIREHOSE is the Stress
// symbol (~1000 ticks/s, plan D15), SYNTH:SLOW ticks every few seconds and
// exercises gaps and the stale state.
func DefaultSynthetics() []*Synthetic {
	return []*Synthetic{
		{Symbol: "SYNTH:WALK", Name: "Synthetic random walk", Start: 46590.85, Rate: 8, Sigma: 0.00018, Precision: 2,
			BurstEvery: 90 * time.Second, BurstFor: 4 * time.Second, BurstRate: 6, Seed: 1,
			HistoryM1: 72 * time.Hour, HistoryH1: 2 * 365 * 24 * time.Hour},
		{Symbol: "SYNTH:FIREHOSE", Name: "Synthetic firehose (Stress)", Start: 2412.37, Rate: 1000, Sigma: 0.0002, Precision: 2,
			BurstEvery: 20 * time.Second, BurstFor: 2 * time.Second, BurstRate: 3, Seed: 2,
			HistoryM1: 24 * time.Hour, HistoryH1: 180 * 24 * time.Hour},
		{Symbol: "SYNTH:SLOW", Name: "Synthetic slow ticker", Start: 1.08342, Rate: 0.3, Sigma: 0.00006, Precision: 5,
			Seed: 3, HistoryM1: 72 * time.Hour, HistoryH1: 365 * 24 * time.Hour},
	}
}

// History builds deterministic hourly bars (HistoryH1 long) followed by
// 1-minute bars (HistoryM1 long) up to now, the last 1-minute bar being the
// forming one. The whole path is scaled so the last close equals Start, and
// the live walk continues from there.
func (s *Synthetic) History(now time.Time) (m1, h1 []market.Bar) {
	r := rand.New(rand.NewPCG(s.Seed, 0x5eed))
	nowS := now.Unix()
	m1Start := market.H1.Start(nowS - int64(s.HistoryM1/time.Second))
	h1Start := m1Start - int64(s.HistoryH1/time.Second)

	logp := 0.0
	bar := func(t int64, span float64, steps int) market.Bar {
		o := logp
		h, l := o, o
		dt := span / float64(steps)
		for range steps {
			logp += s.Sigma * math.Sqrt(dt) * r.NormFloat64()
			// A weak pull towards the end price keeps two years of history
			// within a believable band (stationary σ of log price ≈ 0.4).
			logp -= 1e-7 * dt * logp
			h, l = max(h, logp), min(l, logp)
		}
		v := math.Round(math.Exp(r.NormFloat64()*0.6)*span*s.Rate*0.05*100) / 100
		return market.Bar{T: t, O: o, H: h, L: l, C: logp, V: v}
	}
	for t := h1Start; t < m1Start; t += 3600 {
		h1 = append(h1, bar(t, 3600, 24))
	}
	for t := m1Start; t <= nowS; t += 60 {
		span := 60.0
		if t+60 > nowS { // the forming minute so far
			span = max(1, float64(nowS-t))
		}
		m1 = append(m1, bar(t, span, 6))
	}

	// Scale log prices so the last close is Start, then round to precision.
	shift := math.Log(s.Start) - logp
	scale := func(bars []market.Bar) {
		for i := range bars {
			b := &bars[i]
			b.O, b.H, b.L, b.C = s.round(math.Exp(b.O+shift)), s.round(math.Exp(b.H+shift)), s.round(math.Exp(b.L+shift)), s.round(math.Exp(b.C+shift))
		}
	}
	scale(h1)
	scale(m1)
	s.price = m1[len(m1)-1].C
	return m1, h1
}

func (s *Synthetic) round(p float64) float64 {
	f := math.Pow10(s.Precision)
	return math.Round(p*f) / f
}

// Run emits ticks until ctx is done. Ticks are generated in 10 ms slices with
// Poisson arrivals, each stamped with its own time inside the slice.
func (s *Synthetic) Run(ctx context.Context, emit Emit) error {
	if s.price == 0 {
		s.price = s.Start
	}
	r := rand.New(rand.NewPCG(s.Seed, uint64(time.Now().UnixNano())))
	logp := math.Log(s.price)
	const slice = 10 * time.Millisecond
	tk := time.NewTicker(slice)
	defer tk.Stop()

	var burstUntil, nextBurst time.Time
	scheduleBurst := func(now time.Time) {
		if s.BurstEvery > 0 {
			nextBurst = now.Add(time.Duration(r.ExpFloat64() * float64(s.BurstEvery)))
		}
	}
	scheduleBurst(time.Now())
	lastMs := time.Now().UnixMilli()
	stamps := make([]int64, 0, 64)

	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-tk.C:
			rate, sigma := s.Rate, s.Sigma
			if s.BurstEvery > 0 {
				if now.After(nextBurst) && burstUntil.Before(now) {
					burstUntil = now.Add(s.BurstFor)
					scheduleBurst(now.Add(s.BurstFor))
				}
				if now.Before(burstUntil) {
					rate *= s.BurstRate
					sigma *= 2
				}
			}
			nowMs := now.UnixMilli()
			n := poisson(r, rate*slice.Seconds())
			if n == 0 {
				continue
			}
			stamps = stamps[:0]
			for range n {
				stamps = append(stamps, lastMs+1+r.Int64N(max(1, nowMs-lastMs)))
			}
			sort.Slice(stamps, func(i, j int) bool { return stamps[i] < stamps[j] })
			prev := lastMs
			for _, ts := range stamps {
				dt := max(float64(ts-prev), 1) / 1000
				logp += sigma * math.Sqrt(dt) * r.NormFloat64()
				// A gentle pull towards the start keeps a long run in range.
				logp -= 0.00002 * dt * (logp - math.Log(s.Start))
				prev = ts
				vol := math.Round(r.ExpFloat64()*0.05*1e4) / 1e4
				emit(market.Tick{Symbol: s.Symbol, TS: ts, Price: s.round(math.Exp(logp)), Volume: vol, Recv: nowMs})
			}
			lastMs = max(lastMs, prev)
		}
	}
}

// poisson draws from a Poisson distribution with mean lambda (Knuth for small
// means, a normal approximation for large ones).
func poisson(r *rand.Rand, lambda float64) int {
	if lambda > 30 {
		return max(0, int(math.Round(lambda+math.Sqrt(lambda)*r.NormFloat64())))
	}
	l, k, p := math.Exp(-lambda), 0, 1.0
	for {
		p *= r.Float64()
		if p <= l {
			return k
		}
		k++
	}
}
