package jeson

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"sync"
	"sync/atomic"
	"unsafe"
)

type ekind uint8

const (
	eBool ekind = iota + 1
	eInt
	eUint
	eFloat32
	eFloat64
	eString
	eNumber
	eBytes
	eSlice
	eArray
	eMap
	eMapStrAny
	eMapStrStr
	eMapWords
	eStruct
	ePtr
	eAny
	eIface
	eRaw
	eTime
	eUnsupported

	// ePtrStruct is only a field shortcut: a pointer to a struct that has
	// no marshaling methods.
	ePtrStruct
)

// enode describes how to encode one Go type.
type enode struct {
	kind  ekind
	size  uint8
	rtype reflect.Type

	// direct: a value of this type sits in an interface's data word itself
	// rather than behind it.
	direct bool

	// Which marshaling methods apply. The addr variants need an addressable
	// value; see encoder.viaMethod for the order they are tried in.
	methods                    bool
	addrM, valM, addrTM, valTM bool

	// plainPtr: a pointer to a struct, neither with marshaling methods.
	plainPtr bool

	// flat: a struct whose fields are all strings, integers or booleans
	// with short keys and no options, which encoder.flatStruct writes.
	flat bool

	elem     *enode
	elemSize uintptr
	length   int
	keyKind  keyKind
	fields   []efield
	hot      []hotField // parallel to fields

	// wideKeys holds, per field, a plain and an HTML-escaped key too long
	// for hotField; nil if no field has one.
	wideKeys [2][][32]byte

	// For maps encoded through reflect: slice types to copy entries into,
	// the key size, and a pool of that working space.
	keySlice, valSlice reflect.Type
	keySize            uintptr
	maps               sync.Pool
}

type efield struct {
	key       string // ,"name": as it appears in the output
	keyHTML   string // the same with <, > and & escaped
	offset    uintptr
	hops      []hop
	node      *enode
	ftype     reflect.Type
	quoted    bool
	omitEmpty bool
	isZero    func(reflect.Value) bool
}

// hotField is what the struct loop reads for every field, kept small so a
// whole struct's worth stays close together in memory.
type hotField struct {
	// key holds the plain and the HTML-escaped key when both fit in 16
	// bytes; klen is their length, or zero when the full field is needed.
	key    [2][16]byte
	klen   [2]uint8
	wide   [2]uint8 // lengths of a key of 17 to 32 bytes, kept in enode.wideKeys
	fast   ekind    // kind written inline by the loop, or zero
	size   uint8    // integer size for fast integer kinds
	slow   bool     // embedded pointers, omitempty or omitzero apply
	offset uint32   // field offset, valid when no embedded pointer is involved
}

var (
	eplans    atomic.Pointer[map[unsafe.Pointer]*enode]
	ecompiled = map[reflect.Type]*enode{} // guarded by planMu

	marshalerType     = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
	zeroerType        = reflect.TypeFor[interface{ IsZero() bool }]()
)

// elookup returns the encode plan for the dynamic type of v, which must not be
// a nil interface. typ is that type's descriptor pointer.
func elookup(typ unsafe.Pointer, v any) *enode {
	if n, ok := erecent.get(typ); ok {
		return n
	}
	n := elookupSlow(typ, v)
	erecent.put(typ, n)
	return n
}

var erecent typeCache[enode]

func elookupSlow(typ unsafe.Pointer, v any) *enode {
	if m := eplans.Load(); m != nil {
		if n, ok := (*m)[typ]; ok {
			return n
		}
	}
	planMu.Lock()
	defer planMu.Unlock()
	next := map[unsafe.Pointer]*enode{}
	if old := eplans.Load(); old != nil {
		maps.Copy(next, *old)
	}
	n := ecompile(reflect.TypeOf(v))
	next[typ] = n
	eplans.Store(&next)
	return n
}

