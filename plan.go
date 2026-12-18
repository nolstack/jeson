package jeson

import (
	"encoding"
	"encoding/binary"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"
)

type kind uint8

const (
	kString kind = iota + 1
	kBool
	kInt
	kUint
	kFloat64
	kFloat32
	kPtr
	kSlice
	kStruct
	kArray
	kBytes
	kMap
	kMapStrAny
	kMapStrStr
	kMapTyped
	kAny
	kIface
	kNumber
	kRaw
	kUnmarshaler
	kTextUnmarshaler
	kQuoted
	kUnsupported
)

type keyKind uint8

const (
	keyString keyKind = iota + 1
	keyInt
	keyUint
	keyText
)

// node describes how to decode one Go type. Everything except the learned
// state at the bottom is immutable once published.
type node struct {
	kind     kind
	size     uint8
	keyKind  keyKind
	elem     *node
	rtype    reflect.Type
	elemSize uintptr
	length   int
	empty    unsafe.Pointer
	arrays   [11]reflect.Type // backing array types for capacities 1<<k
	blocks   [5]reflect.Type  // for pointers: arrays of 1<<k pointed-to values
	fields   []field
	byExact  map[string]int
	byFold   map[string]int

	// Learned from previous inputs; advisory only.
	shapes   atomic.Pointer[[]*shape]
	relearns atomic.Int32
	hot      atomic.Int32 // index of the shape that matched last
	hint     atomic.Int32
}

type field struct {
	key    string // quoted name, compared directly against the input
	offset uintptr
	hops   []hop
	node   *node
}

// addr resolves the field inside the struct at p, allocating embedded pointers
// on the way. It reports false when one of them cannot be allocated.
func (f *field) addr(p unsafe.Pointer) (unsafe.Pointer, bool) {
	for i := range f.hops {
		h := &f.hops[i]
		pp := (*unsafe.Pointer)(unsafe.Add(p, h.offset))
		if *pp == nil {
			if h.fixed {
				return nil, false
			}
			*pp = reflect.New(h.elem).UnsafePointer()
		}
		p = *pp
	}
	return unsafe.Add(p, f.offset), true
}

// shape is the exact byte layout of an object seen earlier: the bytes between
// consecutive values, and which field each value belongs to.
type shape struct {
	entries   []shapeEntry
	tail      string
	plainTail bool // tail is just "}"
}

type shapeEntry struct {
	pre   string
	field int32 // -1 skips the value

	// For pre of at most 16 bytes: its bytes as two little-endian words and
	// the masks selecting them, so a match is two compares instead of a
	// call. short is false for longer ones.
	short            bool
	lo, hi, mlo, mhi uint64
}

func newShapeEntry(pre string, field int) shapeEntry {
	e := shapeEntry{pre: pre, field: int32(field)}
	if n := len(pre); n <= 16 {
		var buf [16]byte
		copy(buf[:], pre)
		e.short = true
		e.lo, e.hi = binary.LittleEndian.Uint64(buf[:8]), binary.LittleEndian.Uint64(buf[8:])
		e.mlo, e.mhi = byteMask(min(n, 8)), byteMask(max(n-8, 0))
	}
	return e
}

// byteMask covers the low n bytes of a word.
func byteMask(n int) uint64 {
	if n >= 8 {
		return ^uint64(0)
	}
	return 1<<(8*n) - 1
}

const maxShapes = 8

// blockBytes caps the size of one block of pointed-to values.
const blockBytes = 2048

// same reports whether two layouts expect the same bytes around their values.
func (sh *shape) same(other *shape) bool {
	if len(sh.entries) != len(other.entries) || sh.tail != other.tail {
		return false
	}
	for i := range sh.entries {
		if sh.entries[i].pre != other.entries[i].pre {
			return false
		}
	}
	return true
}

// remember publishes fresh. It replaces old when fresh covers more keys, or is
// added as another layout when old is nil.
func (n *node) remember(old, fresh *shape) {
	planMu.Lock()
	defer planMu.Unlock()
	var list []*shape
	if cur := n.shapes.Load(); cur != nil {
		list = slices.Clone(*cur)
	}
	switch i := slices.Index(list, old); {
	case old != nil && i >= 0:
		if len(fresh.entries) <= len(old.entries) {
			return
		}
		list[i] = fresh
	case old != nil:
		return
	case slices.ContainsFunc(list, fresh.same):
		return
	case len(list) < maxShapes:
		list = append(list, fresh)
	default:
		// Full: rotate through the slots so stale layouts get replaced.
		list[int(n.relearns.Load()>>5)%len(list)] = fresh
	}
	n.shapes.Store(&list)
}

var (
	planMu sync.Mutex
	plans  atomic.Pointer[map[unsafe.Pointer]*node]

	unmarshalerType     = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	rawMessageType      = reflect.TypeFor[json.RawMessage]()
	numberType          = reflect.TypeFor[json.Number]()
	mapStrAnyType       = reflect.TypeFor[map[string]any]()
	mapStrStrType       = reflect.TypeFor[map[string]string]()
)

// lookup returns the decode plan for the pointer type behind typ, or nil when
// v is not a pointer.
func lookup(typ unsafe.Pointer, v any) *node {
	if n, ok := recent.get(typ); ok {
		return n
	}
	n := lookupSlow(typ, v)
	recent.put(typ, n)
	return n
}

