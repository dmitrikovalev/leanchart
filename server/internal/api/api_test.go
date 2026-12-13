package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"charts/internal/api"
	"charts/internal/hub"
	"charts/internal/market"
	"charts/internal/symbol"
	"charts/internal/tiles"
)

type fixture struct {
	srv     *httptest.Server
	hub     *hub.Hub
	symbols *symbol.Registry
}

func newServer(t *testing.T) fixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	reg := symbol.NewRegistry(ctx)
	book := market.NewBook("SYNTH:TEST", true, 1000)
	var m1 []market.Bar
	for i := range 120 {
		p := 100 + float64(i)
		m1 = append(m1, market.Bar{T: 1797000000 + int64(i)*60, O: p, H: p + 1, L: p - 1, C: p + 0.5, V: 1})
	}
	book.SeedFrom1m(m1, nil)
	reg.Add(symbol.Info{Symbol: "SYNTH:TEST", Kind: symbol.KindSynthetic, HasVolume: true, Precision: 2}, book)
	h := hub.New("test-version", reg, nil)
	static := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("static")) })
	srv := httptest.NewServer(api.New(api.Options{Version: "test-version", Started: time.Now(), Hub: h, Symbols: reg, Static: static}))
	t.Cleanup(srv.Close)
	return fixture{srv, h, reg}
}

func (f fixture) dial(t *testing.T, ctx context.Context) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(f.srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

type wireMsg struct {
	T       string          `json:"t"`
	ID      int64           `json:"id"`
	Version string          `json:"version"`
	S       string          `json:"s"`
	TF      string          `json:"tf"`
	B       []*float64      `json:"b"`
	F       []*float64      `json:"f"`
	Bars    json.RawMessage `json:"bars"`
	Error   string          `json:"error"`
	C       int64           `json:"c"`
	Srv     int64           `json:"srv"`
}

// readMsgs reads one frame: a JSON array of messages.
func readMsgs(t *testing.T, ctx context.Context, c *websocket.Conn) []wireMsg {
	t.Helper()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var msgs []wireMsg
	if err := json.Unmarshal(data, &msgs); err != nil {
		t.Fatalf("frame %s: %v", data, err)
	}
	return msgs
}

// next returns the next message of type typ, reading frames as needed.
func next(t *testing.T, ctx context.Context, c *websocket.Conn, pending *[]wireMsg, typ string) wireMsg {
	t.Helper()
	for {
		for len(*pending) > 0 {
			m := (*pending)[0]
			*pending = (*pending)[1:]
			if m.T == typ {
				return m
			}
		}
		*pending = readMsgs(t, ctx, c)
	}
}

func TestHealthReportsVersion(t *testing.T) {
	f := newServer(t)
	res, err := http.Get(f.srv.URL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body api.Health
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || body.Version != "test-version" || body.Status != "ok" || len(body.Feeds) != 1 {
		t.Fatalf("status %d, body %+v", res.StatusCode, body)
	}
}

func TestUnknownAPIPathIsJSONNotTheWebApp(t *testing.T) {
	f := newServer(t)
	for _, p := range []string{"/api/nope", "/api", "/mcp", "/mcp/sse"} {
		res, err := http.Get(f.srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound || res.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s: status %d, content type %q", p, res.StatusCode, res.Header.Get("Content-Type"))
		}
	}
}

func TestSymbolsAndTiles(t *testing.T) {
	f := newServer(t)
	res, err := http.Get(f.srv.URL + "/api/symbols")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Symbols     []symbol.Info `json:"symbols"`
		Attribution string        `json:"attribution"`
	}
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list.Symbols) != 1 || list.Symbols[0].Attribution || list.Attribution == "" {
		t.Fatalf("symbols = %+v", list)
	}

	i := market.TileIndex(market.M1, 1797000000)
	res, err = http.Get(f.srv.URL + "/api/tiles?s=SYNTH:TEST&tf=1m&i=" + itoa(i))
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	tile, err := tiles.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	// 119 closed bars (the 120th is forming and not in tiles).
	if len(tile.Bars) != 119 || tile.Bars[0].T != 1797000000 || tile.Flags&tiles.FlagVolume == 0 || tile.Flags&tiles.FlagComplete != 0 {
		t.Fatalf("tile: %d bars, flags %b, first %+v", len(tile.Bars), tile.Flags, tile.Bars[0])
	}
	if res.Header.Get("X-Attribution") != "" {
		t.Error("a synthetic tile carries the Twelve Data attribution")
	}

	for _, q := range []string{"s=NOPE&tf=1m&i=0", "s=SYNTH:TEST&tf=2m&i=0", "s=SYNTH:TEST&tf=1m"} {
		res, _ := http.Get(f.srv.URL + "/api/tiles?" + q)
		res.Body.Close()
		if res.StatusCode < 400 {
			t.Errorf("%s: status %d", q, res.StatusCode)
		}
	}
}

