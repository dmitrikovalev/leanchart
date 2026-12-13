// Package hub owns the WebSocket sessions of browser clients (plan D6, §4.3).
//
// Each client has a reader (attach, detach, ping) and one writer goroutine.
// Symbol actors push serialised messages into the client's outbox without
// blocking; the outbox keeps the latest message per (stream, bar), so a slow
// client loses intermediate updates of a bar but always receives its last
// one. The writer sends everything queued as one frame: a JSON array of
// messages. Wire format: web/src/data/protocol.ts.
package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"charts/internal/market"
	"charts/internal/symbol"
	"charts/internal/views"
)

const (
	// writeTimeout bounds one frame to one client. A client that cannot take
	// a frame in this time is disconnected; it reconnects and attaches again.
	writeTimeout = 5 * time.Second
	// readTimeout: clients ping every 5 s, so silence this long means the
	// connection is dead (a half-open TCP connection never reports itself).
	readTimeout = 30 * time.Second
	// Outbox limits. Conflation keeps the outbox small (a few keys per
	// stream), so hitting these means the client stopped reading.
	maxOutboxKeys  = 20_000
	maxOutboxBytes = 16 << 20
	// orderedStream marks outbox keys that are never conflated.
	orderedStream = ^uint32(0)
)

// Hub tracks the open client connections.
type Hub struct {
	version string
	symbols *symbol.Registry
	views   *views.Store

	mu     sync.Mutex
	conns  map[*client]struct{}
	closed bool

	frames atomic.Int64
	bytes  atomic.Int64
	slow   atomic.Int64 // clients dropped for not reading
}

// New returns an empty hub. store may be nil (no shared views).
func New(version string, symbols *symbol.Registry, store *views.Store) *Hub {
	return &Hub{version: version, symbols: symbols, views: store, conns: make(map[*client]struct{})}
}

// Stats are the hub's counters for /health and the HUD.
type Stats struct {
	Clients     int   `json:"clients"`
	Frames      int64 `json:"frames"`
	Bytes       int64 `json:"bytes"`
	SlowDropped int64 `json:"slow_dropped"`
}

// Stats reports the counters now.
func (h *Hub) Stats() Stats {
	h.mu.Lock()
	n := len(h.conns)
	h.mu.Unlock()
	return Stats{Clients: n, Frames: h.frames.Load(), Bytes: h.bytes.Load(), SlowDropped: h.slow.Load()}
}

// Clients reports the number of open connections.
func (h *Hub) Clients() int { return h.Stats().Clients }

// client is one WebSocket session.
type client struct {
	hub  *Hub
	conn *websocket.Conn

	mu      sync.Mutex
	keys    []symbol.Key
	msgs    map[symbol.Key][]byte
	bytes   int
	seq     int64
	over    bool // outbox limit hit: the writer closes the connection
	stopped bool
	wake    chan struct{}

	// attached and the attach budget are touched only by the reader goroutine.
	attached     map[attachment]*symbol.Actor
	attachTokens float64
	attachLast   time.Time

	// The shared view this browser shows (plan D11).
	viewMu     sync.Mutex
	viewID     string
	viewOwner  bool
	viewCancel func()
}

// ViewChanged implements views.Listener.
func (c *client) ViewChanged(v views.View, by views.Author) {
	c.PushOrdered(marshal(map[string]any{"t": "view", "view": v, "by": by}))
}

// ActivityAdded implements views.Listener.
func (c *client) ActivityAdded(a views.Activity) {
	c.PushOrdered(marshal(map[string]any{"t": "activity", "a": a}))
}

// KeysChanged implements views.Listener; only the owner sees the keys.
func (c *client) KeysChanged(viewID string, keys []views.KeyInfo) {
	c.viewMu.Lock()
	owner := c.viewOwner && c.viewID == viewID
	c.viewMu.Unlock()
	if owner {
		c.PushOrdered(marshal(map[string]any{"t": "keys", "view_id": viewID, "keys": keys}))
	}
}

func marshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return errorMsg(0, "internal error")
	}
	return b
}

type attachment struct {
	symbol string
	tf     market.TF
}

// Push implements symbol.Subscriber.
func (c *client) Push(key symbol.Key, msg []byte) {
	c.mu.Lock()
	if c.stopped || c.over {
		c.mu.Unlock()
		return
	}
	if old, ok := c.msgs[key]; ok {
		c.bytes += len(msg) - len(old)
	} else {
		c.keys = append(c.keys, key)
		c.bytes += len(msg)
	}
	c.msgs[key] = msg
	if len(c.keys) > maxOutboxKeys || c.bytes > maxOutboxBytes {
		c.over = true
	}
	c.mu.Unlock()
	c.signal()
}