func ecompile(t reflect.Type) *enode {
	if n, ok := ecompiled[t]; ok {
		return n
	}
	n := &enode{rtype: t, direct: isDirect(t)}
	ecompiled[t] = n

	if t == rawMessageType {
		// Its MarshalJSON returns the bytes as they are; skip the call.
		n.kind = eRaw
		return n
	}
	if t == timeType {
		// Written straight into the output; see appendTime.
		n.kind = eTime
		return n
	}
	if t.Kind() != reflect.Interface {
		pt := reflect.PointerTo(t)
		notPtr := t.Kind() != reflect.Pointer
		n.addrM = notPtr && pt.Implements(marshalerType)
		n.valM = t.Implements(marshalerType)
		n.addrTM = notPtr && pt.Implements(textMarshalerType)
		n.valTM = t.Implements(textMarshalerType)
		n.methods = n.addrM || n.valM || n.addrTM || n.valTM
	}

	switch t.Kind() {
	case reflect.Bool:
		n.kind = eBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n.kind, n.size = eInt, uint8(t.Size())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n.kind, n.size = eUint, uint8(t.Size())
	case reflect.Float32:
		n.kind = eFloat32
	case reflect.Float64:
		n.kind = eFloat64
	case reflect.String:
		n.kind = eString
		if t == numberType {
			n.kind = eNumber
		}
	case reflect.Pointer:
		n.kind = ePtr
		n.elem = ecompile(t.Elem())
		// Decided from the type: in a recursive type the struct's node is
		// not filled in yet at this point.
		n.plainPtr = !n.methods && t.Elem().Kind() == reflect.Struct && !marshals(t.Elem())
	case reflect.Slice:
		n.kind = eSlice
		n.elem = ecompile(t.Elem())
		n.elemSize = t.Elem().Size()
		// Byte slices become base64 unless the element type marshals itself.
		if t.Elem().Kind() == reflect.Uint8 {
			pe := reflect.PointerTo(t.Elem())
			if !pe.Implements(marshalerType) && !pe.Implements(textMarshalerType) {
				n.kind = eBytes
			}
		}
	case reflect.Array:
		n.kind, n.length = eArray, t.Len()
		n.elem = ecompile(t.Elem())
		n.elemSize = t.Elem().Size()
	case reflect.Map:
		ecompileMap(t, n)
	case reflect.Interface:
		n.kind = eIface
		if t.NumMethod() == 0 {
			n.kind = eAny
		}
	case reflect.Struct:
		ecompileStruct(t, n)
	default:
		n.kind = eUnsupported
	}
	return n
}

func ecompileMap(t reflect.Type, n *enode) {
	kt := t.Key()
	switch {
	case kt.Kind() == reflect.String:
		n.keyKind = keyString
	case kt.Implements(textMarshalerType):
		n.keyKind = keyText
	case kt.Kind() >= reflect.Int && kt.Kind() <= reflect.Int64:
		n.keyKind = keyInt
	case kt.Kind() >= reflect.Uint && kt.Kind() <= reflect.Uintptr:
		n.keyKind = keyUint
	default:
		n.kind = eUnsupported
		return
	}
	n.kind = eMap
	n.elem = ecompile(t.Elem())
	n.elemSize = t.Elem().Size()
	n.keySize = kt.Size()
	n.keySlice, n.valSlice = reflect.SliceOf(kt), reflect.SliceOf(t.Elem())
	switch t {
	case mapStrAnyType:
		n.kind = eMapStrAny
	case mapStrStrType:
		n.kind = eMapStrStr
	default:
		// A string-keyed map whose element is a whole number of words is
		// laid out like map[string][N]uintptr and can be ranged over as
		// one, if this Go version passed the check for that.
		if size := t.Elem().Size(); wordMapsOK && n.keyKind == keyString &&
			size >= 8 && size <= 64 && size%8 == 0 && unsafe.Sizeof(uintptr(0)) == 8 {
			n.kind, n.size = eMapWords, uint8(size/8)
		}
	}
}