var recent typeCache[node]

func lookupSlow(typ unsafe.Pointer, v any) *node {
	if m := plans.Load(); m != nil {
		if n, ok := (*m)[typ]; ok {
			return n
		}
	}
	return publish(typ, v)
}

func publish(typ unsafe.Pointer, v any) *node {
	planMu.Lock()
	defer planMu.Unlock()
	next := map[unsafe.Pointer]*node{}
	if old := plans.Load(); old != nil {
		if n, ok := (*old)[typ]; ok {
			return n
		}
		maps.Copy(next, *old)
	}
	var root *node
	if t := reflect.TypeOf(v); t != nil && t.Kind() == reflect.Pointer {
		root = compile(t.Elem(), compiled)
	}
	next[typ] = root
	plans.Store(&next)
	return root
}

// compiled holds one node per type so that every use of a type shares its
// learned state. Guarded by planMu.
var compiled = map[reflect.Type]*node{}

func compile(t reflect.Type, seen map[reflect.Type]*node) *node {
	if n, ok := seen[t]; ok {
		return n
	}
	n := &node{rtype: t}
	seen[t] = n

	if t.Kind() != reflect.Pointer && t.Kind() != reflect.Interface {
		switch pt := reflect.PointerTo(t); {
		case t == rawMessageType:
			n.kind = kRaw
			return n
		case t == numberType:
			n.kind = kNumber
			return n
		case pt.Implements(unmarshalerType):
			n.kind = kUnmarshaler
			return n
		case pt.Implements(textUnmarshalerType):
			n.kind = kTextUnmarshaler
			return n
		}
	}

	switch t.Kind() {
	case reflect.String:
		n.kind = kString
	case reflect.Bool:
		n.kind = kBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n.kind, n.size = kInt, uint8(t.Size())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n.kind, n.size = kUint, uint8(t.Size())
	case reflect.Float64:
		n.kind = kFloat64
	case reflect.Float32:
		n.kind = kFloat32
	case reflect.Pointer:
		n.kind, n.rtype = kPtr, t.Elem()
		n.elem = compile(t.Elem(), seen)
		n.elemSize = t.Elem().Size()
		// Array types of 1, 2, 4, 8 and 16 values for block allocation, as
		// far as a block stays within blockBytes.
		for k := range n.blocks {
			if n.elemSize == 0 || n.elemSize<<k > blockBytes {
				break
			}
			n.blocks[k] = reflect.ArrayOf(1<<k, t.Elem())
		}
	case reflect.Slice:
		n.kind = kSlice
		if t.Elem().Kind() == reflect.Uint8 {
			n.kind = kBytes
		}
		n.elem = compile(t.Elem(), seen)
		n.elemSize = t.Elem().Size()
		n.empty = reflect.MakeSlice(t, 0, 0).UnsafePointer()
		for k := range n.arrays {
			n.arrays[k] = reflect.ArrayOf(1<<k, t.Elem())
		}
	case reflect.Array:
		n.kind, n.length = kArray, t.Len()
		n.elem = compile(t.Elem(), seen)
		n.elemSize = t.Elem().Size()
	case reflect.Map:
		compileMap(t, n, seen)
	case reflect.Interface:
		n.kind = kIface
		if t.NumMethod() == 0 {
			n.kind = kAny
		}
	case reflect.Struct:
		compileStruct(t, n, seen)
	default:
		n.kind = kUnsupported
	}
	return n
}

func compileMap(t reflect.Type, n *node, seen map[reflect.Type]*node) {
	kt := t.Key()
	switch {
	case reflect.PointerTo(kt).Implements(textUnmarshalerType):
		n.keyKind = keyText
	case kt.Kind() == reflect.String:
		n.keyKind = keyString
	case kt.Kind() >= reflect.Int && kt.Kind() <= reflect.Int64:
		n.keyKind = keyInt
	case kt.Kind() >= reflect.Uint && kt.Kind() <= reflect.Uintptr:
		n.keyKind = keyUint
	default:
		n.kind = kUnsupported
		return
	}
	n.kind = kMap
	n.elem = compile(t.Elem(), seen)
	// The typed fast paths cast the map pointer, which needs the exact type.
	switch t {
	case mapStrAnyType:
		n.kind = kMapStrAny
	case mapStrStrType:
		n.kind = kMapStrStr
	default:
		if id, ok := typedMaps[t]; ok {
			n.kind, n.size = kMapTyped, id
		}
	}
}

func compileStruct(t reflect.Type, n *node, seen map[reflect.Type]*node) {
	n.kind = kStruct
	n.byExact = map[string]int{}
	n.byFold = map[string]int{}
	for _, c := range structFields(t) {
		fn := compile(c.typ, seen)
		if c.quoted {
			fn = &node{kind: kQuoted, elem: fn, rtype: c.typ}
		}
		idx := len(n.fields)
		n.byExact[c.name] = idx
		if folded := string(foldKey(nil, c.name)); !hasKey(n.byFold, folded) {
			n.byFold[folded] = idx
		}
		n.fields = append(n.fields, field{key: `"` + c.name + `"`, offset: c.offset, hops: c.hops, node: fn})
	}
}

func hasKey(m map[string]int, k string) bool {
	_, ok := m[k]
	return ok
}
