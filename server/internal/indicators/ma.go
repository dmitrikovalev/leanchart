package indicators

import (
	"math"

	"charts/internal/market"
)

var nan = math.NaN()

// resize returns dst with length n, reusing its storage when it is big enough.
func resize[T any](dst []T, n int) []T {
	if cap(dst) >= n {
		return dst[:n]
	}
	return make([]T, n)
}

func checkPeriod(n int) {
	if n < 1 {
		panic("indicators: period must be at least 1")
	}
}

// ---------------------------------------------------------------------------
// SMA (docs/indicators.md, "Moving averages")

// SMA is the simple moving average of the last n inputs. It is undefined
// until n inputs exist and while any input in the window is undefined.
type SMA struct {
	n     int
	ring  []float64 // the last n inputs; once full, ring[pos] is the oldest
	pos   int
	count int     // inputs held, at most n
	sum   float64 // sum of the defined inputs held
	nans  int     // undefined inputs held
}

// NewSMA returns an SMA of period n (n >= 1).
func NewSMA(n int) *SMA {
	checkPeriod(n)
	return &SMA{n: n, ring: make([]float64, n)}
}

// Close appends a closed bar's close and returns the SMA at it.
func (s *SMA) Close(b market.Bar) float64 { return s.CloseValue(b.C) }

// Update returns the provisional SMA with b as the forming bar.
func (s *SMA) Update(b market.Bar) float64 { return s.UpdateValue(b.C) }

// CloseValue appends x and returns the SMA at it.
func (s *SMA) CloseValue(x float64) float64 {
	if s.count == s.n {
		if old := s.ring[s.pos]; math.IsNaN(old) {
			s.nans--
		} else {
			s.sum -= old
		}
	} else {
		s.count++
	}
	s.ring[s.pos] = x
	if math.IsNaN(x) {
		s.nans++
	} else {
		s.sum += x
	}
	if s.pos++; s.pos == s.n {
		s.pos = 0
		s.resync()
	}
	return s.mean(s.sum, s.nans, s.count)
}

// UpdateValue returns the SMA that CloseValue(x) would return, without
// appending x.
func (s *SMA) UpdateValue(x float64) float64 {
	sum, nans, count := s.sum, s.nans, s.count+1
	if s.count == s.n {
		count = s.n
		if old := s.ring[s.pos]; math.IsNaN(old) {
			nans--
		} else {
			sum -= old
		}
	}
	if math.IsNaN(x) {
		nans++
	} else {
		sum += x
	}
	return s.mean(sum, nans, count)
}

// Reset forgets every input.
func (s *SMA) Reset() {
	clear(s.ring)
	s.pos, s.count, s.sum, s.nans = 0, 0, 0, 0
}

func (s *SMA) mean(sum float64, nans, count int) float64 {
	if count < s.n || nans > 0 {
		return nan
	}
	return sum / float64(s.n)
}

// resync re-sums the window from oldest to newest (ring[0] is the oldest when
// pos wraps), which removes the rounding drift of the running sum and matches
// the batch sum exactly.
func (s *SMA) resync() {
	s.sum, s.nans = 0, 0
	for _, v := range s.ring {
		if math.IsNaN(v) {
			s.nans++
		} else {
			s.sum += v
		}
	}
}

// SMAOf returns the SMA(n) of x.
func SMAOf(dst, x []float64, n int) []float64 {
	return smaInto(resize(dst, len(x)), n, func(i int) float64 { return x[i] })
}

// SMASeries returns the SMA(n) of the closes of bars.
func SMASeries(dst []float64, bars []market.Bar, n int) []float64 {
	return smaInto(resize(dst, len(bars)), n, func(i int) float64 { return bars[i].C })
}

func smaInto(out []float64, n int, at func(int) float64) []float64 {
	checkPeriod(n)
	for i := range out {
		if i < n-1 {
			out[i] = nan
			continue
		}
		sum := 0.0
		for j := i - n + 1; j <= i; j++ {
			sum += at(j) // a NaN input makes the sum NaN: undefined
		}
		out[i] = sum / float64(n)
	}
	return out
}

// ---------------------------------------------------------------------------
// EMA and RMA (docs/indicators.md, "Moving averages")

// smoother is the recursion shared by EMA and RMA. It is seeded with the SMA
// of its first n defined inputs, so leading undefined inputs (the MACD series
// before bar 25) are skipped. After the seed, an undefined input gives an
// undefined value and leaves the state unchanged.
type smoother struct {
	n      int
	wilder bool
	alpha  float64
	seen   int     // defined inputs seen, up to n
	sum    float64 // seed accumulator
	value  float64 // value at the last closed input; NaN until seeded
}

