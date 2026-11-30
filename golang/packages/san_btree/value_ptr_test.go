package san_btree

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

// Pointers and slices in values (the user, 2026-11-29: "can we allow
// pointer ?", "and can it support slice ?").

func ptr[T any](v T) *T { return &v }

// roundTrip encodes v and decodes it back in every mode (copy, view,
// arena), checking encodedLen and that the result equals v, nil vs empty
// slices included.
func roundTrip[V any](t *testing.T, name string, v V) {
	t.Helper()
	c, err := newValueCodec[V]()
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	b := c.encode(&v, nil)
	if n := c.encodedLen(&v); n != len(b) {
		t.Fatalf("%s: encodedLen %d, encode %d", name, n, len(b))
	}
	var arena []byte
	for mode, dec := range map[string]func(*V) error{
		"copy":  func(o *V) error { return c.decode(b, o, false) },
		"view":  func(o *V) error { return c.decode(b, o, true) },
		"arena": func(o *V) error { return c.decodeTo(b, o, false, &arena) },
	} {
		var out V
		if err := dec(&out); err != nil {
			t.Fatalf("%s (%s): %v", name, mode, err)
		}
		if !reflect.DeepEqual(out, v) {
			t.Fatalf("%s (%s): got %#v, want %#v", name, mode, out, v)
		}
		// Every byte is used: nothing left over or missing.
		var again V
		if rest, err := decodeFields(c.fields, b, unsafe.Pointer(&again), false, nil); c.layout == layoutTagged && (err != nil || len(rest) != 0) {
			t.Fatalf("%s: %d bytes left over, %v", name, len(rest), err)
		}
	}
}

type withPtrs struct {
	N    *int64
	S    *string
	P    *Point
	K    *Keyword
	PP   **int32
	Nums []int32
	Strs []string
	Pts  []Point
	Ptrs []*int
	Grid [][]int
	Raw  []byte
	Arr  [2][]string
	PS   *[]string
	Zero []struct{}
	ZP   *struct{}
}

func TestPointerSliceRoundTrip(t *testing.T) {
	roundTrip(t, "*int", ptr(42))
	roundTrip(t, "nil *int", (*int)(nil))
	roundTrip(t, "*string", ptr("héllo"))
	roundTrip(t, "*Point", &Point{X: 1, Y: -2, Z: 3.5, Flags: [3]bool{true, false, true}})
	roundTrip(t, "*Keyword", &Keyword{Name: "kasir", Tags: [2]string{"a", "b"}, Pos: [3]int16{1, 2, 3}, OK: true})
	roundTrip(t, "**int", ptr(ptr(7)))
	roundTrip(t, "**int inner nil", ptr((*int)(nil)))
	roundTrip(t, "**int outer nil", (**int)(nil))
	roundTrip(t, "***string", ptr(ptr(ptr("deep"))))
	roundTrip(t, "[]int", []int{1, -2, 3})
	roundTrip(t, "nil []int", []int(nil))
	roundTrip(t, "empty []int", []int{})
	roundTrip(t, "[]string", []string{"a", "", "ccc"})
	roundTrip(t, "nil []string", []string(nil))
	roundTrip(t, "empty []string", []string{})
	roundTrip(t, "[]Point", []Point{{X: 1}, {Y: 2, Flags: [3]bool{true}}})
	roundTrip(t, "[]Keyword", []Keyword{{Name: "x"}, {Tags: [2]string{"", "y"}}})
	roundTrip(t, "[]*int", []*int{ptr(1), nil, ptr(3)})
	roundTrip(t, "[][]int", [][]int{{1, 2}, nil, {}, {3}})
	roundTrip(t, "[][]string", [][]string{{"a"}, nil, {}, {"b", "c"}})
	roundTrip(t, "[]byte", []byte("bytes \x00\xff"))
	roundTrip(t, "nil []byte", []byte(nil))
	roundTrip(t, "empty []byte", []byte{})
	roundTrip(t, "[]struct{}", make([]struct{}, 5))
	roundTrip(t, "*[]byte", ptr([]byte{1, 2}))
	roundTrip(t, "[]*Point", []*Point{{X: 9}, nil})
	roundTrip(t, "[][2]string", [][2]string{{"a", "b"}})
	roundTrip(t, "zero withPtrs", withPtrs{})
	roundTrip(t, "full withPtrs", withPtrs{
		N: ptr(int64(-5)), S: ptr("s"), P: &Point{X: 3}, K: &Keyword{Name: "k"},
		PP: ptr(ptr(int32(8))), Nums: []int32{1, 2}, Strs: []string{"x", ""},
		Pts: []Point{{Z: 1}}, Ptrs: []*int{nil, ptr(2)}, Grid: [][]int{nil, {}, {1}},
		Raw: []byte{0, 1, 2}, Arr: [2][]string{nil, {"q"}}, PS: &[]string{},
		Zero: []struct{}{}, ZP: &struct{}{},
	})
	roundTrip(t, "empty slices withPtrs", withPtrs{Nums: []int32{}, Strs: []string{}, Pts: []Point{}, Ptrs: []*int{},
		Grid: [][]int{}, Raw: []byte{}, Arr: [2][]string{{}, {}}})
}

