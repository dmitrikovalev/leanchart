// Package tiles encodes history tiles (plan D7): a fixed, time-aligned range
// of bars as binary float64 columns the browser views in place with
// new Float64Array(buf, offset, n), without parsing.
//
// Layout (little-endian), mirrored by web/src/data/tiles.ts:
//
//	0   [4]byte  magic "CHT1"
//	4   uint32   n, number of bars
//	8   uint32   flags: bit 0 has volume, bit 1 complete (the range is closed)
//	12  uint32   reserved, 0
//	16  float64  from: open time of the first bar slot (Unix s)
//	24  float64  to: end of the range, exclusive
//	32  float64[n] t, then o, h, l, c, v; v is NaN without volume
//
// The header is 32 bytes, so every column starts on an 8-byte boundary.
//
// The Twelve Data REST client and the disk cache in /opt/charts/data/tiles
// (plan D13) belong here too; they arrive with the key.
package tiles

import (
	"encoding/binary"
	"errors"
	"math"

	"charts/internal/market"
)

// HeaderSize is the byte length of the header.
const HeaderSize = 32

// Flags of a tile.
const (
	FlagVolume   = 1 << 0
	FlagComplete = 1 << 1
)

var magic = [4]byte{'C', 'H', 'T', '1'}

// Tile is one decoded tile.
type Tile struct {
	From, To int64
	Flags    uint32
	Bars     []market.Bar
}

// Encode returns the binary form of t.
func Encode(t Tile) []byte {
	n := len(t.Bars)
	buf := make([]byte, HeaderSize+6*8*n)
	copy(buf[0:4], magic[:])
	binary.LittleEndian.PutUint32(buf[4:], uint32(n))
	binary.LittleEndian.PutUint32(buf[8:], t.Flags)
	binary.LittleEndian.PutUint64(buf[16:], math.Float64bits(float64(t.From)))
	binary.LittleEndian.PutUint64(buf[24:], math.Float64bits(float64(t.To)))
	col := func(k int) []byte { return buf[HeaderSize+k*8*n : HeaderSize+(k+1)*8*n] }
	put := func(dst []byte, i int, f float64) { binary.LittleEndian.PutUint64(dst[i*8:], math.Float64bits(f)) }
	ts, o, h, l, c, v := col(0), col(1), col(2), col(3), col(4), col(5)
	for i, b := range t.Bars {
		put(ts, i, float64(b.T))
		put(o, i, b.O)
		put(h, i, b.H)
		put(l, i, b.L)
		put(c, i, b.C)
		put(v, i, b.V)
	}
	return buf
}

// Decode parses a tile (tests and tools; the browser reads it in place).
func Decode(buf []byte) (Tile, error) {
	if len(buf) < HeaderSize || [4]byte(buf[0:4]) != magic {
		return Tile{}, errors.New("tiles: not a tile")
	}
	n := int(binary.LittleEndian.Uint32(buf[4:]))
	if len(buf) != HeaderSize+6*8*n {
		return Tile{}, errors.New("tiles: truncated")
	}
	f := func(off int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(buf[off:])) }
	t := Tile{
		Flags: binary.LittleEndian.Uint32(buf[8:]),
		From:  int64(f(16)),
		To:    int64(f(24)),
		Bars:  make([]market.Bar, n),
	}
	at := func(k, i int) float64 { return f(HeaderSize + k*8*n + i*8) }
	for i := range n {
		t.Bars[i] = market.Bar{T: int64(at(0, i)), O: at(1, i), H: at(2, i), L: at(3, i), C: at(4, i), V: at(5, i)}
	}
	return t, nil
}