// PushOrdered implements symbol.Subscriber.
func (c *client) PushOrdered(msg []byte) {
	c.mu.Lock()
	c.seq++
	key := symbol.Key{Stream: orderedStream, T: c.seq}
	c.mu.Unlock()
	c.Push(key, msg)
}

func (c *client) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// take empties the outbox into one frame appended to buf.
func (c *client) take(buf []byte) (frame []byte, over bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.keys) == 0 {
		return buf, c.over
	}
	buf = append(buf, '[')
	for i, k := range c.keys {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = append(buf, c.msgs[k]...)
	}
	buf = append(buf, ']')
	c.keys = c.keys[:0]
	clear(c.msgs)
	c.bytes = 0
	return buf, c.over
}

// ServeWS upgrades the request and serves the connection until it closes.
func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	// Accept checks that the Origin header matches the Host, so other sites
	// cannot open a socket from a visitor's browser. Clients without an
	// Origin (websocat, health checks) are allowed.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)

	c := &client{
		hub:      h,
		conn:     conn,
		msgs:     make(map[symbol.Key][]byte),
		wake:     make(chan struct{}, 1),
		attached: make(map[attachment]*symbol.Actor),
		// A full budget at connect: a page attaches a few streams at once.
		attachTokens: 40,
		attachLast:   time.Now(),
	}
	if !h.add(c) {
		conn.Close(websocket.StatusGoingAway, "server is restarting")
		return
	}
	defer h.remove(c)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer c.detachAll()

	c.PushOrdered(helloMsg(h.version))
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		defer cancel()
		c.writeLoop(ctx)
	}()
	c.readLoop(ctx)
	cancel()
	<-writerDone
}

func (c *client) writeLoop(ctx context.Context) {
	var buf []byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.wake:
		}
		frame, over := c.take(buf[:0])
		if over {
			c.hub.slow.Add(1)
			c.conn.Close(websocket.StatusPolicyViolation, "client too slow")
			return
		}
		if len(frame) == 0 {
			continue
		}
		wctx, wcancel := context.WithTimeout(ctx, writeTimeout)
		err := c.conn.Write(wctx, websocket.MessageText, frame)
		wcancel()
		if err != nil {
			if ctx.Err() == nil {
				c.hub.slow.Add(1)
			}
			return
		}
		c.hub.frames.Add(1)
		c.hub.bytes.Add(int64(len(frame)))
		buf = frame
		if cap(buf) > 1<<20 {
			buf = nil // do not keep a snapshot-sized buffer forever
		}
	}
}

// clientMsg is every message a browser sends.
type clientMsg struct {
	Op    string       `json:"op"`
	ID    int64        `json:"id"`
	S     string       `json:"s"`
	TF    string       `json:"tf"`
	N     int          `json:"n"`
	C     int64        `json:"c"`     // ping: client time, echoed in pong
	View  string       `json:"view"`  // view, report: the view ID
	Owner string       `json:"owner"` // view, report: the owner token
	Set   *views.Patch `json:"set"`   // report: the browser's state
}

func (c *client) readLoop(ctx context.Context) {
	for {
		rctx, rcancel := context.WithTimeout(ctx, readTimeout)
		_, data, err := c.conn.Read(rctx)
		rcancel()
		if err != nil {
			return
		}
		var m clientMsg
		if err := json.Unmarshal(data, &m); err != nil {
			c.PushOrdered(errorMsg(0, "message is not JSON"))
			continue
		}
		switch m.Op {
		case "ping":
			c.PushOrdered(pongMsg(m.C))
		case "attach":
			c.attach(ctx, m)
		case "detach":
			c.detach(m)
		case "view":
			c.watchView(m)
		case "report":
			if c.hub.views != nil && m.Set != nil {
				if _, err := c.hub.views.Report(m.View, m.Owner, *m.Set); err != nil {
					c.PushOrdered(errorMsg(m.ID, err.Error()))
				}
			}
		default:
			c.PushOrdered(errorMsg(m.ID, "unknown op"))
		}
	}
}

