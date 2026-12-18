package jeson

import (
	"encoding"
	"encoding/binary"
	"encoding/json"
	"maps"
	"reflect"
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
	eStruct
	ePtr
	eAny
	eIface
	eUnsupported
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

	elem     *enode
	elemSize uintptr
	length   int
	keyKind  keyKind
	fields   []efield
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

	// words holds key and keyHTML packed into two machine words each, for
	// keys of at most 16 bytes; n is zero for longer ones.
	words [2]keyWords

	conditional bool  // omitEmpty or isZero is set
	fast        ekind // scalar kind written inline, or zero
	size        uint8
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
	switch t {
	case mapStrAnyType:
		n.kind = eMapStrAny
	case mapStrStrType:
		n.kind = eMapStrStr
	}
}

func ecompileStruct(t reflect.Type, n *enode) {
	n.kind = eStruct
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
		f.conditional = f.omitEmpty || f.isZero != nil
		// Plain scalars are written inline by the struct loop.
		if !f.node.methods && !f.quoted {
			switch f.node.kind {
			case eString, eInt, eUint, eBool, eFloat64, eStruct, eSlice:
				f.fast, f.size = f.node.kind, f.node.size
			}
			if f.fast == eString {
				// Fold the value's opening quote into the key.
				f.key += `"`
				f.keyHTML += `"`
			}
		}
		f.words = [2]keyWords{packKey(f.key), packKey(f.keyHTML)}
		if len(f.key) > 16 || len(f.keyHTML) > 16 {
			f.words[0].n, f.words[1].n = 0, 0
		}
		n.fields = append(n.fields, f)
	}
}

// keyWords is a key of up to 16 bytes as two little-endian words, so it can be
// written with two stores instead of a copy call.
type keyWords struct {
	lo, hi uint64
	n      int
}

func packKey(key string) keyWords {
	var buf [16]byte
	copy(buf[:], key)
	return keyWords{binary.LittleEndian.Uint64(buf[:8]), binary.LittleEndian.Uint64(buf[8:]), len(key)}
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
