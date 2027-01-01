// Copied from golang/packages/san_btree/value.go (san_migration does not import
// san_btree: its helpers are unexported). Keep the two in step.

package san_migration

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"reflect"
	"strings"
	"unsafe"
)

// Value layouts, kept in the meta.
const (
	layoutRaw    = 1 // V has no strings, pointers or slices: its exact memory bytes
	layoutTagged = 2 // V has some: every field [type][value]
)

// tagRaw is the type byte of a field (a struct or array) that holds no
// strings, pointers or slices: it is stored as one block of its memory
// bytes. The other type bytes are the field's reflect.Kind.
const tagRaw = 200

// Type bytes of the variable-size fields.
const (
	tagPointer = byte(reflect.Pointer) // [22][0] nil, or [22][1][pointee's fields]
	tagSlice   = byte(reflect.Slice)   // [23][length uint32, sliceNil = nil][items]
	tagString  = byte(reflect.String)  // [24][length uint32][bytes]
)

// sliceNil is the stored length of a nil slice (an empty one is 0).
const sliceNil = ^uint32(0)

// field is one item of the tagged layout: a number, bool, string, pointer
// or slice at off in its parent, or a block of memory bytes (tagRaw) of
// size bytes.
type field struct {
	tag  byte
	off  uintptr
	size uintptr
	elem *elemCodec // pointers and slices: what they point at
}

// elemCodec stores what a pointer points at, or one item of a slice.
type elemCodec struct {
	typ    reflect.Type
	slice  reflect.Type // the slice type, for a slice's items
	size   uintptr
	raw    bool    // no strings, pointers or slices: a slice of them is one block
	fields []field // offsets from the item's start
}

// sliceHeader is a slice's memory layout.
type sliceHeader struct {
	data     unsafe.Pointer
	len, cap int
}

// valueCodec stores a V in a record and reads it back.
type valueCodec[V any] struct {
	layout byte
	size   uintptr // unsafe.Sizeof(V)
	hash   uint64  // of V's description: kinds, sizes, offsets, field names
	fields []field // tagged layout only
}

// newValueCodec checks V by reflection and picks its layout (the user
// chose "C": raw without strings, tagged with them). Interfaces, maps,
// channels and funcs are refused (the user, 2026-11-12: "We don't use
// interfaces, pointers and map, and slices"); pointers and slices are
// allowed since (the user, 2026-11-29: "can we allow pointer ?", "and can
// it support slice ?") and take the tagged layout like strings.
func newValueCodec[V any]() (*valueCodec[V], error) {
	t := reflect.TypeFor[V]()
	desc, tagged, err := describeValue(t)
	if err != nil {
		return nil, err
	}
	h := fnv.New64a()
	h.Write([]byte(desc))
	c := &valueCodec[V]{layout: layoutRaw, size: t.Size(), hash: h.Sum64()}
	if tagged {
		c.layout = layoutTagged
		c.fields = flatten(t, 0, nil)
	}
	return c, nil
}

// describeValue returns t's description (hashed into the meta) and
// whether t needs the tagged layout.
func describeValue(t reflect.Type) (string, bool, error) {
	var b strings.Builder
	tagged, err := describe(t, &b, t.String(), nil)
	return b.String(), tagged, err
}