func TestPointerSliceLayout(t *testing.T) {
	if c, _ := newValueCodec[struct{ A, B int64 }](); c.layout != layoutRaw {
		t.Fatal("numbers only should stay raw")
	}
	if c, _ := newValueCodec[struct {
		A int64
		B *int64
	}](); c.layout != layoutTagged {
		t.Fatal("a pointer field should be tagged")
	}
	if c, _ := newValueCodec[struct{ A []int8 }](); c.layout != layoutTagged {
		t.Fatal("a slice field should be tagged")
	}
	// A struct with a pointer field inside, next to a raw part.
	type mixed struct {
		P  Point // raw block
		Q  *int16
		Bs []byte
	}
	c, _ := newValueCodec[mixed]()
	if len(c.fields) != 3 || c.fields[0].tag != tagRaw || c.fields[1].tag != tagPointer || c.fields[2].tag != tagSlice || !c.fields[2].elem.raw {
		t.Fatalf("fields %+v", c.fields)
	}
}

// TestPointerSliceBytes pins the stored bytes of each new kind.
func TestPointerSliceBytes(t *testing.T) {
	enc := func(name string, got []byte, want string) {
		t.Helper()
		if h := hex.EncodeToString(got); h != want {
			t.Errorf("%s: got %s, want %s", name, h, want)
		}
	}
	pi, _ := newValueCodec[*int32]()
	enc("*int32 5", pi.encode(ptr(ptr(int32(5))), nil), "16"+"01"+"05"+"05000000")
	enc("nil *int32", pi.encode(ptr((*int32)(nil)), nil), "16"+"00")
	bs, _ := newValueCodec[[]byte]()
	enc("[]byte{1,2}", bs.encode(&[]byte{1, 2}, nil), "17"+"02000000"+"0102")
	enc("nil []byte", bs.encode(new([]byte), nil), "17"+"ffffffff")
	enc("empty []byte", bs.encode(&[]byte{}, nil), "17"+"00000000")
	ss, _ := newValueCodec[[]string]()
	enc("[]string{a}", ss.encode(&[]string{"a"}, nil), "17"+"01000000"+"18"+"01000000"+"61")
	type rec struct {
		ID   string
		Tags []string
		P    *Point
	}
	rc, _ := newValueCodec[rec]()
	enc("struct", rc.encode(&rec{ID: "i", Tags: []string{"t"}, P: &Point{X: 1}}, nil),
		"18"+"01000000"+"69"+ // ID
			"17"+"01000000"+"18"+"01000000"+"74"+ // Tags
			"16"+"01"+"c8"+"18000000"+"01000000"+"00000000"+"0000000000000000"+"000000"+"0000000000") // P: one raw block of 24 bytes
}

