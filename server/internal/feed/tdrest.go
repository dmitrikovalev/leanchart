package feed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"charts/internal/market"
)

// TwelveDataREST reads history from time_series (docs/twelvedata-api.md),
// spending at most CreditsPerMinute credits a minute (8 on a Basic key).
type TwelveDataREST struct {
	APIKey           string
	CreditsPerMinute int
	BaseURL          string // default https://api.twelvedata.com
	Client           *http.Client

	once   sync.Once
	bucket *Bucket
}

// SeriesMeta is the meta block of a time_series response.
type SeriesMeta struct {
	Symbol           string `json:"symbol"`
	Interval         string `json:"interval"`
	Currency         string `json:"currency"`
	ExchangeTimezone string `json:"exchange_timezone"`
	Exchange         string `json:"exchange"`
	Type             string `json:"type"`
}

// SeriesResult is a parsed time_series response.
type SeriesResult struct {
	Meta      SeriesMeta
	Bars      []market.Bar // ascending
	HasVolume bool
	Precision int // decimals seen in the prices
}

// APIError is Twelve Data's {code, message, status: "error"}.
type APIError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *APIError) Error() string { return fmt.Sprintf("twelvedata %d: %s", e.Code, e.Message) }

// SeriesQuery selects bars. Zero times mean "the latest OutputSize bars".
type SeriesQuery struct {
	Symbol     string
	TF         market.TF
	Start, End time.Time // [Start, End]
	OutputSize int       // 1–5000
}

// TimeSeries fetches bars (1 credit). Intraday times are requested in UTC;
// daily and longer bars come in exchange time and are converted with
// meta.exchange_timezone.
func (c *TwelveDataREST) TimeSeries(ctx context.Context, q SeriesQuery) (SeriesResult, error) {
	c.once.Do(func() {
		c.bucket = NewBucket(max(1, c.CreditsPerMinute), time.Minute)
		if c.Client == nil {
			c.Client = &http.Client{Timeout: 20 * time.Second}
		}
		if c.BaseURL == "" {
			c.BaseURL = "https://api.twelvedata.com"
		}
	})
	if err := c.bucket.Take(ctx); err != nil {
		return SeriesResult{}, err
	}
	v := url.Values{}
	v.Set("symbol", q.Symbol)
	v.Set("interval", q.TF.TwelveData())
	v.Set("order", "asc")
	v.Set("timezone", "UTC")
	v.Set("outputsize", strconv.Itoa(min(5000, max(1, q.OutputSize))))
	const layout = "2006-01-02 15:04:05"
	if !q.Start.IsZero() {
		v.Set("start_date", q.Start.UTC().Format(layout))
	}
	if !q.End.IsZero() {
		v.Set("end_date", q.End.UTC().Format(layout))
	}
	out, err := c.get(ctx, "/time_series", v, q.TF, false)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == 401 {
		// The header form is not in docs/twelvedata-api.md: fall back to the
		// documented apikey parameter once.
		out, err = c.get(ctx, "/time_series", v, q.TF, true)
	}
	return out, err
}

func (c *TwelveDataREST) get(ctx context.Context, path string, v url.Values, tf market.TF, keyInQuery bool) (SeriesResult, error) {
	q := url.Values{}
	for k, vs := range v {
		q[k] = vs
	}
	if keyInQuery {
		q.Set("apikey", c.APIKey)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path+"?"+q.Encode(), nil)
	if err != nil {
		return SeriesResult{}, err
	}
	if !keyInQuery {
		// In a header the key never appears in a URL.
		req.Header.Set("Authorization", "apikey "+c.APIKey)
	}
	res, err := c.Client.Do(req)
	if err != nil {
		// url.Error repeats the URL, which may hold the key: drop it.
		var ue *url.Error
		if errors.As(err, &ue) {
			return SeriesResult{}, fmt.Errorf("twelvedata %s: %w", path, ue.Err)
		}
		return SeriesResult{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return SeriesResult{}, err
	}
	return ParseTimeSeries(body, tf)
}

// ParseTimeSeries parses a time_series body.
func ParseTimeSeries(body []byte, tf market.TF) (SeriesResult, error) {
	var raw struct {
		Meta   SeriesMeta          `json:"meta"`
		Values []map[string]string `json:"values"`
		Status string              `json:"status"`
		Code   int                 `json:"code"`
		Msg    string              `json:"message"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return SeriesResult{}, fmt.Errorf("twelvedata: bad response: %w", err)
	}
	if raw.Status == "error" {
		return SeriesResult{}, &APIError{Code: raw.Code, Message: raw.Msg}
	}
	loc := time.UTC
	if tf >= market.D1 && raw.Meta.ExchangeTimezone != "" {
		if l, err := time.LoadLocation(raw.Meta.ExchangeTimezone); err == nil {
			loc = l
		}
	}
	out := SeriesResult{Meta: raw.Meta, Bars: make([]market.Bar, 0, len(raw.Values))}
	for _, val := range raw.Values {
		t, err := parseDatetime(val["datetime"], tf, loc)
		if err != nil {
			continue
		}
		f := func(k string) float64 {
			s, ok := val[k]
			if !ok || s == "" {
				return math.NaN()
			}
			x, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return math.NaN()
			}
			if k != "volume" {
				if i := strings.IndexByte(s, '.'); i >= 0 {
					out.Precision = max(out.Precision, len(strings.TrimRight(s[i+1:], "0")))
				}
			}
			return x
		}
		b := market.Bar{T: tf.Start(t), O: f("open"), H: f("high"), L: f("low"), C: f("close"), V: f("volume")}
		if math.IsNaN(b.O) || math.IsNaN(b.C) {
			continue
		}
		if b.V > 0 {
			out.HasVolume = true
		}
		out.Bars = append(out.Bars, b)
	}
	if !out.HasVolume {
		for i := range out.Bars {
			out.Bars[i].V = market.NoVolume // zero volume everywhere means "no volume"
		}
	}
	out.Precision = min(8, max(2, out.Precision))
	return out, nil
}

func parseDatetime(s string, tf market.TF, loc *time.Location) (int64, error) {
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			if tf >= market.D1 {
				// A daily bar is a calendar date; keep it on that UTC date so it
				// lines up with bars aggregated from intraday data.
				y, m, d := t.Date()
				return time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix(), nil
			}
			return t.Unix(), nil
		}
	}
	return 0, errors.New("bad datetime " + s)
}

// Bucket is a token bucket: n tokens per period, refilled continuously.
type Bucket struct {
	mu     sync.Mutex
	tokens float64
	max    float64
	rate   float64 // tokens per second
	last   time.Time
}

// NewBucket returns a full bucket.
func NewBucket(n int, per time.Duration) *Bucket {
	return &Bucket{tokens: float64(n), max: float64(n), rate: float64(n) / per.Seconds(), last: time.Now()}
}

// Take waits for one token.
func (b *Bucket) Take(ctx context.Context) error {
	for {
		b.mu.Lock()
		now := time.Now()
		b.tokens = min(b.max, b.tokens+now.Sub(b.last).Seconds()*b.rate)
		b.last = now
		if b.tokens >= 1 {
			b.tokens--
			b.mu.Unlock()
			return nil
		}
		wait := time.Duration((1 - b.tokens) / b.rate * float64(time.Second))
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}