// describe writes a description of t (no type names, so renaming a type
// keeps the files; field names, kinds, sizes and offsets do count) and
// reports whether t holds a string, pointer or slice. path names the place
// for errors; open lists the structs and pointer and slice targets being
// described, so a type that contains itself is refused, not described
// forever.
//
// The text for numbers, bools, strings, arrays and structs is what it was
// before pointers and slices were allowed: files made with those types keep
// their hash and still open (value_compat_test.go pins it).
func describe(t reflect.Type, b *strings.Builder, path string, open []reflect.Type) (bool, error) {
	switch t.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		fmt.Fprintf(b, "%s:%d;", t.Kind(), t.Size())
		return false, nil
	case reflect.String:
		b.WriteString("string;")
		return true, nil
	case reflect.Array:
		fmt.Fprintf(b, "[%d]", t.Len())
		return describe(t.Elem(), b, path+"[]", open)
	case reflect.Struct:
		fmt.Fprintf(b, "struct:%d{", t.Size())
		open = append(open, t)
		has := false
		for i := range t.NumField() {
			f := t.Field(i)
			fmt.Fprintf(b, "%s@%d:", f.Name, f.Offset)
			s, err := describe(f.Type, b, path+"."+f.Name, open)
			if err != nil {
				return false, err
			}
			has = has || s
		}
		b.WriteString("}")
		return has, nil
	case reflect.Pointer, reflect.Slice:
		e := t.Elem()
		for _, o := range open {
			if o == e {
				return false, fmt.Errorf("%w: %s (%s) leads back to %s: a type that contains itself through pointers or slices (a linked list, a parent link) is not allowed",
					ErrBadValueType, path, t, e)
			}
		}
		open = append(open, e)
		if t.Kind() == reflect.Pointer {
			b.WriteString("ptr{")
		} else {
			b.WriteString("slice{")
			path += "[]"
		}
		if _, err := describe(e, b, path, open); err != nil {
			return false, err
		}
		b.WriteString("}")
		return true, nil
	}
	return false, fmt.Errorf("%w: %s is a %s (only numbers, bools, strings, arrays, structs, pointers and slices of them)",
		ErrBadValueType, path, t.Kind())
}

// variable reports whether t holds a string, pointer or slice anywhere,
// so it is not stored as plain memory bytes.
func variable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Pointer, reflect.Slice:
		return true
	case reflect.Array:
		return t.Len() > 0 && variable(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if variable(t.Field(i).Type) {
				return true
			}
		}
	}
	return false
}

// flatten lists the tagged-layout fields of t, at base in its parent, in
// struct order. A struct or array without strings, pointers or slices is
// one tagRaw block.
func flatten(t reflect.Type, base uintptr, out []field) []field {
	switch {
	case t.Kind() == reflect.Struct && variable(t):
		for i := range t.NumField() {
			f := t.Field(i)
			out = flatten(f.Type, base+f.Offset, out)
		}
	case t.Kind() == reflect.Array && variable(t):
		for i := range t.Len() {
			out = flatten(t.Elem(), base+uintptr(i)*t.Elem().Size(), out)
		}
	case t.Kind() == reflect.Struct || t.Kind() == reflect.Array:
		if t.Size() > 0 {
			out = append(out, field{tag: tagRaw, off: base, size: t.Size()})
		}
	case t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice:
		e := t.Elem()
		ec := &elemCodec{typ: e, size: e.Size(), raw: !variable(e), fields: flatten(e, 0, nil)}
		if t.Kind() == reflect.Slice {
			ec.slice = t
		}
		out = append(out, field{tag: byte(t.Kind()), off: base, size: t.Size(), elem: ec})
	default:
		out = append(out, field{tag: byte(t.Kind()), off: base, size: t.Size()})
	}
	return out
}

// encode appends v's stored bytes to buf.
func (c *valueCodec[V]) encode(v *V, buf []byte) []byte {
	p := unsafe.Pointer(v)
	if c.layout == layoutRaw {
		return append(buf, unsafe.Slice((*byte)(p), c.size)...)
	}
	return encodeFields(c.fields, p, buf)
}

