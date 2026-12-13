package indicators

import (
	"math"

	"charts/internal/market"
)

// ---------------------------------------------------------------------------
// Bollinger Bands (docs/indicators.md, "Bollinger Bands(20, 2)")

// Band is one bar of Bollinger Bands.
type Band struct {
	Basis float64 // SMA(n) of the close
	Upper float64 // Basis + k·σ
	Lower float64 // Basis − k·σ
}

// Width returns (Upper − Lower) / Basis.
func (b Band) Width() float64 { return (b.Upper - b.Lower) / b.Basis }

// Bollinger is the Bollinger Bands of the close with the population σ
// (divide by n), defined from bar n − 1.
type Bollinger struct {
	n     int
	k     float64
	ring  []float64 // the last n closes; once full, ring[pos] is the oldest
	pos   int
	count int
	mean  float64
	m2    float64 // sum of squared deviations from mean
}

// NewBollinger returns Bollinger Bands of period n and width k σ; the usual
// ones are (20, 2).
func NewBollinger(n int, k float64) *Bollinger {
	checkPeriod(n)
	return &Bollinger{n: n, k: k, ring: make([]float64, n)}
}

// Close appends a closed bar and returns the bands at it.
func (b *Bollinger) Close(bar market.Bar) Band {
	x := bar.C
	if b.count == b.n {
		b.mean, b.m2 = slide(b.mean, b.m2, b.ring[b.pos], x, b.n)
	} else {
		b.count++
		b.mean, b.m2 = welford(b.mean, b.m2, x, b.count)
	}
	b.ring[b.pos] = x
	if b.pos++; b.pos == b.n {
		b.pos = 0
		b.mean, b.m2 = meanM2(b.ring)
	}
	return b.band(b.mean, b.m2, b.count)
}

// Update returns the provisional bands with bar as the forming bar.
func (b *Bollinger) Update(bar market.Bar) Band {
	if b.count == b.n {
		mean, m2 := slide(b.mean, b.m2, b.ring[b.pos], bar.C, b.n)
		return b.band(mean, m2, b.n)
	}
	mean, m2 := welford(b.mean, b.m2, bar.C, b.count+1)
	return b.band(mean, m2, b.count+1)
}

// Reset forgets every bar.
func (b *Bollinger) Reset() {
	clear(b.ring)
	b.pos, b.count, b.mean, b.m2 = 0, 0, 0, 0
}

func (b *Bollinger) band(mean, m2 float64, count int) Band {
	if count < b.n {
		return Band{nan, nan, nan}
	}
	dev := b.k * math.Sqrt(max(m2, 0)/float64(b.n))
	return Band{mean, mean + dev, mean - dev}
}

// welford adds x as the count-th value.
func welford(mean, m2, x float64, count int) (float64, float64) {
	d := x - mean
	mean += d / float64(count)
	return mean, m2 + d*(x-mean)
}

// slide replaces old by x in a full window of n values.
func slide(mean, m2, old, x float64, n int) (float64, float64) {
	next := mean + (x-old)/float64(n)
	return next, m2 + (x-old)*(x-next+old-mean)
}

// meanM2 is the two-pass mean and sum of squared deviations of w, summed from
// first to last, as the batch form does.
func meanM2(w []float64) (mean, m2 float64) {
	sum := 0.0
	for _, v := range w {
		sum += v
	}
	mean = sum / float64(len(w))
	for _, v := range w {
		d := v - mean
		m2 += d * d
	}
	return mean, m2
}

// BollingerSeries returns the Bollinger Bands (n, k) of bars.
func BollingerSeries(dst []Band, bars []market.Bar, n int, k float64) []Band {
	checkPeriod(n)
	out := resize(dst, len(bars))
	for i := range out {
		if i < n-1 {
			out[i] = Band{nan, nan, nan}
			continue
		}
		sum := 0.0
		for j := i - n + 1; j <= i; j++ {
			sum += bars[j].C
		}
		mean, m2 := sum/float64(n), 0.0
		for j := i - n + 1; j <= i; j++ {
			d := bars[j].C - mean
			m2 += d * d
		}
		dev := k * math.Sqrt(m2/float64(n))
		out[i] = Band{mean, mean + dev, mean - dev}
	}
	return out
}
