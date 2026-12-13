package insight

import (
	"math"
	"strconv"
	"strings"
	"time"

	"charts/internal/market"
)

// formatter writes numbers and times the way the fixtures do: prices with
// thousands separators at the symbol's precision ("46,505", "48,003.99"),
// times as "13:00" on the day of as_of and "Dec 12 20:00" before it.
type formatter struct {
	prec int
	asOf int64
	tf   market.TF
}

func round(x float64, d int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	p := math.Pow10(d)
	return math.Round(x*p) / p
}

// price rounds a price to the symbol's precision.
func (f formatter) price(x float64) float64 { return round(x, f.prec) }

// ind rounds an indicator in price units: at least 2 decimals.
func (f formatter) ind(x float64) Opt { return Opt(round(x, max(2, f.prec))) }

// P formats a price; a whole number drops its zero decimals.
func (f formatter) P(x float64) string {
	s := strconv.FormatFloat(round(x, f.prec), 'f', f.prec, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 && strings.Trim(s[i+1:], "0") == "" {
		s = s[:i]
	}
	return group(s)
}

// I formats an indicator value in price units.
func (f formatter) I(x float64) string {
	return group(strconv.FormatFloat(round(x, max(2, f.prec)), 'f', max(2, f.prec), 64))
}

// group inserts thousands separators into a formatted number.
func group(s string) string {
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	intPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		intPart, frac = s[:i], s[i:]
	}
	if len(intPart) <= 3 {
		return sign + s
	}
	var b strings.Builder
	b.WriteString(sign)
	lead := len(intPart) % 3
	if lead > 0 {
		b.WriteString(intPart[:lead])
	}
	for i := lead; i < len(intPart); i += 3 {
		if b.Len() > len(sign) {
			b.WriteByte(',')
		}
		b.WriteString(intPart[i : i+3])
	}
	b.WriteString(frac)
	return b.String()
}

// vol formats a volume: one decimal below 1,000, whole units above.
func vol(v float64) string {
	if v >= 1000 {
		return group(strconv.FormatFloat(v, 'f', 0, 64))
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

func f1(x float64) string { return strconv.FormatFloat(x, 'f', 1, 64) }

// when formats a bar time: "13:00" on the UTC day of as_of, "Dec 12 20:00"
// before it, and a date alone ("Dec 12") on daily and longer timeframes.
func (f formatter) when(t int64) string {
	tt := time.Unix(t, 0).UTC()
	a := time.Unix(f.asOf, 0).UTC()
	switch {
	case f.tf >= market.D1 && tt.Year() == a.Year():
		return tt.Format("Jan 2")
	case f.tf >= market.D1:
		return tt.Format("Jan 2, 2006")
	case tt.YearDay() == a.YearDay() && tt.Year() == a.Year():
		return tt.Format("15:04")
	case tt.Year() == a.Year():
		return tt.Format("Jan 2 15:04")
	}
	return tt.Format("Jan 2, 2006 15:04")
}

// whenUTC is when with " UTC" after a time of day.
func (f formatter) whenUTC(t int64) string {
	if f.tf >= market.D1 {
		return f.when(t)
	}
	return f.when(t) + " UTC"
}

// clock formats a time of day, for minute times inside a bar.
func clock(t int64) string { return time.Unix(t, 0).UTC().Format("15:04") }

var ordinals = [...]string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth"}

func ordinal(n int) string {
	if n >= 1 && n <= len(ordinals) {
		return ordinals[n-1]
	}
	return strconv.Itoa(n) + "th"
}

// guessPrecision returns the most decimals among the recent closes, for
// callers that do not know the symbol's precision.
func guessPrecision(bars []market.Bar) int {
	p := 0
	for i := max(0, len(bars)-50); i < len(bars); i++ {
		s := strconv.FormatFloat(bars[i].C, 'f', -1, 64)
		if j := strings.IndexByte(s, '.'); j >= 0 {
			p = max(p, len(s)-j-1)
		}
	}
	return min(max(p, 2), 8)
}

func join(parts []string, last string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " " + last + " " + parts[len(parts)-1]
}
