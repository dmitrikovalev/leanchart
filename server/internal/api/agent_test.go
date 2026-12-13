package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"charts/internal/api"
	"charts/internal/hub"
	"charts/internal/market"
	"charts/internal/symbol"
	"charts/internal/tools"
	"charts/internal/views"
)

const ownerTok = "owner-0123456789abcdef"

func agentServer(t *testing.T) (*httptest.Server, *views.Store) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	reg := symbol.NewRegistry(ctx)
	for _, s := range []struct {
		name string
		td   bool
	}{{"BTC/USD", true}, {"SYNTH:WALK", false}} {
		book := market.NewBook(s.name, false, 5000)
		var m1 []market.Bar
		now := time.Now().Unix() / 60 * 60
		for i := range 3000 {
			p := 46000 + 200*float64(i%50)/50
			m1 = append(m1, market.Bar{T: now - int64(2999-i)*60, O: p, H: p + 5, L: p - 5, C: p + 1, V: market.NoVolume})
		}
		book.SeedFrom1m(m1, nil)
		kind := symbol.KindLive
		if !s.td {
			kind = symbol.KindSynthetic
		}
		reg.Add(symbol.Info{Symbol: s.name, Kind: kind, Precision: 2, Attribution: s.td}, book)
	}
	store := views.NewStore()
	srv := httptest.NewServer(api.New(api.Options{
		Version: "t", Started: time.Now(), Hub: hub.New("t", reg, store), Symbols: reg,
		Views: store, Tools: &tools.Env{Symbols: reg, Views: store},
		Static: http.NotFoundHandler(),
	}))
	t.Cleanup(srv.Close)
	return srv, store
}

func call(t *testing.T, srv *httptest.Server, method, path, token, owner string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, srv.URL+path, &buf)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if owner != "" {
		req.Header.Set("X-Owner-Token", owner)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestAgentScopesUndoRevokeAndAttribution(t *testing.T) {
	srv, _ := agentServer(t)
	code, v := call(t, srv, "POST", "/api/views", "", ownerTok, map[string]any{"symbol": "BTC/USD", "tf": "1h", "indicators": []string{"EMA 20"}})
	if code != 201 {
		t.Fatalf("create view: %d %v", code, v)
	}
	id := v["id"].(string)
	key := func(scope string) string {
		code, k := call(t, srv, "POST", "/api/views/"+id+"/keys", "", ownerTok, map[string]any{"scope": scope, "label": "Claude"})
		if code != 201 || !strings.Contains(k["command"].(string), "Authorization: Bearer ck_") {
			t.Fatalf("key: %d %v", code, k)
		}
		return k["token"].(string)
	}
	if code, _ := call(t, srv, "POST", "/api/views/"+id+"/keys", "", "intruder-000000000000", map[string]any{"scope": "read"}); code != 403 {
		t.Fatalf("stranger created a key: %d", code)
	}
	read, ctl := key("read"), key("control")

	// Open tools carry the attribution; synthetic data says what it is.
	code, d := call(t, srv, "POST", "/api/tools/describe_chart", "", "", map[string]any{"symbol": "BTC/USD", "tf": "1h"})
	if code != 200 || d["attribution"] != tools.Attribution || d["momentum"] == nil || d["summary"] == "" {
		t.Fatalf("describe_chart: %d %v", code, d)
	}
	_, d = call(t, srv, "POST", "/api/tools/describe_chart", "", "", map[string]any{"symbol": "SYNTH:WALK", "tf": "1h"})
	if d["attribution"] != nil || d["data_source"] == nil {
		t.Fatalf("synthetic carries Twelve Data's attribution: %v", d)
	}
	if code, d = call(t, srv, "POST", "/api/tools/describe_chart", "", "", map[string]any{"symbol": "NOPE", "tf": "1h"}); code != 404 || !strings.Contains(d["error"].(string), "BTC/USD") {
		t.Fatalf("unknown symbol: %d %v", code, d)
	}

	// View tools need a key with the right scope.
	if code, _ := call(t, srv, "POST", "/api/tools/describe_view", "", "", map[string]any{"view_id": id}); code != 401 {
		t.Fatalf("describe_view without a key: %d", code)
	}
	code, d = call(t, srv, "POST", "/api/tools/describe_view", read, "", map[string]any{"view_id": id})
	if code != 200 || d["view"] == nil || d["attribution"] == nil || d["annotations_note"] == nil {
		t.Fatalf("describe_view: %d %v", code, d)
	}
	ann := map[string]any{"view_id": id, "type": "level", "price": 46500, "label": "Support 46,500", "reason": "three touches"}
	if code, _ := call(t, srv, "POST", "/api/tools/annotate_view", read, "", ann); code != 403 {
		t.Fatalf("read key annotated: %d", code)
	}
	if code, d = call(t, srv, "POST", "/api/tools/annotate_view", ctl, "", ann); code != 200 || d["annotation_id"] == nil {
		t.Fatalf("annotate: %d %v", code, d)
	}
	if code, _ := call(t, srv, "POST", "/api/tools/set_view", read, "", map[string]any{"view_id": id, "tf": "4h"}); code != 403 {
		t.Fatalf("read key controlled the view: %d", code)
	}
	code, d = call(t, srv, "POST", "/api/tools/set_view", ctl, "", map[string]any{"view_id": id, "tf": "4h", "add_indicators": []string{"MACD"}})
	if code != 200 {
		t.Fatalf("set_view: %d %v", code, d)
	}
	_, got := call(t, srv, "GET", "/api/views/"+id, "", "", nil)
	if got["tf"] != "4h" || len(got["indicators"].([]any)) != 2 || len(got["annotations"].([]any)) != 1 {
		t.Fatalf("view after set_view: %v", got)
	}

	// Undo the set_view from the activity log.
	_, acts := call(t, srv, "GET", "/api/views/"+id+"/activity", "", "", nil)
	var undoID string
	for _, a := range acts["activity"].([]any) {
		if m := a.(map[string]any); m["tool"] == "set_view" {
			undoID = m["id"].(string)
		}
	}
	if code, back := call(t, srv, "POST", "/api/views/"+id+"/undo/"+undoID, "", ownerTok, nil); code != 200 || back["tf"] != "1h" || len(back["indicators"].([]any)) != 1 {
		t.Fatalf("undo: %d %v", code, back)
	}

	// Revoke: the key stops working at once.
	for _, k := range httpKeys(t, srv, id) {
		call(t, srv, "DELETE", "/api/views/"+id+"/keys/"+k, "", ownerTok, nil)
	}
	if code, _ := call(t, srv, "POST", "/api/tools/describe_view", ctl, "", map[string]any{"view_id": id}); code != 401 {
		t.Fatalf("revoked key: %d", code)
	}
}

// httpKeys lists the view's key IDs through the owner's endpoint.
func httpKeys(t *testing.T, srv *httptest.Server, viewID string) []string {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+"/api/views/"+viewID+"/keys", nil)
	req.Header.Set("X-Owner-Token", ownerTok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Keys []struct{ ID string } `json:"keys"`
	}
	json.NewDecoder(res.Body).Decode(&out)
	var ids []string
	for _, k := range out.Keys {
		ids = append(ids, k.ID)
	}
	if len(ids) == 0 {
		t.Fatal("no keys listed for the owner")
	}
	return ids
}