// encodeFields appends the fields fs of the item at p to buf.
func encodeFields(fs []field, p unsafe.Pointer, buf []byte) []byte {
	for i := range fs {
		f := &fs[i]
		at := unsafe.Add(p, f.off)
		buf = append(buf, f.tag)
		switch f.tag {
		case tagString:
			s := *(*string)(at)
			buf = binary.LittleEndian.AppendUint32(buf, uint32(len(s)))
			buf = append(buf, s...)
		case tagPointer:
			q := *(*unsafe.Pointer)(at)
			if q == nil {
				buf = append(buf, 0)
				continue
			}
			buf = append(buf, 1)
			buf = encodeFields(f.elem.fields, q, buf)
		case tagSlice:
			h := (*sliceHeader)(at)
			if h.data == nil {
				buf = binary.LittleEndian.AppendUint32(buf, sliceNil)
				continue
			}
			buf = binary.LittleEndian.AppendUint32(buf, uint32(h.len))
			e := f.elem
			if e.raw { // []byte and other plain items: one copy
				buf = append(buf, unsafe.Slice((*byte)(h.data), uintptr(h.len)*e.size)...)
				continue
			}
			for j := range h.len {
				buf = encodeFields(e.fields, unsafe.Add(h.data, uintptr(j)*e.size), buf)
			}
		case tagRaw:
			buf = binary.LittleEndian.AppendUint32(buf, uint32(f.size))
			buf = append(buf, unsafe.Slice((*byte)(at), f.size)...)
		default:
			buf = append(buf, unsafe.Slice((*byte)(at), f.size)...)
		}
	}
	return buf
}

// encodedLen is the length encode will add, so a value too big for a data
// file is refused before anything is built.
func (c *valueCodec[V]) encodedLen(v *V) int {
	if c.layout == layoutRaw {
		return int(c.size)
	}
	return encodedLen(c.fields, unsafe.Pointer(v))
}

func encodedLen(fs []field, p unsafe.Pointer) int {
	n := 0
	for i := range fs {
		f := &fs[i]
		at := unsafe.Add(p, f.off)
		n++
		switch f.tag {
		case tagString:
			n += 4 + len(*(*string)(at))
		case tagPointer:
			n++
			if q := *(*unsafe.Pointer)(at); q != nil {
				n += encodedLen(f.elem.fields, q)
			}
		case tagSlice:
			n += 4
			h := (*sliceHeader)(at)
			if f.elem.raw {
				n += h.len * int(f.elem.size)
				continue
			}
			for j := range h.len {
				n += encodedLen(f.elem.fields, unsafe.Add(h.data, uintptr(j)*f.elem.size))
			}
		case tagRaw:
			n += 4 + int(f.size)
		default:
			n += int(f.size)
		}
	}
	return n
}

// decode fills v from stored bytes b. With view set, strings point into b
// (unsafe.String) instead of being copied. What pointers and slices point
// at is always new memory (a []byte is copied too); only the strings in it
// follow view.
func (c *valueCodec[V]) decode(b []byte, v *V, view bool) error { return c.decodeTo(b, v, view, nil) }

// decodeTo is decode; without view and with an arena, the strings are
// copied into the arena (see arenaString) rather than one allocation each.
func (c *valueCodec[V]) decodeTo(b []byte, v *V, view bool, arena *[]byte) error {
	p := unsafe.Pointer(v)
	if c.layout == layoutRaw {
		if uintptr(len(b)) < c.size {
			return fmt.Errorf("%w: value is %d bytes, want %d", ErrCorrupt, len(b), c.size)
		}
		copy(unsafe.Slice((*byte)(p), c.size), b)
		return nil
	}
	_, err := decodeFields(c.fields, b, p, view, arena)
	return err
}