func TestPointerSliceCorrupt(t *testing.T) {
	bad := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrCorrupt) {
			t.Fatalf("%s: got %v, want ErrCorrupt", name, err)
		}
	}
	pi, _ := newValueCodec[*int32]()
	var p *int32
	bad("pointer flag 2", pi.decode([]byte{tagPointer, 2}, &p, false))
	bad("pointer flag missing", pi.decode([]byte{tagPointer}, &p, false))
	bad("pointee cut", pi.decode([]byte{tagPointer, 1, 5, 1}, &p, false))
	ss, _ := newValueCodec[[]string]()
	var s []string
	// A huge length is refused before allocating.
	bad("huge slice length", ss.decode([]byte{tagSlice, 0xfe, 0xff, 0xff, 0xff, tagString}, &s, false))
	bad("slice length cut", ss.decode([]byte{tagSlice, 1, 0}, &s, false))
	bad("item cut", ss.decode([]byte{tagSlice, 2, 0, 0, 0, tagString, 0, 0, 0, 0}, &s, false))
	bs, _ := newValueCodec[[]int64]()
	var n []int64
	bad("raw items cut", bs.decode([]byte{tagSlice, 2, 0, 0, 0, 1, 2, 3}, &n, false))
}

// Types that contain themselves through pointers or slices.
type listNode struct {
	V    int
	Next *listNode
}

type treeNode struct {
	Name string
	Kids []treeNode
}

type parentA struct{ Child *childB }

type childB struct {
	Name   string
	Parent *parentA
}

type selfPtr *selfPtr

type viaSlice struct{ Items []*viaSlice }

func TestPointerCycleRefused(t *testing.T) {
	check := func(name string, err error, path string) {
		t.Helper()
		if !errors.Is(err, ErrBadValueType) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "leads back") {
			t.Fatalf("%s: got %v, want ErrBadValueType naming %s", name, err, path)
		}
	}
	_, err := newValueCodec[listNode]()
	check("linked list", err, "san_btree.listNode.Next (*san_btree.listNode)")
	_, err = newValueCodec[*listNode]()
	check("pointer to a linked list", err, "*san_btree.listNode.Next")
	_, err = newValueCodec[treeNode]()
	check("tree by slice", err, "san_btree.treeNode.Kids")
	_, err = newValueCodec[parentA]()
	check("parent link", err, "san_btree.parentA.Child.Parent")
	_, err = newValueCodec[selfPtr]()
	check("pointer to itself", err, "san_btree.selfPtr")
	_, err = newValueCodec[[]viaSlice]()
	check("slice of pointers back", err, "[]san_btree.viaSlice[].Items")
	_, err = NewIndex[int, *listNode](tempBase(t))
	check("NewIndex", err, "Next")
	// The same type twice, side by side or nested without a loop, is fine.
	type twice struct {
		A, B *Point
		C    []*Point
		D    [][]Point
		E    **Point
	}
	if _, err := newValueCodec[twice](); err != nil {
		t.Fatal(err)
	}
}

// TestPointerAliasingLost: two pointers to one object come back as two
// objects (documented).
func TestPointerAliasingLost(t *testing.T) {
	type two struct{ A, B *int }
	x := 5
	c, _ := newValueCodec[two]()
	in := two{A: &x, B: &x}
	var out two
	if err := c.decode(c.encode(&in, nil), &out, false); err != nil {
		t.Fatal(err)
	}
	if *out.A != 5 || *out.B != 5 || out.A == out.B || out.A == &x {
		t.Fatalf("got %p %p (in %p)", out.A, out.B, &x)
	}
}

// resource is the shape of san_avtub's Resource.
type resource struct {
	ID        string
	Link      string
	EmbedLink *url.URL
	Tags      []string
	Title     string
	LocalPath string
}