func itoa(i int64) string { b, _ := json.Marshal(i); return string(b) }

func TestAttachSnapshotThenUpdates(t *testing.T) {
	f := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := f.dial(t, ctx)
	var pending []wireMsg

	if hello := next(t, ctx, c, &pending, "hello"); hello.Version != "test-version" {
		t.Fatalf("hello = %+v", hello)
	}
	c.Write(ctx, websocket.MessageText, []byte(`{"op":"attach","id":7,"s":"SYNTH:TEST","tf":"5m","n":10}`))
	snap := next(t, ctx, c, &pending, "snap")
	var cols struct{ T []int64 }
	json.Unmarshal(snap.Bars, &cols)
	if snap.ID != 7 || snap.TF != "5m" || len(cols.T) != 10 || snap.F == nil {
		t.Fatalf("snap = id %d tf %s, %d bars, forming %v", snap.ID, snap.TF, len(cols.T), snap.F)
	}

	// A tick in the forming 5m bar arrives as a whole bar.
	f.symbols.Route(market.Tick{Symbol: "SYNTH:TEST", TS: (1797000000 + 119*60 + 30) * 1000, Price: 500, Volume: 2, Recv: time.Now().UnixMilli()})
	bar := next(t, ctx, c, &pending, "bar")
	if bar.TF != "5m" || bar.B == nil || *bar.B[2] != 500 || bar.Srv == 0 {
		t.Fatalf("bar = %+v", bar)
	}

	c.Write(ctx, websocket.MessageText, []byte(`{"op":"ping","c":12345}`))
	if pong := next(t, ctx, c, &pending, "pong"); pong.C != 12345 || pong.Srv == 0 {
		t.Fatalf("pong = %+v", pong)
	}
	c.Write(ctx, websocket.MessageText, []byte(`{"op":"attach","id":8,"s":"NOPE","tf":"1m"}`))
	if e := next(t, ctx, c, &pending, "error"); e.ID != 8 || e.Error != "unknown symbol" {
		t.Fatalf("error = %+v", e)
	}
}

func TestShutdownClosesClientsAndRefusesNewOnes(t *testing.T) {
	f := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := f.dial(t, ctx)
	var pending []wireMsg
	next(t, ctx, c, &pending, "hello")

	closed := make(chan struct{})
	go func() {
		f.hub.Close(ctx)
		close(closed)
	}()
	_, _, err := c.Read(ctx)
	var closeErr websocket.CloseError
	if !errors.As(err, &closeErr) || closeErr.Code != websocket.StatusGoingAway {
		t.Fatalf("read after shutdown: %v, want a going-away close", err)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("hub.Close did not return within 2 s")
	}
	c2 := f.dial(t, ctx)
	if _, _, err := c2.Read(ctx); !errors.As(err, &closeErr) || closeErr.Code != websocket.StatusGoingAway {
		t.Fatalf("read on a closed hub: %v, want a going-away close", err)
	}
}

func TestAttachBudgetPerConnection(t *testing.T) {
	f := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := f.dial(t, ctx)
	for i := range 60 {
		c.Write(ctx, websocket.MessageText, []byte(fmt.Sprintf(`{"op":"attach","id":%d,"s":"SYNTH:TEST","tf":"1m","n":10}`, i+1)))
	}
	snaps, refused := 0, 0
	for snaps+refused < 60 {
		for _, m := range readMsgs(t, ctx, c) {
			switch {
			case m.T == "snap":
				snaps++
			case m.T == "error" && strings.Contains(m.Error, "too many attach"):
				refused++
			}
		}
	}
	if refused == 0 || snaps < 40 {
		t.Fatalf("snapshots %d, refused %d: want the first ~40 served and the rest refused", snaps, refused)
	}
}