func ecompileStruct(t reflect.Type, n *enode) {
	n.kind = eStruct
	wide := false
	for _, c := range structFields(t) {
		f := efield{
			offset: c.offset, hops: c.hops, node: ecompile(c.typ), ftype: c.typ,
			quoted: c.quoted, omitEmpty: c.omitEmpty,
		}
		f.key = "," + string(appendString(nil, c.name, false)) + ":"
		f.keyHTML = "," + string(appendString(nil, c.name, true)) + ":"
		if c.omitZero && omitZeroSupported {
			f.isZero = zeroTest(c.typ)
		}
		h := hotField{
			slow:   f.hops != nil || f.omitEmpty || f.isZero != nil,
			offset: uint32(c.offset),
		}
		// Plain scalars are written inline by the struct loop.
		if !f.node.methods && !f.quoted {
			switch f.node.kind {
			case eString, eInt, eUint, eBool, eFloat64, eStruct, eSlice, eAny:
				h.fast, h.size = f.node.kind, f.node.size
			}
			// Decided from the type: in a recursive type the pointer's
			// node is not filled in yet at this point.
			if c.typ.Kind() == reflect.Pointer && c.typ.Elem().Kind() == reflect.Struct && !marshals(c.typ.Elem()) {
				h.fast = ePtrStruct
			}
			if h.fast == eString {
				// Fold the value's opening quote into the key.
				f.key += `"`
				f.keyHTML += `"`
			}
		}
		if len(f.key) <= 16 && len(f.keyHTML) <= 16 {
			copy(h.key[0][:], f.key)
			copy(h.key[1][:], f.keyHTML)
			h.klen = [2]uint8{uint8(len(f.key)), uint8(len(f.keyHTML))}
		} else if len(f.key) <= 32 && len(f.keyHTML) <= 32 {
			h.wide = [2]uint8{uint8(len(f.key)), uint8(len(f.keyHTML))}
			wide = true
		}
		n.fields = append(n.fields, f)
		n.hot = append(n.hot, h)
	}
	n.flat = len(n.hot) > 0
	for _, h := range n.hot {
		switch {
		case h.slow, h.klen[0] == 0, h.klen[1] == 0:
			n.flat = false
		case h.fast != eString && h.fast != eInt && h.fast != eUint && h.fast != eBool:
			n.flat = false
		}
	}
	if wide {
		// Longer keys are kept beside the hot fields, one slot per field.
		for v := range n.wideKeys {
			n.wideKeys[v] = make([][32]byte, len(n.fields))
		}
		for i := range n.fields {
			if n.hot[i].wide[0] != 0 {
				copy(n.wideKeys[0][i][:], n.fields[i].key)
				copy(n.wideKeys[1][i][:], n.fields[i].keyHTML)
			}
		}
	}
}

// marshals reports whether t or *t has a MarshalJSON or MarshalText method.
func marshals(t reflect.Type) bool {
	pt := reflect.PointerTo(t)
	return t.Implements(marshalerType) || pt.Implements(marshalerType) ||
		t.Implements(textMarshalerType) || pt.Implements(textMarshalerType)
}

// zeroTest returns the omitzero predicate for t: its IsZero method when it has
// one, otherwise comparison with the zero value.
func zeroTest(t reflect.Type) func(reflect.Value) bool {
	type zeroer = interface{ IsZero() bool }
	switch {
	case t.Kind() == reflect.Interface && t.Implements(zeroerType):
		return func(v reflect.Value) bool {
			return v.IsNil() || (v.Elem().Kind() == reflect.Pointer && v.Elem().IsNil()) ||
				v.Interface().(zeroer).IsZero()
		}
	case t.Kind() == reflect.Pointer && t.Implements(zeroerType):
		return func(v reflect.Value) bool { return v.IsNil() || v.Interface().(zeroer).IsZero() }
	case t.Implements(zeroerType):
		return func(v reflect.Value) bool { return v.Interface().(zeroer).IsZero() }
	case reflect.PointerTo(t).Implements(zeroerType):
		return func(v reflect.Value) bool { return v.Addr().Interface().(zeroer).IsZero() }
	}
	return reflect.Value.IsZero
}

// isDirect reports whether the compiler stores values of t directly in an
// interface's data word: pointer-shaped types, and structs or arrays that
// consist of exactly one such value.
func isDirect(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	case reflect.Struct:
		return t.NumField() == 1 && isDirect(t.Field(0).Type)
	case reflect.Array:
		return t.Len() == 1 && isDirect(t.Elem())
	}
	return false
}
