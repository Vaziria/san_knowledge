package san_btree

import (
	"encoding/hex"
	"hash/fnv"
	"reflect"
	"testing"
)

// Value types that were allowed before pointers and slices were: their
// descriptions (and so the hash kept in every index's meta) must never
// change, or files made with them stop opening.

type oldNested struct {
	A [2]struct{ S string }
	B complex128
	c uint16 // unexported fields count too
}

type oldMixed struct {
	I     oldNested
	U     uint8
	Grid  [2][3]int32
	Empty struct{}
	F     float32
	Name  string
}

type oldResource struct { // san_avtub's Resource before it had a pointer
	EmbedLink string
	Title     string
}

// oldPins were printed by the codec as it was before pointers and slices
// were allowed (commit bea78dd), from these same types.
var oldPins = []struct {
	typ  reflect.Type
	desc string
	hash uint64
}{
	{reflect.TypeFor[int](), "int:8;", 0xdea6266df1a523c5},
	{reflect.TypeFor[int64](), "int64:8;", 0xcb7a1e2f896e8fe7},
	{reflect.TypeFor[bool](), "bool:1;", 0x2a527e650d9b3865},
	{reflect.TypeFor[float64](), "float64:8;", 0x48029f5c17c3282},
	{reflect.TypeFor[string](), "string;", 0x80eb73b1f909dc39},
	{reflect.TypeFor[[4]uint8](), "[4]uint8:1;", 0xe14e565eeb41d597},
	{reflect.TypeFor[[3]string](), "[3]string;", 0xc1d7c176a9ead000},
	{reflect.TypeFor[Point](), "struct:24{X@0:int32:4;Y@4:int32:4;Z@8:float64:8;Flags@16:[3]bool:1;}", 0x528be37c6dde672f},
	{reflect.TypeFor[Keyword](), "struct:72{Name@0:string;Interest@16:int64:8;Tags@24:[2]string;Score@56:float64:8;Pos@64:[3]int16:2;OK@70:bool:1;}", 0x2a41a450ed96ecbb},
	{reflect.TypeFor[benchValue](), "struct:24{A@0:int64:8;B@8:int64:8;C@16:float64:8;}", 0x133b385e8bf0d5f6},
	{reflect.TypeFor[oldNested](), "struct:56{A@0:[2]struct:16{S@0:string;}B@32:complex128:16;c@48:uint16:2;}", 0x5cefb4623f83e354},
	{reflect.TypeFor[oldMixed](), "struct:104{I@0:struct:56{A@0:[2]struct:16{S@0:string;}B@32:complex128:16;c@48:uint16:2;}U@56:uint8:1;Grid@60:[2][3]int32:4;Empty@84:struct:0{}F@84:float32:4;Name@88:string;}", 0x57501b3c61f5a5f2},
	{reflect.TypeFor[oldResource](), "struct:32{EmbedLink@0:string;Title@16:string;}", 0x49874cbdab13034f},
}

// TestOldValueHashes: every type allowed before keeps its description and
// the hash in the meta, so index files made with it open unchanged.
func TestOldValueHashes(t *testing.T) {
	for _, p := range oldPins {
		d, _, err := describeValue(p.typ)
		if err != nil {
			t.Fatalf("%s: %v", p.typ, err)
		}
		h := fnv.New64a()
		h.Write([]byte(d))
		if d != p.desc || h.Sum64() != p.hash {
			t.Errorf("%s: description %q hash %#x, was %q %#x", p.typ, d, h.Sum64(), p.desc, p.hash)
		}
	}
	// The codec's own hash and layout too.
	if c, _ := newValueCodec[Keyword](); c.hash != 0x2a41a450ed96ecbb || c.layout != layoutTagged {
		t.Errorf("Keyword codec: hash %#x layout %d", c.hash, c.layout)
	}
	if c, _ := newValueCodec[Point](); c.hash != 0x528be37c6dde672f || c.layout != layoutRaw {
		t.Errorf("Point codec: hash %#x layout %d", c.hash, c.layout)
	}
	if c, _ := newValueCodec[oldMixed](); c.hash != 0x57501b3c61f5a5f2 || c.layout != layoutTagged {
		t.Errorf("oldMixed codec: hash %#x layout %d", c.hash, c.layout)
	}
}

// TestOldValueBytes: the stored bytes of old types are what the old codec
// wrote (printed by it), and those bytes still decode.
func TestOldValueBytes(t *testing.T) {
	kw, _ := newValueCodec[Keyword]()
	k := Keyword{Name: "ab", Interest: -3, Tags: [2]string{"x", ""}, Score: 1.5, Pos: [3]int16{1, -2, 3}, OK: true}
	const kwOld = "1802000000616206fdffffffffffffff18010000007818000000000e000000000000f83fc8060000000100feff03000101"
	if got := hex.EncodeToString(kw.encode(&k, nil)); got != kwOld {
		t.Errorf("Keyword bytes\n got %s\nwant %s", got, kwOld)
	}
	b, _ := hex.DecodeString(kwOld)
	var k2 Keyword
	if err := kw.decode(b, &k2, false); err != nil || k2 != k {
		t.Errorf("old Keyword bytes decode to %+v, %v", k2, err)
	}
	mc, _ := newValueCodec[oldMixed]()
	m := oldMixed{I: oldNested{A: [2]struct{ S string }{{"p"}, {"q"}}, B: 2i, c: 7}, U: 9, Grid: [2][3]int32{{1, 2, 3}, {4, 5, 6}}, F: 0.5, Name: "n"}
	const mxOld = "18010000007018010000007110000000000000000000000000000000400907000809c8180000000100000002000000030000000400000005000000060000000d0000003f18010000006e"
	if got := hex.EncodeToString(mc.encode(&m, nil)); got != mxOld {
		t.Errorf("oldMixed bytes\n got %s\nwant %s", got, mxOld)
	}
	b, _ = hex.DecodeString(mxOld)
	var m2 oldMixed
	if err := mc.decode(b, &m2, false); err != nil || m2 != m {
		t.Errorf("old oldMixed bytes decode to %+v, %v", m2, err)
	}
}
