package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"charts/internal/market"
)

// A fake Twelve Data stream: checks the key header and the subscribe
// message, answers like the docs, then drops the connection once to prove
// the client reconnects.
func TestStreamSubscribesEmitsAndReconnects(t *testing.T) {
	var mu sync.Mutex
	var subs []string
	var keys []string
	sessions := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		mu.Lock()
		keys = append(keys, r.Header.Get("X-TD-APIKEY"))
		sessions++
		n := sessions
		mu.Unlock()
		ctx := r.Context()
		_, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		mu.Lock()
		subs = append(subs, string(msg))
		mu.Unlock()
		c.Write(ctx, websocket.MessageText, []byte(subStatus))
		c.Write(ctx, websocket.MessageText, []byte(`{"event":"price","symbol":"BTC/USD","timestamp":1797163920,"price":46590.85}`))
		if n == 1 {
			c.Close(websocket.StatusGoingAway, "bye") // the client must come back
			return
		}
		c.Write(ctx, websocket.MessageText, []byte(`{"event":"price","symbol":"BTC/USD","timestamp":1797163921,"price":46591}`))
		c.Read(ctx) // hold until the client goes
	}))
	defer srv.Close()

	ws := &TwelveDataWS{APIKey: "k3y", Symbols: []string{"BTC/USD", "ETH/USD"}, URL: "ws" + strings.TrimPrefix(srv.URL, "http")}
	raw := 0
	ws.Raw = func(int64, []byte) { mu.Lock(); raw++; mu.Unlock() }
	// silentSince is kept in milliseconds: compare at that resolution.
	began := time.Now().Truncate(time.Millisecond)
	reconnected := make(chan [2]time.Time, 1)
	ws.Reconnected = func(since, back time.Time) { reconnected <- [2]time.Time{since, back} }
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ticks := make(chan market.Tick, 10)
	go ws.Run(ctx, func(t market.Tick) { ticks <- t })

	var got []market.Tick
	for len(got) < 3 {
		select {
		case tk := <-ticks:
			got = append(got, tk)
		case <-ctx.Done():
			t.Fatalf("got %d ticks before timeout", len(got))
		}
	}
	cancel()
	mu.Lock()
	defer mu.Unlock()
	if got[0].Price != 46590.85 || got[2].Price != 46591 || got[2].TS != 1797163921000 {
		t.Fatalf("ticks %+v", got)
	}
	if sessions < 2 || keys[0] != "k3y" || !strings.Contains(subs[0], `"action":"subscribe"`) || !strings.Contains(subs[0], `"symbols":"BTC/USD,ETH/USD"`) {
		t.Fatalf("sessions %d keys %q subs %q", sessions, keys, subs)
	}
	if raw < 5 {
		t.Fatalf("recorder saw %d messages", raw)
	}
	if st := ws.Status(); st.Reconnects < 1 {
		t.Fatalf("status %+v", st)
	}
	select {
	case w := <-reconnected:
		if w[0].Before(began) || w[1].Before(w[0]) {
			t.Fatalf("silent window %v – %v", w[0], w[1])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no Reconnected call after the stream came back")
	}
}
