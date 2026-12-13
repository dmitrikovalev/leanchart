package hub

import (
	"encoding/json"
	"fmt"
	"testing"

	"charts/internal/symbol"
)

func newTestClient() *client {
	return &client{msgs: map[symbol.Key][]byte{}, wake: make(chan struct{}, 1)}
}

// A client that is not reading keeps only the latest update of each bar, and
// the final update of a closed bar survives the first ticks of the next one
// (plan D6: the conflation key includes the bar's open time).
func TestOutboxConflatesPerBarAndKeepsClosedBars(t *testing.T) {
	c := newTestClient()
	c.PushOrdered([]byte(`{"t":"snap"}`))
	for i := range 100 {
		c.Push(symbol.Key{Stream: 1, T: 60}, []byte(fmt.Sprintf(`{"t":"bar","b":[60,%d]}`, i)))
	}
	for i := range 50 {
		c.Push(symbol.Key{Stream: 1, T: 120}, []byte(fmt.Sprintf(`{"t":"bar","b":[120,%d]}`, i)))
	}
	c.Push(symbol.Key{Stream: 2, T: 60}, []byte(`{"t":"bar","b":[60,-1]}`))

	frame, over := c.take(nil)
	if over {
		t.Fatal("outbox reported overflow")
	}
	var msgs []struct {
		T string    `json:"t"`
		B []float64 `json:"b"`
	}
	if err := json.Unmarshal(frame, &msgs); err != nil {
		t.Fatalf("%s: %v", frame, err)
	}
	if len(msgs) != 4 || msgs[0].T != "snap" ||
		msgs[1].B[1] != 99 || msgs[2].B[1] != 49 || msgs[3].B[1] != -1 {
		t.Fatalf("frame = %s", frame)
	}
	if frame, _ := c.take(nil); len(frame) != 0 {
		t.Fatalf("second take = %s, want empty", frame)
	}
}

func TestOutboxOverflowMarksClientTooSlow(t *testing.T) {
	c := newTestClient()
	for i := range maxOutboxKeys + 1 {
		c.Push(symbol.Key{Stream: 1, T: int64(i)}, []byte(`{}`))
	}
	if _, over := c.take(nil); !over {
		t.Fatal("no overflow after maxOutboxKeys distinct bars")
	}
}