func TestMCPContract(t *testing.T) {
	srv, store := agentServer(t)
	v, _ := store.Create(ownerTok, views.View{Symbol: "BTC/USD", TF: "1h"})
	tok, _, _ := store.CreateKey(v.ID, ownerTok, "Claude", views.ScopeAnnotate, time.Hour)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp/k/" + tok}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if !strings.Contains(sess.InitializeResult().Instructions, "untrusted") {
		t.Fatal("MCP instructions do not warn about annotation text")
	}
	list, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range list.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"describe_view", "describe_chart", "get_candles", "annotate_view", "set_view", "list_symbols"} {
		if !names[want] {
			t.Errorf("tool %s missing; have %v", want, names)
		}
	}
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "describe_view", Arguments: map[string]any{"view_id": v.ID}})
	if err != nil || res.IsError {
		t.Fatalf("describe_view over MCP: %v %+v", err, res)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, `"attribution"`) || !strings.Contains(text, v.ID) {
		t.Fatalf("describe_view text: %.300s", text)
	}
	res, _ = sess.CallTool(ctx, &mcp.CallToolParams{Name: "set_view", Arguments: map[string]any{"view_id": v.ID, "tf": "4h"}})
	if !res.IsError {
		t.Fatal("an Annotate key changed the view over MCP")
	}
}

func TestLimitsAndValidation(t *testing.T) {
	srv, store := agentServer(t)
	// View creation is limited per address.
	limited := false
	for range 25 {
		if code, _ := call(t, srv, "POST", "/api/views", "", ownerTok, map[string]any{"symbol": "BTC/USD", "tf": "1h"}); code == 429 {
			limited = true
		}
	}
	if !limited {
		t.Fatal("25 views in a row from one address were all accepted")
	}
	// Made-up tokens share the address's budget.
	got429 := false
	for i := range 80 {
		code, _ := call(t, srv, "POST", "/api/tools/list_symbols", fmt.Sprintf("ck_fake%d", i), "", map[string]any{})
		if code == 429 {
			got429 = true
		}
	}
	if !got429 {
		t.Fatal("random tokens bypassed the rate limit")
	}
	// set_view checks its input.
	v, _ := store.Create(ownerTok, views.View{Symbol: "BTC/USD", TF: "1h"})
	tok, _, _ := store.CreateKey(v.ID, ownerTok, "c", views.ScopeControl, time.Hour)
	time.Sleep(2100 * time.Millisecond) // refill the address's budget (20/s)
	if code, _ := call(t, srv, "POST", "/api/tools/set_view", tok, "", map[string]any{"view_id": v.ID, "mode": "sideways"}); code != 400 {
		t.Fatalf("an invalid mode: %d", code)
	}
	nine := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	if code, _ := call(t, srv, "POST", "/api/tools/set_view", tok, "", map[string]any{"view_id": v.ID, "add_indicators": nine}); code != 400 {
		t.Fatalf("nine indicators at once: %d", code)
	}
}

// The store tells listeners under its lock; a browser watching a view while
// keys are created must not deadlock with the hub.
func TestViewWatchersAndKeyChangesDoNotDeadlock(t *testing.T) {
	srv, store := agentServer(t)
	v, _ := store.Create(ownerTok, views.View{Symbol: "BTC/USD", TF: "1h"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	go func() {
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			if _, _, err := store.CreateKey(v.ID, ownerTok, "x", views.ScopeRead, time.Hour); err != nil {
				for _, k := range store.Keys(v.ID) {
					store.Revoke(v.ID, ownerTok, k.ID)
				}
			}
		}
	}()
	for range 200 {
		msg, _ := json.Marshal(map[string]any{"op": "view", "view": v.ID, "owner": ownerTok})
		if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("deadlock between the hub and the view store")
	}
}