func TestIndexPointerResource(t *testing.T) {
	base := tempBase(t)
	embed, err := url.Parse("https://user:p%40ss@cdn.example.com:8443/e/abc?x=1#frag")
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]*resource{
		1: {ID: "a1", Link: "https://avtub.example/1", EmbedLink: embed, Tags: []string{"hd", "new"}, Title: "One", LocalPath: "D:/x/a1.mp4"},
		2: {ID: "a2", Link: "https://avtub.example/2"},                                   // nil EmbedLink, nil Tags
		3: {ID: "a3", EmbedLink: &url.URL{Scheme: "https", Host: "h"}, Tags: []string{}}, // empty Tags
		4: nil,                                                                           // the value itself is a nil pointer
	}
	ix := mustOpen[int, *resource](t, base, DataFileSize(64<<10), withNoSync())
	for k, v := range want {
		if err := ix.Put(k, v); err != nil {
			t.Fatal(err)
		}
	}
	// Changing the caller's object after Put does not change what is stored.
	o := &resource{ID: "o", Tags: []string{"t"}}
	if err := ix.Put(6, o); err != nil {
		t.Fatal(err)
	}
	o.ID, o.Tags[0] = "changed", "changed"
	want[6] = &resource{ID: "o", Tags: []string{"t"}}
	check := func(when string) {
		t.Helper()
		for k, w := range want {
			got, ok, err := ix.Get(k)
			if err != nil || !ok {
				t.Fatalf("%s: Get %d: %v %v", when, k, ok, err)
			}
			if !reflect.DeepEqual(got, w) {
				t.Fatalf("%s: key %d: got %#v, want %#v", when, k, got, w)
			}
			if w != nil && got == w {
				t.Fatalf("%s: Get returned the caller's pointer", when)
			}
		}
		got, _, _ := ix.Get(1)
		if u := got.EmbedLink.User; u.Username() != "user" || func() string { p, _ := u.Password(); return p }() != "p@ss" {
			t.Fatalf("%s: user info %v", when, u)
		}
		if got.EmbedLink.String() != embed.String() {
			t.Fatalf("%s: url %s, want %s", when, got.EmbedLink, embed)
		}
		if got, _, _ := ix.Get(2); got.Tags != nil || got.EmbedLink != nil {
			t.Fatalf("%s: nil fields came back as %#v", when, got)
		}
		if got, _, _ := ix.Get(3); got.Tags == nil || len(got.Tags) != 0 {
			t.Fatalf("%s: empty Tags came back as %#v", when, got.Tags)
		}
		n := 0
		for k, v := range ix.All() {
			n++
			if !reflect.DeepEqual(v, want[k]) {
				t.Fatalf("%s: All %d: %#v", when, k, v)
			}
		}
		if n != len(want) {
			t.Fatalf("%s: All gave %d", when, n)
		}
		err := ix.View(1, func(v **resource) {
			if (*v).Title != "One" || (*v).EmbedLink.Host != "cdn.example.com:8443" {
				t.Fatalf("%s: View %#v", when, *v)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check("fresh")
	ix.Close()
	ix = mustOpen[int, *resource](t, base, DataFileSize(64<<10), withNoSync())
	check("reopened")
	// Garbage to compact (some of it compacted on the way, into new data
	// files): rewrite every key many times, then Compact.
	for i := range 300 {
		for k, v := range want {
			if v != nil {
				v.LocalPath = fmt.Sprintf("D:/x/%d-%d.mp4", k, i)
			}
			if err := ix.Put(k, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := ix.Compact(); err != nil {
		t.Fatal(err)
	}
	check("compacted")
	checkTree(t, ix.c)
	if err := ix.Update(5, func(v **resource) error {
		if *v != nil {
			t.Fatal("missing key should start nil")
		}
		*v = &resource{ID: "new", Tags: []string{"u"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	want[5] = &resource{ID: "new", Tags: []string{"u"}}
	ix.Close()
	ix = mustOpen[int, *resource](t, base, DataFileSize(64<<10), withNoSync())
	check("reopened after compaction")
	if err := ix.Rebuild(); err != nil {
		t.Fatal(err)
	}
	check("rebuilt")
	// Another struct shape is refused on open.
	ix.Close()
	type resourceV2 struct {
		ID        string
		Link      string
		EmbedLink *url.URL
		Tags      []int
		Title     string
		LocalPath string
	}
	if _, err := NewIndex[int, *resourceV2](base); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("changed slice item type: %v", err)
	}
	ix = mustOpen[int, *resource](t, base, DataFileSize(64<<10), withNoSync())
	check("reopened after the refused open")
	ix.Close()
}

func TestSliceValueTooLarge(t *testing.T) {
	ix := mustOpen[string, []byte](t, tempBase(t), ChunkSize(4<<10), DataFileSize(64<<10), withNoSync())
	defer ix.Close()
	if err := ix.Put("big", make([]byte, 63<<10)); err != nil {
		t.Fatalf("value just under the limit: %v", err)
	}
	if err := ix.Put("huge", make([]byte, 64<<10)); !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("value over the limit: %v", err)
	}
	type deep struct{ Items []*[]string }
	ix2 := mustOpen[string, deep](t, tempBase(t), ChunkSize(4<<10), DataFileSize(64<<10), withNoSync())
	defer ix2.Close()
	many := make([]*[]string, 0, 4000)
	for range 4000 {
		many = append(many, &[]string{"0123456789"})
	}
	if err := ix2.Put("huge", deep{Items: many}); !errors.Is(err, ErrValueTooLarge) {
		t.Fatalf("nested value over the limit: %v", err)
	}
	if v, ok, _ := ix.Get("big"); !ok || len(v) != 63<<10 {
		t.Fatal("big value lost")
	}
}

// Random values of a few shapes round-trip, in the codec and through an
// index with reopen.
type fuzzShape struct {
	A  int16
	S  string
	P  *fuzzInner
	L  []fuzzInner
	PL *[]*int64
	B  []byte
	G  [][]string
	R  [2]*uint8
}

type fuzzInner struct {
	X  float64
	T  []string
	Q  **string
	OK bool
}

func randStrings(r *rand.Rand) []string {
	switch r.IntN(4) {
	case 0:
		return nil
	case 1:
		return []string{}
	}
	out := make([]string, r.IntN(5)+1)
	for i := range out {
		out[i] = strings.Repeat(string(rune('a'+r.IntN(26))), r.IntN(6))
	}
	return out
}

func randInner(r *rand.Rand) fuzzInner {
	in := fuzzInner{X: r.Float64(), T: randStrings(r), OK: r.IntN(2) == 0}
	switch r.IntN(3) {
	case 1:
		in.Q = new(*string)
	case 2:
		s := fmt.Sprint(r.Int())
		p := &s
		in.Q = &p
	}
	return in
}

func randShape(r *rand.Rand) fuzzShape {
	v := fuzzShape{A: int16(r.Int()), S: fmt.Sprint(r.Int())}
	if r.IntN(2) == 0 {
		in := randInner(r)
		v.P = &in
	}
	if n := r.IntN(4) - 1; n >= 0 {
		v.L = make([]fuzzInner, n)
		for i := range v.L {
			v.L[i] = randInner(r)
		}
	}
	if r.IntN(2) == 0 {
		l := []*int64{}
		for range r.IntN(4) {
			if r.IntN(3) == 0 {
				l = append(l, nil)
			} else {
				l = append(l, ptr(r.Int64()))
			}
		}
		v.PL = &l
	}
	if n := r.IntN(40) - 1; n >= 0 {
		v.B = make([]byte, n)
		for i := range v.B {
			v.B[i] = byte(r.Int())
		}
	}
	if r.IntN(2) == 0 {
		v.G = [][]string{randStrings(r), randStrings(r)}
	}
	if r.IntN(2) == 0 {
		v.R[1] = ptr(uint8(r.Int()))
	}
	return v
}

func TestPointerSliceRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		roundTrip(t, fmt.Sprint("shape ", i), randShape(r))
		roundTrip(t, fmt.Sprint("strings ", i), randStrings(r))
		in := randInner(r)
		roundTrip(t, fmt.Sprint("inner ", i), &in)
	}
	base := tempBase(t)
	ix := mustOpen[int, fuzzShape](t, base, withNoSync())
	want := map[int]fuzzShape{}
	for i := range 300 {
		v := randShape(r)
		want[i] = v
		ix.Put(i, v)
	}
	ix.Close()
	ix = mustOpen[int, fuzzShape](t, base, withNoSync())
	defer ix.Close()
	for k, v := range ix.All() {
		if !reflect.DeepEqual(v, want[k]) {
			t.Fatalf("key %d: got %#v, want %#v", k, v, want[k])
		}
	}
	for k, v := range ix.ScanView(7) {
		if !reflect.DeepEqual(*v, want[k]) {
			t.Fatalf("ScanView %d", k)
		}
	}
}