func newSmoother(n int, wilder bool) smoother {
	checkPeriod(n)
	return smoother{n: n, wilder: wilder, alpha: 2 / float64(n+1), value: nan}
}

func (s *smoother) step(prev, x float64) float64 {
	if s.wilder {
		return (prev*float64(s.n-1) + x) / float64(s.n)
	}
	return s.alpha*x + (1-s.alpha)*prev
}

func (s *smoother) closeValue(x float64) float64 {
	switch {
	case math.IsNaN(x):
		return nan
	case s.seen < s.n:
		s.seen++
		s.sum += x
		if s.seen == s.n {
			s.value = s.sum / float64(s.n)
		}
		return s.value
	}
	s.value = s.step(s.value, x)
	return s.value
}

func (s *smoother) updateValue(x float64) float64 {
	switch {
	case math.IsNaN(x), s.seen < s.n-1:
		return nan
	case s.seen == s.n-1:
		return (s.sum + x) / float64(s.n)
	}
	return s.step(s.value, x)
}

func (s *smoother) reset() {
	s.seen, s.sum, s.value = 0, 0, nan
}

// smoothInto is the batch form of smoother, written out separately so the
// batch-equals-incremental tests compare two implementations.
func smoothInto(out []float64, n int, wilder bool, at func(int) float64) []float64 {
	checkPeriod(n)
	alpha := 2 / float64(n+1)
	seen, sum, prev := 0, 0.0, nan
	for i := range out {
		v := at(i)
		switch {
		case math.IsNaN(v):
			out[i] = nan
			continue
		case seen < n:
			seen++
			sum += v
			if seen == n {
				prev = sum / float64(n)
			}
		case wilder:
			prev = (prev*float64(n-1) + v) / float64(n)
		default:
			prev = alpha*v + (1-alpha)*prev
		}
		out[i] = prev
	}
	return out
}

// EMA is the exponential moving average: α = 2/(n+1), seeded with SMA(n).
type EMA struct{ s smoother }

// NewEMA returns an EMA of period n (n >= 1).
func NewEMA(n int) *EMA { return &EMA{newSmoother(n, false)} }

// Close appends a closed bar's close and returns the EMA at it.
func (e *EMA) Close(b market.Bar) float64 { return e.s.closeValue(b.C) }

// Update returns the provisional EMA with b as the forming bar.
func (e *EMA) Update(b market.Bar) float64 { return e.s.updateValue(b.C) }

// CloseValue appends x and returns the EMA at it.
func (e *EMA) CloseValue(x float64) float64 { return e.s.closeValue(x) }

// UpdateValue returns the EMA that CloseValue(x) would return, without
// appending x.
func (e *EMA) UpdateValue(x float64) float64 { return e.s.updateValue(x) }

// Reset forgets every input.
func (e *EMA) Reset() { e.s.reset() }

// EMAOf returns the EMA(n) of x.
func EMAOf(dst, x []float64, n int) []float64 {
	return smoothInto(resize(dst, len(x)), n, false, func(i int) float64 { return x[i] })
}

// EMASeries returns the EMA(n) of the closes of bars.
func EMASeries(dst []float64, bars []market.Bar, n int) []float64 {
	return smoothInto(resize(dst, len(bars)), n, false, func(i int) float64 { return bars[i].C })
}

// RMA is Wilder's moving average: RMA_t = (RMA_{t-1}·(n−1) + x_t) / n,
// seeded with SMA(n).
type RMA struct{ s smoother }

// NewRMA returns an RMA of period n (n >= 1).
func NewRMA(n int) *RMA { return &RMA{newSmoother(n, true)} }

// Close appends a closed bar's close and returns the RMA at it.
func (r *RMA) Close(b market.Bar) float64 { return r.s.closeValue(b.C) }

// Update returns the provisional RMA with b as the forming bar.
func (r *RMA) Update(b market.Bar) float64 { return r.s.updateValue(b.C) }

// CloseValue appends x and returns the RMA at it.
func (r *RMA) CloseValue(x float64) float64 { return r.s.closeValue(x) }

// UpdateValue returns the RMA that CloseValue(x) would return, without
// appending x.
func (r *RMA) UpdateValue(x float64) float64 { return r.s.updateValue(x) }

// Reset forgets every input.
func (r *RMA) Reset() { r.s.reset() }

// RMAOf returns the RMA(n) of x.
func RMAOf(dst, x []float64, n int) []float64 {
	return smoothInto(resize(dst, len(x)), n, true, func(i int) float64 { return x[i] })
}
