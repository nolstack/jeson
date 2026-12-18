package jeson

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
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
)

// node describes how to decode one Go type. Nodes are immutable once published.
type node struct {
	kind     kind
	size     uint8
	elem     *node
	rtype    reflect.Type
	elemSize uintptr
	empty    unsafe.Pointer
	arrays   [11]reflect.Type // backing array types for capacities 1<<k
	fields   []field
	byFold   map[string]int

	// Learned from previous inputs; advisory only.
	shapes   atomic.Pointer[[]*shape]
	relearns atomic.Int32
	hint     atomic.Int32
}

const maxShapes = 4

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
	case old == nil && len(list) < maxShapes:
		list = append(list, fresh)
	default:
		return
	}
	n.shapes.Store(&list)
}

// shape is the exact byte layout of an object seen earlier: the bytes between
// consecutive values, and which field each value belongs to.
type shape struct {
	entries []shapeEntry
	tail    string
}

type shapeEntry struct {
	pre   string
	field int32 // -1 skips the value
}

type field struct {
	key    string // quoted name, compared directly against the input
	offset uintptr
	node   *node
}

var (
	planMu sync.Mutex
	plans  atomic.Pointer[map[unsafe.Pointer]*node]

	unmarshalerType     = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// lookup returns the decode plan for the pointer type behind typ, or nil when
// the type must be handled by encoding/json.
func lookup(typ unsafe.Pointer, v any) *node {
	if m := plans.Load(); m != nil {
		if n, ok := (*m)[typ]; ok {
			return n
		}
	}
	return publish(typ, v)
}

func publish(typ unsafe.Pointer, v any) *node {
	var root *node
	if t := reflect.TypeOf(v); t != nil && t.Kind() == reflect.Pointer {
		if n, ok := compile(t.Elem(), map[reflect.Type]*node{}); ok {
			root = n
		}
	}

	planMu.Lock()
	defer planMu.Unlock()
	next := map[unsafe.Pointer]*node{}
	if old := plans.Load(); old != nil {
		maps.Copy(next, *old)
	}
	next[typ] = root
	plans.Store(&next)
	return root
}

func compile(t reflect.Type, seen map[reflect.Type]*node) (*node, bool) {
	if n, ok := seen[t]; ok {
		return n, true
	}
	pt := reflect.PointerTo(t)
	if pt.Implements(unmarshalerType) || pt.Implements(textUnmarshalerType) {
		return nil, false
	}

	n := &node{}
	seen[t] = n
	switch t.Kind() {
	case reflect.String:
		n.kind = kString
	case reflect.Bool:
		n.kind = kBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n.kind, n.size = kInt, uint8(t.Size())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n.kind, n.size = kUint, uint8(t.Size())
	case reflect.Float64:
		n.kind = kFloat64
	case reflect.Float32:
		n.kind = kFloat32
	case reflect.Pointer:
		elem, ok := compile(t.Elem(), seen)
		if !ok {
			return nil, false
		}
		n.kind, n.elem, n.rtype = kPtr, elem, t.Elem()
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil, false
		}
		elem, ok := compile(t.Elem(), seen)
		if !ok {
			return nil, false
		}
		n.kind, n.elem, n.rtype = kSlice, elem, t
		n.elemSize = t.Elem().Size()
		n.empty = reflect.MakeSlice(t, 0, 0).UnsafePointer()
		for k := range n.arrays {
			n.arrays[k] = reflect.ArrayOf(1<<k, t.Elem())
		}
	case reflect.Struct:
		if !compileStruct(t, n, seen) {
			return nil, false
		}
	default:
		return nil, false
	}
	return n, true
}

func compileStruct(t reflect.Type, n *node, seen map[reflect.Type]*node) bool {
	n.kind = kStruct
	n.byFold = map[string]int{}
	for i := range t.NumField() {
		sf := t.Field(i)
		if sf.Anonymous {
			return false
		}
		if !sf.IsExported() {
			continue
		}
		name := sf.Name
		if tag, ok := sf.Tag.Lookup("json"); ok {
			tagName, opts, _ := strings.Cut(tag, ",")
			if tagName == "-" && opts == "" {
				continue
			}
			if strings.Contains(opts, "string") {
				return false
			}
			if tagName != "" {
				name = tagName
			}
		}
		if strings.ContainsAny(name, `"\`) || !isASCII(name) {
			return false
		}
		fn, ok := compile(sf.Type, seen)
		if !ok {
			return false
		}
		folded := strings.ToLower(name)
		if _, dup := n.byFold[folded]; dup {
			return false
		}
		n.byFold[folded] = len(n.fields)
		n.fields = append(n.fields, field{key: `"` + name + `"`, offset: sf.Offset, node: fn})
	}
	return true
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