// decodeFields fills the fields fs of the item at p from b and returns
// the rest of b.
func decodeFields(fs []field, b []byte, p unsafe.Pointer, view bool, arena *[]byte) ([]byte, error) {
	for i := range fs {
		f := &fs[i]
		if len(b) < 1 || b[0] != f.tag {
			got := -1
			if len(b) > 0 {
				got = int(b[0])
			}
			return nil, fmt.Errorf("%w: field at offset %d has type byte %d, want %d", ErrCorrupt, f.off, got, f.tag)
		}
		b = b[1:]
		at := unsafe.Add(p, f.off)
		switch f.tag {
		case tagString:
			if len(b) < 4 {
				return nil, fmt.Errorf("%w: string length cut short", ErrCorrupt)
			}
			n := binary.LittleEndian.Uint32(b)
			b = b[4:]
			if uint64(len(b)) < uint64(n) {
				return nil, fmt.Errorf("%w: string of %d bytes cut short", ErrCorrupt, n)
			}
			s := b[:n]
			if view {
				*(*string)(at) = unsafe.String(unsafe.SliceData(s), len(s))
			} else if arena != nil {
				*(*string)(at) = arenaString(arena, s)
			} else {
				*(*string)(at) = string(s)
			}
			b = b[n:]
			continue
		case tagPointer:
			if len(b) < 1 || b[0] > 1 {
				return nil, fmt.Errorf("%w: pointer flag missing or not 0/1", ErrCorrupt)
			}
			isNil := b[0] == 0
			b = b[1:]
			if isNil {
				*(*unsafe.Pointer)(at) = nil
				continue
			}
			q := reflect.New(f.elem.typ).UnsafePointer()
			var err error
			if b, err = decodeFields(f.elem.fields, b, q, view, arena); err != nil {
				return nil, err
			}
			*(*unsafe.Pointer)(at) = q
			continue
		case tagSlice:
			var err error
			if b, err = decodeSlice(f.elem, b, at, view, arena); err != nil {
				return nil, err
			}
			continue
		case tagRaw:
			if len(b) < 4 || binary.LittleEndian.Uint32(b) != uint32(f.size) {
				return nil, fmt.Errorf("%w: block size does not match", ErrCorrupt)
			}
			b = b[4:]
		}
		if uintptr(len(b)) < f.size {
			return nil, fmt.Errorf("%w: field cut short", ErrCorrupt)
		}
		copy(unsafe.Slice((*byte)(at), f.size), b[:f.size])
		b = b[f.size:]
	}
	return b, nil
}

// decodeSlice fills the slice at `at` (its type byte already read) from b
// and returns the rest of b. The items are a new array.
func decodeSlice(e *elemCodec, b []byte, at unsafe.Pointer, view bool, arena *[]byte) ([]byte, error) {
	if len(b) < 4 {
		return nil, fmt.Errorf("%w: slice length cut short", ErrCorrupt)
	}
	n := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if n == sliceNil {
		*(*sliceHeader)(at) = sliceHeader{}
		return b, nil
	}
	// Every item of a slice that is not raw takes at least its type byte,
	// so a damaged length can't make a huge allocation.
	need := uint64(n)
	if e.raw {
		need = uint64(n) * uint64(e.size)
	}
	if uint64(len(b)) < need {
		return nil, fmt.Errorf("%w: slice of %d items cut short", ErrCorrupt, n)
	}
	q := reflect.MakeSlice(e.slice, int(n), int(n)).UnsafePointer() // never nil, even for 0 items
	if e.raw {
		copy(unsafe.Slice((*byte)(q), uintptr(need)), b)
		b = b[need:]
	} else {
		for j := range int(n) {
			var err error
			if b, err = decodeFields(e.fields, b, unsafe.Add(q, uintptr(j)*e.size), view, arena); err != nil {
				return nil, err
			}
		}
	}
	*(*sliceHeader)(at) = sliceHeader{data: q, len: int(n), cap: int(n)}
	return b, nil
}

// rawView returns a *V pointing straight at b (raw layout only). b starts
// 8-byte aligned in the mapping, which is enough for any V.
func (c *valueCodec[V]) rawView(b []byte) (*V, error) {
	if uintptr(len(b)) < c.size {
		return nil, fmt.Errorf("%w: value is %d bytes, want %d", ErrCorrupt, len(b), c.size)
	}
	if c.size == 0 {
		return new(V), nil
	}
	return (*V)(unsafe.Pointer(unsafe.SliceData(b))), nil
}

// arenaSize is the block size of a decode arena (copied with arenaString
// from golang/packages/san_btree/key.go).
const arenaSize = 4 << 10

// arenaString copies b into the arena and returns a string over the copy,
// so many short strings share one allocation.
func arenaString(arena *[]byte, b []byte) string {
	if len(b) == 0 {
		return ""
	}
	a := *arena
	if cap(a)-len(a) < len(b) {
		a = make([]byte, 0, max(arenaSize, len(b)))
	}
	n := len(a)
	a = append(a, b...)
	*arena = a
	return unsafe.String(&a[n], len(b))
}