func (c *client) attach(ctx context.Context, m clientMsg) {
	a := c.hub.symbols.Get(m.S)
	if a == nil {
		c.PushOrdered(errorMsg(m.ID, "unknown symbol"))
		return
	}
	tf, ok := market.ParseTF(m.TF)
	if !ok {
		c.PushOrdered(errorMsg(m.ID, "unknown timeframe"))
		return
	}
	// A snapshot is built in the symbol's actor, the hot path: a client
	// may ask for at most 20 a second (40 at once).
	now := time.Now()
	c.attachTokens = min(40, c.attachTokens+now.Sub(c.attachLast).Seconds()*20)
	c.attachLast = now
	if c.attachTokens < 1 {
		c.PushOrdered(errorMsg(m.ID, "too many attach requests; slow down"))
		return
	}
	c.attachTokens--
	actx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.Attach(actx, c, tf, m.N, m.ID); err != nil {
		// The attach may still run in the actor after we gave up: queue a
		// detach behind it, or the actor would keep this client forever.
		a.Detach(c, int(tf))
		c.PushOrdered(errorMsg(m.ID, "attach failed"))
		return
	}
	c.attached[attachment{m.S, tf}] = a
}

func (c *client) detach(m clientMsg) {
	tf, ok := market.ParseTF(m.TF)
	if !ok {
		return
	}
	key := attachment{m.S, tf}
	if a := c.attached[key]; a != nil {
		a.Detach(c, int(tf))
		delete(c.attached, key)
	}
}

// watchView subscribes the browser to a shared view: the view now, the
// recent activity, and the keys if it is the owner.
func (c *client) watchView(m clientMsg) {
	store := c.hub.views
	if store == nil {
		return
	}
	v, ok := store.Get(m.View)
	if !ok {
		c.PushOrdered(errorMsg(m.ID, "view not found"))
		return
	}
	owner := store.IsOwner(m.View, m.Owner)
	// Never call the store while holding viewMu: the store calls KeysChanged,
	// which takes viewMu, under its own lock.
	c.viewMu.Lock()
	old := c.viewCancel
	c.viewID, c.viewOwner, c.viewCancel = m.View, owner, nil
	c.viewMu.Unlock()
	if old != nil {
		old()
	}
	cancel := store.Listen(m.View, c)
	c.viewMu.Lock()
	c.viewCancel = cancel
	c.viewMu.Unlock()
	// Read the view after listening, so no change can fall between the two.
	if latest, ok := store.Get(m.View); ok {
		v = latest
	}
	c.PushOrdered(marshal(map[string]any{"t": "view", "view": v, "by": views.Author{Kind: "server"}, "owner": owner}))
	for _, a := range store.Activity(m.View, 30) {
		c.ActivityAdded(a)
	}
	if owner {
		c.KeysChanged(m.View, store.Keys(m.View))
	}
}

func (c *client) detachAll() {
	c.viewMu.Lock()
	cancel := c.viewCancel
	c.viewCancel = nil
	c.viewMu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	seen := map[*symbol.Actor]bool{}
	for _, a := range c.attached {
		if !seen[a] {
			a.Detach(c, -1)
			seen[a] = true
		}
	}
}

func helloMsg(version string) []byte {
	b := []byte(`{"t":"hello","version":`)
	b = strconv.AppendQuote(b, version)
	b = append(b, `,"srv":`...)
	b = strconv.AppendInt(b, time.Now().UnixMilli(), 10)
	return append(b, '}')
}

func pongMsg(clientTime int64) []byte {
	b := []byte(`{"t":"pong","c":`)
	b = strconv.AppendInt(b, clientTime, 10)
	b = append(b, `,"srv":`...)
	b = strconv.AppendInt(b, time.Now().UnixMilli(), 10)
	return append(b, '}')
}

func errorMsg(id int64, text string) []byte {
	b := []byte(`{"t":"error","id":`)
	b = strconv.AppendInt(b, id, 10)
	b = append(b, `,"error":`...)
	b = strconv.AppendQuote(b, text)
	return append(b, '}')
}

// Close refuses new connections and closes the open ones with "going away".
// It returns when every close handshake has finished or ctx is done,
// whichever comes first.
func (h *Hub) Close(ctx context.Context) {
	h.mu.Lock()
	h.closed = true
	conns := make([]*websocket.Conn, 0, len(h.conns))
	for c := range h.conns {
		conns = append(conns, c.conn)
	}
	h.mu.Unlock()

	done := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		for _, c := range conns {
			wg.Go(func() { c.Close(websocket.StatusGoingAway, "server is restarting") })
		}
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		for _, c := range conns {
			c.CloseNow()
		}
	}
}

func (h *Hub) add(c *client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.conns[c] = struct{}{}
	return true
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.conns, c)
}
