package jeson

import (
	"encoding"
	"encoding/base64"
	"encoding/json"
	"math/bits"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// encodeFallbacks counts Marshal calls answered by encoding/json.
var encodeFallbacks atomic.Int64

const maxEncodeDepth = 1000

// encoder holds the per-call state. The output buffer itself is passed through
// the encode functions by value so that appends stay in registers.
type encoder struct {
	depth   int
	html    bool
	scratch *scratch // map sorting space, taken from a pool on first use

	// With pretty set the output is laid out as Indent would lay it out:
	// level is the nesting depth, and pad is prefix followed by enough
	// copies of indent to cut every line's lead from.
	pretty              bool
	level               int
	prefix, indent, pad string

	// longFloats guesses whether the next float needs sixteen digits or
	// more; see appendFloatGuess.
	longFloats bool
}

// padStyle caches the pad for the prefix and indent used last.
type padStyle struct{ prefix, indent, pad string }

var lastPad atomic.Pointer[padStyle]

// layout switches the encoder to indented output.
func (e *encoder) layout(prefix, indent string) {
	e.pretty, e.prefix, e.indent = true, prefix, indent
	if p := lastPad.Load(); p != nil && p.prefix == prefix && p.indent == indent {
		e.pad = p.pad
		return
	}
	e.pad = prefix + strings.Repeat(indent, 32)
	lastPad.Store(&padStyle{prefix, indent, e.pad})
}

// newline starts a line at the current level.
func (e *encoder) newline(b []byte) []byte {
	b = append(b, '\n')
	if n := len(e.prefix) + e.level*len(e.indent); n <= len(e.pad) {
		return append(b, e.pad[:n]...)
	}
	b = append(b, e.prefix...)
	for range e.level {
		b = append(b, e.indent...)
	}
	return b
}

// comma writes what goes before an element or member. It always begins with a
// comma: the first one of a container is overwritten by the opening bracket
// afterwards, which in indented output leaves the bracket, a newline and the
// lead of the first line.
func (e *encoder) comma(b []byte) []byte {
	if !e.pretty {
		return append(b, ',')
	}
	return e.newline(append(b, ','))
}

// colon writes what separates a key from its value.
func (e *encoder) colon(b []byte) []byte {
	if !e.pretty {
		return append(b, ':')
	}
	return append(b, ':', ' ')
}

// closer ends a container that had at least one element; the caller has
// already stepped back out to the container's own level.
func (e *encoder) closer(b []byte, c byte) []byte {
	if e.pretty {
		b = e.newline(b)
	}
	return append(b, c)
}

// scratch is working space for sorting map entries. Nested maps stack their
// entries on the same slices.
type scratch struct {
	keys  []string  // alternating key, value of map[string]string
	pairs []anyPair // entries of map[string]any
	order []sortKey
	words []uintptr // elements of a map read as machine words, see mapWords
}

var scratches = sync.Pool{New: func() any { return new(scratch) }}

func (e *encoder) space() *scratch {
	if e.scratch == nil {
		e.scratch = scratches.Get().(*scratch)
	}
	return e.scratch
}

// release returns the sorting space to its pool. After a failed encode it may
// still hold entries, which are dropped first.
func (e *encoder) release(ok bool) {
	s := e.scratch
	if s == nil {
		return
	}
	if !ok {
		clear(s.keys[:cap(s.keys)])
		clear(s.pairs[:cap(s.pairs)])
		s.keys, s.pairs, s.order, s.words = s.keys[:0], s.pairs[:0], s.order[:0], s.words[:0]
	}
	scratches.Put(s)
	e.scratch = nil
}

// sizeHints remembers, per dynamic type, how long the last output was. Marshal
// encodes straight into a buffer of that size and returns it, so the common
// case has no pooled buffer and no final copy.
var sizeHints [256]atomic.Uint32

// Marshal returns the JSON encoding of v, following encoding/json.
func Marshal(v any) ([]byte, error) {
	typ := (*eface)(unsafe.Pointer(&v)).typ
	hint := &sizeHints[uint64(uintptr(typ))*0x9E3779B97F4A7C15>>56]
	last := int(hint.Load())
	if last == 0 {
		last = 64
	}

	e := encoder{html: true}
	b := outputBuffer(last)
	var ok bool
	// A pointer to a plain struct, the usual argument, is recognised before
	// anything else is tried.
	var n *enode
	data := (*eface)(unsafe.Pointer(&v)).data
	if typ != nil && data != nil {
		n = elookup(typ, v)
	}
	if n != nil && n.plainPtr {
		e.depth = 1
		b, ok = e.structure(b, n.elem, data, true)
	} else {
		b, ok = e.iface(b, v)
	}
	e.release(ok)
	if !ok {
		// Unsupported types, NaN, cycles and failing marshalers: let
		// encoding/json produce the exact error.
		encodeFallbacks.Add(1)
		return json.Marshal(v)
	}
	if len(b) == last && cap(b) <= 2*last+512 {
		// As long as last time and in a buffer of the right size.
		clear(b[len(b):cap(b)])
		return b, nil
	}
	return fitOutput(b, hint, last), nil
}

// MarshalIndent is like Marshal but applies Indent to format the output. The
// layout is written as the value is encoded, not in a second pass.
func MarshalIndent(v any, prefix, indent string) ([]byte, error) {
	typ := (*eface)(unsafe.Pointer(&v)).typ
	// Indented output has its own sizes, kept apart from the compact ones.
	hint := &sizeHints[^uint8(uint64(uintptr(typ))*0x9E3779B97F4A7C15>>56)]
	last := int(hint.Load())
	if last == 0 {
		last = 64
	}

	e := encoder{html: true}
	e.layout(prefix, indent)
	b, ok := e.iface(outputBuffer(last), v)
	e.release(ok)
	if !ok {
		encodeFallbacks.Add(1)
		return json.MarshalIndent(v, prefix, indent)
	}
	return fitOutput(b, hint, last), nil
}

// outputBuffer returns an empty slice with room for n bytes whose memory is
// not cleared first: the encoder writes every byte it hands out.
// strings.Builder.Grow allocates without clearing, and its first n bytes are
// taken over here as a byte slice; the builder itself is dropped.
func outputBuffer(n int) []byte {
	var sb strings.Builder
	sb.Grow(n)
	sb.WriteByte(0)
	return unsafe.Slice(unsafe.StringData(sb.String()), sb.Cap())[:0]
}

// fitOutput records the size of an output for next time and returns it,
// trimmed if it turned out far roomier than needed.
func fitOutput(b []byte, hint *atomic.Uint32, last int) []byte {
	// Rise to a longer output at once, decay toward shorter ones.
	n := len(b)
	if n > last {
		hint.Store(uint32(min(n, 1<<24)))
	} else if n < last {
		hint.Store(uint32(last - (last-n+7)/8))
	}
	if cap(b) > 2*n+512 {
		// Far too roomy to hand out; trim it.
		b = append(outputBuffer(n), b...)
	}
	// The buffer was not cleared when it was made; what lies past the
	// output must not show what the memory held before.
	clear(b[len(b):cap(b)])
	return b
}

// iface encodes the dynamic value of v.
func (e *encoder) iface(b []byte, v any) ([]byte, bool) {
	ef := (*eface)(unsafe.Pointer(&v))
	// The types generic JSON data is made of skip the plan lookup.
	switch ef.typ {
	case nil:
		return append(b, "null"...), true
	case typString:
		return appendString(b, *(*string)(ef.data), e.html), true
	case typFloat64:
		return appendFloatGuess(b, *(*float64)(ef.data), 64, &e.longFloats)
	case typBool:
		return appendBool(b, *(*bool)(ef.data)), true
	case typMapStrAny:
		// A map is pointer-shaped: the data word is the map itself.
		return e.mapStrAny(b, *(*map[string]any)(unsafe.Pointer(&ef.data)))
	case typSliceAny:
		return e.listAny(b, *(*[]any)(ef.data))
	}
	n := elookup(ef.typ, v)
	if n.plainPtr && ef.data != nil {
		// A pointer to a plain struct, the usual argument, goes straight
		// to its fields.
		if e.depth++; e.depth > maxEncodeDepth {
			return b, false
		}
		b, ok := e.structure(b, n.elem, ef.data, true)
		e.depth--
		return b, ok
	}
	if n.methods {
		// A value in an interface is not addressable, so only methods in
		// its own method set apply, and v already has those.
		switch {
		case n.valM:
			if n.kind == ePtr && ef.data == nil {
				return append(b, "null"...), true
			}
			return e.marshalJSON(b, v.(json.Marshaler))
		case n.valTM:
			if n.kind == ePtr && ef.data == nil {
				return append(b, "null"...), true
			}
			return e.marshalText(b, v.(encoding.TextMarshaler))
		}
	}
	if !n.direct {
		return e.value(b, n, ef.data, false, false)
	}
	// The data word is the value itself. A plain pointer is followed right
	// away; anything else pointer-shaped gets an address to be read from.
	if n.kind == ePtr && !n.methods {
		if ef.data == nil {
			return append(b, "null"...), true
		}
		if e.depth++; e.depth > maxEncodeDepth {
			return b, false
		}
		b, ok := e.value(b, n.elem, ef.data, true, false)
		e.depth--
		return b, ok
	}
	if n.kind == eMapWords && !n.methods {
		// The map is read straight out of the interface.
		return e.mapWordsAt(b, n, unsafe.Pointer(&ef.data))
	}
	if n.kind == eMap && !n.methods {
		// A map is pointer-shaped too: reflect reads it from the interface
		// itself, with no word to hold it in.
		return e.mapValue(b, n, reflect.ValueOf(v))
	}
	w := new(unsafe.Pointer)
	*w = ef.data
	return e.value(b, n, unsafe.Pointer(w), false, false)
}

// mapWordsAt encodes the map at p with the mapWords that fits its element
// size. The calls are direct on purpose: a func value would move e to the
// heap.
func (e *encoder) mapWordsAt(b []byte, n *enode, p unsafe.Pointer) ([]byte, bool) {
	switch n.size {
	case 1:
		return mapWords(e, b, n, *(*map[string][1]uintptr)(p))
	case 2:
		return mapWords(e, b, n, *(*map[string][2]uintptr)(p))
	case 3:
		return mapWords(e, b, n, *(*map[string][3]uintptr)(p))
	case 4:
		return mapWords(e, b, n, *(*map[string][4]uintptr)(p))
	case 5:
		return mapWords(e, b, n, *(*map[string][5]uintptr)(p))
	case 6:
		return mapWords(e, b, n, *(*map[string][6]uintptr)(p))
	case 7:
		return mapWords(e, b, n, *(*map[string][7]uintptr)(p))
	case 8:
		return mapWords(e, b, n, *(*map[string][8]uintptr)(p))
	}
	return b, false
}

// value encodes the value of type n.rtype at p. addr says whether Go would
// consider it addressable, which decides if pointer-receiver marshalers apply.
// quoted wraps scalars in a JSON string, for the ",string" tag option.
func (e *encoder) value(b []byte, n *enode, p unsafe.Pointer, addr, quoted bool) ([]byte, bool) {
	if n.methods {
		if out, handled, ok := e.viaMethod(b, n, p, addr); handled {
			return out, ok
		}
	}
	switch n.kind {
	case eString:
		s := *(*string)(p)
		if quoted {
			inner := appendString(nil, s, e.html)
			s = unsafe.String(unsafe.SliceData(inner), len(inner))
		}
		return appendString(b, s, e.html), true
	case eStruct:
		return e.structure(b, n, p, addr)
	case ePtr:
		ptr := *(*unsafe.Pointer)(p)
		if ptr == nil {
			return append(b, "null"...), true
		}
		if e.depth++; e.depth > maxEncodeDepth {
			return b, false
		}
		b, ok := e.value(b, n.elem, ptr, true, quoted)
		e.depth--
		return b, ok
	case eSlice:
		h := (*sliceHeader)(p)
		if h.data == nil {
			return append(b, "null"...), true
		}
		return e.list(b, n, h.data, h.len, true)
	case eArray:
		return e.list(b, n, p, n.length, addr)
	case eAny:
		return e.nested(b, *(*any)(p))
	case eIface:
		return e.nested(b, ifaceToAny(n.rtype, p))
	case eMapStrAny:
		return e.mapStrAny(b, *(*map[string]any)(p))
	case eMapStrStr:
		return e.mapStrStr(b, *(*map[string]string)(p)), true
	case eMapWords:
		return e.mapWordsAt(b, n, p)
	case eMap:
		return e.mapReflect(b, n, p)
	case eBytes:
		src := *(*[]byte)(p)
		if src == nil {
			return append(b, "null"...), true
		}
		b = append(b, '"')
		b = base64.StdEncoding.AppendEncode(b, src)
		return append(b, '"'), true
	case eRaw:
		raw := *(*[]byte)(p)
		if raw == nil {
			return append(b, "null"...), true
		}
		return e.embed(b, raw)
	case eTime:
		return appendTime(b, (*time.Time)(p))
	case eUnsupported:
		return b, false
	}

	// Scalars that the ",string" option can wrap in quotes.
	if quoted {
		b = append(b, '"')
	}
	switch n.kind {
	case eBool:
		b = appendBool(b, *(*bool)(p))
	case eInt:
		b = appendInt(b, readInt(p, n.size))
	case eUint:
		b = appendUint(b, readUint(p, n.size))
	case eFloat64:
		var ok bool
		if b, ok = appendFloatGuess(b, *(*float64)(p), 64, &e.longFloats); !ok {
			return b, false
		}
	case eFloat32:
		var ok bool
		if b, ok = appendFloat(b, float64(*(*float32)(p)), 32); !ok {
			return b, false
		}
	case eNumber:
		s := *(*string)(p)
		if s == "" {
			s = "0"
		}
		d := decoder{s: s}
		if end, err := d.skipNumber(0); err != nil || end != len(s) {
			return b, false
		}
		b = append(b, s...)
	default:
		return b, false
	}
	if quoted {
		b = append(b, '"')
	}
	return b, true
}

func appendBool(b []byte, v bool) []byte {
	if v {
		return append(b, "true"...)
	}
	return append(b, "false"...)
}

func (e *encoder) nested(b []byte, v any) ([]byte, bool) {
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}
	b, ok := e.iface(b, v)
	e.depth--
	return b, ok
}

// viaMethod applies MarshalJSON or MarshalText when the type has one that is
// usable here. Pointer-receiver methods count only for addressable values; a
// value-receiver MarshalJSON still beats a pointer-receiver MarshalText.
func (e *encoder) viaMethod(b []byte, n *enode, p unsafe.Pointer, addr bool) (out []byte, handled, ok bool) {
	switch {
	case n.addrM && addr:
		out, ok = e.marshalJSON(b, reflect.NewAt(n.rtype, p).Interface().(json.Marshaler))
		return out, true, ok
	case n.valM:
		recv, null := n.receiver(p)
		if null {
			return append(b, "null"...), true, true
		}
		out, ok = e.marshalJSON(b, recv.(json.Marshaler))
		return out, true, ok
	case n.addrTM && addr:
		out, ok = e.marshalText(b, reflect.NewAt(n.rtype, p).Interface().(encoding.TextMarshaler))
		return out, true, ok
	case n.valTM:
		recv, null := n.receiver(p)
		if null {
			return append(b, "null"...), true, true
		}
		out, ok = e.marshalText(b, recv.(encoding.TextMarshaler))
		return out, true, ok
	}
	return b, false, false
}

// receiver returns a pointer to the value at p as an interface, so that its
// value-receiver methods can be called without copying it. For pointer types
// it returns the pointer itself, and null when that pointer is nil.
func (n *enode) receiver(p unsafe.Pointer) (recv any, null bool) {
	if n.rtype.Kind() != reflect.Pointer {
		return reflect.NewAt(n.rtype, p).Interface(), false
	}
	ptr := *(*unsafe.Pointer)(p)
	if ptr == nil {
		return nil, true
	}
	return reflect.NewAt(n.rtype.Elem(), ptr).Interface(), false
}

func (e *encoder) marshalJSON(b []byte, m json.Marshaler) ([]byte, bool) {
	out, err := m.MarshalJSON()
	if err != nil {
		return b, false
	}
	return e.embed(b, out)
}

// embed appends raw, JSON from a marshaler or a RawMessage, compacted, and in
// indented output laid out again at the current level.
func (e *encoder) embed(b, raw []byte) ([]byte, bool) {
	at := len(b)
	b, ok := appendCompact(b, raw, e.html, e.html || alwaysEscapeSeparators)
	if !ok || !e.pretty {
		return b, ok
	}
	compact := append([]byte(nil), b[at:]...)
	return appendIndent(b[:at], compact, e.prefix, e.indent, true, e.level)
}

func (e *encoder) marshalText(b []byte, m encoding.TextMarshaler) ([]byte, bool) {
	out, err := m.MarshalText()
	if err != nil {
		return b, false
	}
	return appendString(b, unsafe.String(unsafe.SliceData(out), len(out)), e.html), true
}

func typeWord(v any) unsafe.Pointer { return (*eface)(unsafe.Pointer(&v)).typ }

var (
	typString    = typeWord("")
	typFloat64   = typeWord(float64(0))
	typBool      = typeWord(false)
	typMapStrAny = typeWord(map[string]any(nil))
	typSliceAny  = typeWord([]any(nil))
)

func (e *encoder) listAny(b []byte, list []any) ([]byte, bool) {
	if list == nil {
		return append(b, "null"...), true
	}
	if len(list) == 0 {
		return append(b, '[', ']'), true
	}
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}
	open := len(b)
	e.level++
	var ok bool
	for _, v := range list {
		b = e.comma(b)
		if b, ok = e.iface(b, v); !ok {
			return b, false
		}
	}
	b[open] = '['
	e.level--
	e.depth--
	return e.closer(b, ']'), true
}

func (e *encoder) list(b []byte, n *enode, data unsafe.Pointer, length int, addr bool) ([]byte, bool) {
	if length == 0 {
		return append(b, '[', ']'), true
	}
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}
	elem, size := n.elem, n.elemSize

	// Tight loops for element types without methods of their own. Indented
	// output takes the general loop below.
	if !elem.methods && !e.pretty {
		open := len(b)
		switch elem.kind {
		case eString:
			for _, s := range unsafe.Slice((*string)(data), length) {
				b = append(b, ',', '"')
				b = appendStringTail(b, s, e.html)
			}
		case eInt:
			for k := range length {
				b = append(b, ',')
				b = appendInt(b, readInt(unsafe.Add(data, uintptr(k)*size), elem.size))
			}
		case eUint:
			for k := range length {
				b = append(b, ',')
				b = appendUint(b, readUint(unsafe.Add(data, uintptr(k)*size), elem.size))
			}
		case eBool:
			for _, v := range unsafe.Slice((*bool)(data), length) {
				b = append(b, ',')
				b = appendBool(b, v)
			}
		case eFloat64:
			var ok bool
			for _, f := range unsafe.Slice((*float64)(data), length) {
				b = append(b, ',')
				if b, ok = appendFloatGuess(b, f, 64, &e.longFloats); !ok {
					return b, false
				}
			}
		case eArray:
			// Fixed-size groups of floats, such as coordinate pairs, are
			// written here instead of a call per group.
			inner := elem.elem
			if inner.kind != eFloat64 || inner.methods || elem.length == 0 {
				open = -1
				break
			}
			var ok bool
			for k := range length {
				fs := unsafe.Slice((*float64)(unsafe.Add(data, uintptr(k)*size)), elem.length)
				for j, f := range fs {
					if j == 0 {
						b = append(b, ',', '[')
					} else {
						b = append(b, ',')
					}
					if b, ok = appendFloatGuess(b, f, 64, &e.longFloats); !ok {
						return b, false
					}
				}
				b = append(b, ']')
			}
		case eStruct:
			if elem.flat {
				for k := range length {
					b = e.flatStruct(append(b, ','), elem, unsafe.Add(data, uintptr(k)*size))
				}
				break
			}
			var ok bool
			for k := range length {
				b = append(b, ',')
				if b, ok = e.structure(b, elem, unsafe.Add(data, uintptr(k)*size), addr); !ok {
					return b, false
				}
			}
		case ePtr:
			// Pointers to plain structs, a common element type.
			target := elem.elem
			if target.kind != eStruct || target.methods {
				open = -1
				break
			}
			var ok bool
			for _, ptr := range unsafe.Slice((*unsafe.Pointer)(data), length) {
				if ptr == nil {
					b = append(b, ",null"...)
					continue
				}
				b = append(b, ',')
				if target.flat {
					b = e.flatStruct(b, target, ptr)
					continue
				}
				if b, ok = e.structure(b, target, ptr, true); !ok {
					return b, false
				}
			}
		default:
			open = -1
		}
		if open >= 0 {
			b[open] = '['
			e.depth--
			return append(b, ']'), true
		}
	}

	// The leading comma of the first element is turned into the bracket.
	open := len(b)
	e.level++
	var ok bool
	for k := range length {
		b = e.comma(b)
		if b, ok = e.value(b, elem, unsafe.Add(data, uintptr(k)*size), addr, false); !ok {
			return b, false
		}
	}
	b[open] = '['
	e.level--
	e.depth--
	return e.closer(b, ']'), true
}

func (e *encoder) structure(b []byte, n *enode, p unsafe.Pointer, addr bool) ([]byte, bool) {
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}
	html := e.html
	variant := 0
	if html {
		variant = 1
	}
	pretty := e.pretty
	// tail counts the structs entered through the last field of the one
	// before: their closing braces are all written at the end.
	tail := 0
again:
	// Every key is written with a leading comma; the first one is turned into
	// the opening brace afterwards.
	open := len(b)
	hot := n.hot
	e.level++
fields:
	for i := range hot {
		// h is the compact copy of what the loop needs; the full field is
		// only consulted for the less common cases.
		h := &hot[i]
		var fp unsafe.Pointer
		faddr := addr
		if !h.slow {
			fp = unsafe.Add(p, uintptr(h.offset))
		} else {
			f := &n.fields[i]
			fp = p
			if f.hops != nil {
				for k := range f.hops {
					fp = *(*unsafe.Pointer)(unsafe.Add(fp, f.hops[k].offset))
					if fp == nil {
						continue fields
					}
				}
				faddr = true
			}
			fp = unsafe.Add(fp, f.offset)
			if f.omitEmpty && isEmpty(f, fp) {
				continue
			}
			if f.isZero != nil && f.isZero(reflect.NewAt(f.ftype, fp).Elem()) {
				continue
			}
		}
		if pretty {
			// The stored key is ,"name": with the opening quote of a
			// string value folded in; here it goes on a line of its own
			// with a space after the colon.
			key := n.fields[i].key
			if html {
				key = n.fields[i].keyHTML
			}
			key = key[1:]
			if h.fast == eString {
				key = key[:len(key)-1]
			}
			b = e.comma(b)
			b = append(b, key...)
			b = append(b, ' ')
			if h.fast == eString {
				b = append(b, '"')
			}
		} else if at := len(b); h.klen[variant] != 0 && cap(b)-at >= 16 {
			// One fixed 16-byte copy; what lies past the key is overwritten.
			b = b[:at+16]
			*(*[16]byte)(b[at:]) = h.key[variant]
			b = b[:at+int(h.klen[variant])]
		} else if at := len(b); h.wide[variant] != 0 && cap(b)-at >= 32 {
			// A key of up to 32 bytes: the same, from the node's table.
			b = b[:at+32]
			*(*[32]byte)(b[at:]) = n.wideKeys[variant][i]
			b = b[:at+int(h.wide[variant])]
		} else if html {
			b = append(b, n.fields[i].keyHTML...)
		} else {
			b = append(b, n.fields[i].key...)
		}
		switch h.fast {
		case eString:
			// The key already ends with the opening quote.
			b = appendStringTail(b, *(*string)(fp), html)
		case eInt:
			// Single digits, the commonest small values, skip the call.
			if v := readInt(fp, h.size); uint64(v) < 10 {
				b = append(b, byte('0'+v))
			} else {
				b = appendInt(b, v)
			}
		case eUint:
			if v := readUint(fp, h.size); v < 10 {
				b = append(b, byte('0'+v))
			} else {
				b = appendUint(b, v)
			}
		case eBool:
			b = appendBool(b, *(*bool)(fp))
		case eFloat64:
			var ok bool
			if b, ok = appendFloatGuess(b, *(*float64)(fp), 64, &e.longFloats); !ok {
				return b, false
			}
		case eStruct:
			var ok bool
			if b, ok = e.structure(b, n.fields[i].node, fp, faddr); !ok {
				return b, false
			}
		case eAny:
			// An empty interface is often nil: that is written here.
			if (*eface)(fp).typ == nil {
				b = append(b, "null"...)
				continue
			}
			var ok bool
			if b, ok = e.nested(b, *(*any)(fp)); !ok {
				return b, false
			}
		case ePtrStruct:
			ptr := *(*unsafe.Pointer)(fp)
			if ptr == nil {
				b = append(b, "null"...)
				continue
			}
			if i == len(hot)-1 && !pretty {
				// The last field, as the link of a list usually is:
				// encoded by this same loop rather than a call per node.
				b[open] = '{'
				e.level--
				if e.depth++; e.depth > maxEncodeDepth {
					return b, false
				}
				tail++
				n, p, addr = n.fields[i].node.elem, ptr, true
				goto again
			}
			var ok bool
			if b, ok = e.structure(b, n.fields[i].node.elem, ptr, true); !ok {
				return b, false
			}
		case eSlice:
			h := (*sliceHeader)(fp)
			if h.data == nil {
				b = append(b, "null"...)
				continue
			}
			var ok bool
			if b, ok = e.list(b, n.fields[i].node, h.data, h.len, true); !ok {
				return b, false
			}
		default:
			var ok bool
			if b, ok = e.value(b, n.fields[i].node, fp, faddr, n.fields[i].quoted); !ok {
				return b, false
			}
		}
	}
	e.depth--
	e.level--
	if len(b) == open {
		b = append(b, '{', '}')
	} else {
		b[open] = '{'
		b = e.closer(b, '}')
	}
	for ; tail > 0; tail-- {
		b = append(b, '}')
		e.depth--
	}
	return b, true
}

// flatStruct writes a struct marked flat: every field a string, integer or
// boolean under a key of up to 16 bytes, with nothing to check first. Its
// loop has none of the cases structure deals with, so a list of small
// records costs little per element. Indented output does not come here.
func (e *encoder) flatStruct(b []byte, n *enode, p unsafe.Pointer) []byte {
	html := e.html
	variant := 0
	if html {
		variant = 1
	}
	open := len(b)
	for i := range n.hot {
		h := &n.hot[i]
		fp := unsafe.Add(p, uintptr(h.offset))
		at := len(b)
		if cap(b)-at < 16 {
			b = slices.Grow(b, 16)
		}
		b = b[:at+16]
		*(*[16]byte)(b[at:]) = h.key[variant]
		b = b[:at+int(h.klen[variant])]
		switch h.fast {
		case eString:
			b = appendStringTail(b, *(*string)(fp), html)
		case eInt:
			b = appendInt(b, readInt(fp, h.size))
		case eUint:
			b = appendUint(b, readUint(fp, h.size))
		default:
			b = appendBool(b, *(*bool)(fp))
		}
	}
	b[open] = '{'
	return append(b, '}')
}

// isEmpty implements omitempty: false, zero numbers, nil pointers and
// interfaces, and zero-length strings, slices, maps and arrays.
func isEmpty(f *efield, p unsafe.Pointer) bool {
	switch f.ftype.Kind() {
	case reflect.Bool:
		return !*(*bool)(p)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return readUint(p, uint8(f.ftype.Size())) == 0
	case reflect.Float32:
		return *(*float32)(p) == 0
	case reflect.Float64:
		return *(*float64)(p) == 0
	case reflect.String:
		return len(*(*string)(p)) == 0
	case reflect.Slice:
		return (*sliceHeader)(p).len == 0
	case reflect.Pointer, reflect.Interface:
		return *(*unsafe.Pointer)(p) == nil
	case reflect.Map:
		return *(*unsafe.Pointer)(p) == nil || reflect.NewAt(f.ftype, p).Elem().Len() == 0
	case reflect.Array:
		return f.ftype.Len() == 0
	}
	return false
}

func readInt(p unsafe.Pointer, size uint8) int64 {
	switch size {
	case 1:
		return int64(*(*int8)(p))
	case 2:
		return int64(*(*int16)(p))
	case 4:
		return int64(*(*int32)(p))
	}
	return *(*int64)(p)
}

func readUint(p unsafe.Pointer, size uint8) uint64 {
	switch size {
	case 1:
		return uint64(*(*uint8)(p))
	case 2:
		return uint64(*(*uint16)(p))
	case 4:
		return uint64(*(*uint32)(p))
	}
	return *(*uint64)(p)
}

func (e *encoder) mapStrAny(b []byte, m map[string]any) ([]byte, bool) {
	if m == nil {
		return append(b, "null"...), true
	}
	if len(m) == 0 {
		return append(b, '{', '}'), true
	}
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}
	s := e.space()
	start, first := len(s.pairs), len(s.order)
	shared := sharedStart(len(m))
	for k, v := range m {
		if shared < 0 {
			shared = len(k)
		} else if shared > 0 {
			shared = commonPrefix(s.pairs[start].key, k, shared)
		}
		s.pairs = append(s.pairs, anyPair{k, v})
	}
	for i, kv := range s.pairs[start:] {
		s.order = append(s.order, sortKey{keyPrefix(kv.key[shared:]), int32(i)})
	}
	pairs := s.pairs[start:]
	sortOrder(s.order[first:], func(x, y int32) int { return strings.Compare(pairs[x].key, pairs[y].key) })

	open := len(b)
	e.level++
	for i := first; i < first+len(m); i++ {
		// Nested maps may reallocate the scratch slices, so index them
		// afresh each time.
		kv := s.pairs[start+int(s.order[i].idx)]
		b = append(e.comma(b), '"')
		b = appendStringTail(b, kv.key, e.html)
		b = e.colon(b)
		var ok bool
		if b, ok = e.iface(b, kv.val); !ok {
			return b, false
		}
	}
	b[open] = '{'
	clear(s.pairs[start:])
	s.pairs, s.order = s.pairs[:start], s.order[:first]
	e.depth--
	e.level--
	return e.closer(b, '}'), true
}

// sortKey orders map entries by the eight key bytes that follow the prefix
// all keys share, read as one big-endian number; idx is the entry's position.
type sortKey struct {
	prefix uint64
	idx    int32
}

// sharedStart is where the search for the prefix all keys share begins: not
// at all for a map of at most smallMap entries, whose first eight key bytes
// nearly always settle the order by themselves.
func sharedStart(entries int) int {
	if entries <= smallMap {
		return 0
	}
	return -1
}

func commonPrefix(a, b string, limit int) int {
	n := min(limit, len(a), len(b))
	i := 0
	for i+8 <= n && load64(a, i) == load64(b, i) {
		i += 8
	}
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

func keyPrefix(rest string) uint64 {
	if len(rest) >= 8 {
		return bits.ReverseBytes64(load64(rest, 0))
	}
	var p uint64
	for i := 0; i < len(rest); i++ {
		p |= uint64(rest[i]) << (56 - 8*i)
	}
	return p
}

// sortOrder sorts by prefix; tie compares the full keys of two entries whose
// prefixes are equal.
//
// Map keys are distinct, so the order is strict. Nearly every comparison is
// settled by the two prefixes, which is why this is written out rather than
// left to a generic sort calling back for each one.
//
// The sort itself looks at prefixes only and takes no callback, which keeps
// tie on the caller's stack. Entries left with equal prefixes, which is rare,
// are then put in order among themselves.
func sortOrder(o []sortKey, tie func(x, y int32) int) {
	sortPrefixes(o)
	for i := 1; i < len(o); i++ {
		if o[i].prefix != o[i-1].prefix {
			continue
		}
		x := o[i]
		j := i
		for j > 0 && o[j-1].prefix == x.prefix && tie(o[j-1].idx, x.idx) > 0 {
			o[j] = o[j-1]
			j--
		}
		o[j] = x
	}
}

// sortPrefixes sorts by prefix alone: quicksort with a median-of-three pivot
// down to short runs, recursing into the smaller side and looping on the
// larger, then insertion sort.
func sortPrefixes(o []sortKey) {
	for len(o) > 12 {
		mid, last := len(o)/2, len(o)-1
		if o[mid].prefix < o[0].prefix {
			o[mid], o[0] = o[0], o[mid]
		}
		if o[last].prefix < o[0].prefix {
			o[last], o[0] = o[0], o[last]
		}
		if o[last].prefix < o[mid].prefix {
			o[last], o[mid] = o[mid], o[last]
		}
		pivot := o[mid].prefix
		i, j := 0, last
		for i <= j {
			for o[i].prefix < pivot {
				i++
			}
			for pivot < o[j].prefix {
				j--
			}
			if i <= j {
				o[i], o[j] = o[j], o[i]
				i++
				j--
			}
		}
		if j+1 < len(o)-i {
			sortPrefixes(o[:j+1])
			o = o[i:]
		} else {
			sortPrefixes(o[i:])
			o = o[:j+1]
		}
	}
	for i := 1; i < len(o); i++ {
		x := o[i]
		j := i
		for j > 0 && o[j-1].prefix > x.prefix {
			o[j] = o[j-1]
			j--
		}
		o[j] = x
	}
}

type anyPair struct {
	key string
	val any
}

func (e *encoder) mapStrStr(b []byte, m map[string]string) []byte {
	if m == nil {
		return append(b, "null"...)
	}
	if len(m) == 0 {
		return append(b, '{', '}')
	}
	// Keys and values go on the scratch stack as alternating strings.
	s := e.space()
	start, first := len(s.keys), len(s.order)
	shared := sharedStart(len(m))
	for k, v := range m {
		if shared < 0 {
			shared = len(k)
		} else if shared > 0 {
			shared = commonPrefix(s.keys[start], k, shared)
		}
		s.keys = append(s.keys, k, v)
	}
	kv := s.keys[start:]
	for i := 0; i < len(kv); i += 2 {
		s.order = append(s.order, sortKey{keyPrefix(kv[i][shared:]), int32(i)})
	}
	sortOrder(s.order[first:], func(x, y int32) int { return strings.Compare(kv[x], kv[y]) })

	open := len(b)
	e.level++
	for _, o := range s.order[first:] {
		b = append(e.comma(b), '"')
		b = appendStringTail(b, kv[o.idx], e.html)
		b = append(e.colon(b), '"')
		b = appendStringTail(b, kv[o.idx+1], e.html)
	}
	b[open] = '{'
	clear(kv)
	s.keys, s.order = s.keys[:start], s.order[:first]
	e.level--
	return e.closer(b, '}')
}

// mapWords encodes a map with string-kind keys and an element of exactly as
// many machine words as W has, by ranging over it as a map[string]W. Key and
// element sizes are all that the layout of a map's storage depends on, so the
// two types store their entries identically; wordMapsOK confirms that for the
// running Go version.
//
// The elements are copied into W values, which the garbage collector does not
// scan. That is safe because the map itself keeps everything they refer to
// alive for the duration of the call.
func mapWords[W any](e *encoder, b []byte, n *enode, m map[string]W) ([]byte, bool) {
	if m == nil {
		return append(b, "null"...), true
	}
	if len(m) == 0 {
		return append(b, '{', '}'), true
	}
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}
	if len(m) <= smallMap && !n.elem.methods {
		switch n.elem.kind {
		case eInt, eUint, eString, eBool, eFloat64:
			return mapWordsSmall(e, b, n, m)
		}
	}
	// The elements go into the sorting space as the words they are made of.
	var zero W
	width := int(unsafe.Sizeof(zero) / unsafe.Sizeof(uintptr(0)))
	s := e.space()
	start, first, base := len(s.keys), len(s.order), len(s.words)
	shared := sharedStart(len(m))
	for k, v := range m {
		if shared < 0 {
			shared = len(k)
		} else if shared > 0 {
			shared = commonPrefix(s.keys[start], k, shared)
		}
		s.keys = append(s.keys, k)
		s.words = append(s.words, unsafe.Slice((*uintptr)(unsafe.Pointer(&v)), width)...)
	}
	names := s.keys[start:]
	for i, name := range names {
		s.order = append(s.order, sortKey{keyPrefix(name[shared:]), int32(i)})
	}
	sortOrder(s.order[first:], func(x, y int32) int { return strings.Compare(names[x], names[y]) })

	open := len(b)
	e.level++
	ok := true
	plainInt := n.elem.kind == eInt && !n.elem.methods
	for j := range names {
		// Nested maps may reallocate the scratch slices; index them afresh.
		idx := int(s.order[first+j].idx)
		p := unsafe.Pointer(&s.words[base+idx*width])
		b = append(e.comma(b), '"')
		b = appendStringTail(b, s.keys[start+idx], e.html)
		b = e.colon(b)
		if plainInt {
			b = appendInt(b, readInt(p, n.elem.size))
			continue
		}
		if b, ok = e.value(b, n.elem, p, false, false); !ok {
			break
		}
	}
	clear(s.keys[start:])
	s.keys, s.order, s.words = s.keys[:start], s.order[:first], s.words[:base]
	if !ok {
		return b, false
	}
	b[open] = '{'
	e.depth--
	e.level--
	return e.closer(b, '}'), true
}

// smallMap is the number of entries up to which a map is sorted in arrays on
// the stack rather than in pooled working space.
const smallMap = 16

// mapWordsSmall is mapWords for a map of at most smallMap entries whose
// elements are plain integers, strings, booleans or float64s, past the checks
// for nil, empty and depth.
func mapWordsSmall[W any](e *encoder, b []byte, n *enode, m map[string]W) ([]byte, bool) {
	var (
		keys  [smallMap]string
		vals  [smallMap]W
		order [smallMap]sortKey
	)
	// With this few entries the first eight bytes of each key settle the
	// order nearly always; the prefix they share is not worth finding.
	count := 0
	for k, v := range m {
		if count == smallMap {
			// Only a map written to while it is encoded gets here.
			return b, false
		}
		keys[count], vals[count] = k, v
		order[count] = sortKey{keyPrefix(k), int32(count)}
		count++
	}
	sortOrder(order[:count], func(x, y int32) int { return strings.Compare(keys[x], keys[y]) })

	// The elements are written here rather than by e.value, which would
	// force vals off the stack.
	open := len(b)
	e.level++
	kind, size := n.elem.kind, n.elem.size
	for j := range count {
		idx := order[j].idx
		b = append(e.comma(b), '"')
		b = appendStringTail(b, keys[idx], e.html)
		b = e.colon(b)
		p := unsafe.Pointer(&vals[idx])
		switch kind {
		case eInt:
			b = appendInt(b, readInt(p, size))
		case eUint:
			b = appendUint(b, readUint(p, size))
		case eString:
			b = appendString(b, *(*string)(p), e.html)
		case eBool:
			b = appendBool(b, *(*bool)(p))
		default:
			var ok bool
			if b, ok = appendFloatGuess(b, *(*float64)(p), 64, &e.longFloats); !ok {
				return b, false
			}
		}
	}
	if count == 0 {
		return b, false
	}
	b[open] = '{'
	e.depth--
	e.level--
	return e.closer(b, '}'), true
}

// wordMapsOK reports whether ranging over a map through map[string][N]uintptr
// yields its entries in this Go version. If it ever does not, such maps go
// through reflect instead.
var wordMapsOK = func() bool {
	type key string
	type elem struct {
		p *int
		n int
	}
	one, two := 1, 2
	want := map[key]elem{"alpha": {&one, 11}, "beta": {&two, 22}, "gamma": {nil, 33}}
	seen := 0
	for k, v := range *(*map[string][2]uintptr)(unsafe.Pointer(&want)) {
		w, ok := want[key(k)]
		if !ok || uintptr(unsafe.Pointer(w.p)) != v[0] || uintptr(w.n) != v[1] {
			return false
		}
		seen++
	}
	return seen == len(want)
}()

// mapScratch holds a map's entries copied out into two typed arrays, so that
// they can be sorted and their values read through pointers. It is reused
// through the node's pool, which keeps a map of any type free of per-entry
// allocation.
type mapScratch struct {
	keys, vals reflect.Value // slices of the key and element types
	names      []string      // each key as it appears in the output
	digits     []byte        // backing for the names of integer keys
}

// mapReflect encodes any other map type with its keys sorted as strings.
func (e *encoder) mapReflect(b []byte, n *enode, p unsafe.Pointer) ([]byte, bool) {
	return e.mapValue(b, n, reflect.NewAt(n.rtype, p).Elem())
}

// mapValue encodes the map mv through reflect.
func (e *encoder) mapValue(b []byte, n *enode, mv reflect.Value) ([]byte, bool) {
	if mv.IsNil() {
		return append(b, "null"...), true
	}
	count := mv.Len()
	if count == 0 {
		return append(b, '{', '}'), true
	}
	if e.depth++; e.depth > maxEncodeDepth {
		return b, false
	}

	ms, _ := n.maps.Get().(*mapScratch)
	if ms == nil {
		ms = new(mapScratch)
	}
	if !ms.keys.IsValid() || ms.keys.Len() < count {
		size := max(count, 8)
		ms.keys = reflect.MakeSlice(n.keySlice, size, size)
		ms.vals = reflect.MakeSlice(n.valSlice, size, size)
	}
	b, ok := e.mapEntries(b, n, mv, ms, count)

	// Drop what the arrays refer to before they are reused.
	ms.keys.Clear()
	ms.vals.Clear()
	clear(ms.names)
	ms.names = ms.names[:0]
	n.maps.Put(ms)
	e.depth--
	return b, ok
}

func (e *encoder) mapEntries(b []byte, n *enode, mv reflect.Value, ms *mapScratch, count int) ([]byte, bool) {
	var it reflect.MapIter
	it.Reset(mv)
	filled := 0
	for filled < count && it.Next() {
		ms.keys.Index(filled).SetIterKey(&it)
		ms.vals.Index(filled).SetIterValue(&it)
		filled++
	}
	if filled == 0 {
		return append(b, '{', '}'), true
	}
	kbase, vbase := ms.keys.UnsafePointer(), ms.vals.UnsafePointer()

	names := ms.names[:0]
	switch n.keyKind {
	case keyString:
		for i := range filled {
			names = append(names, *(*string)(unsafe.Add(kbase, uintptr(i)*n.keySize)))
		}
	case keyInt, keyUint:
		// Room for every key up front: the names point into this buffer,
		// so it must not move.
		digits := slices.Grow(ms.digits[:0], filled*20)
		for i := range filled {
			at := len(digits)
			ptr := unsafe.Add(kbase, uintptr(i)*n.keySize)
			if n.keyKind == keyInt {
				digits = strconv.AppendInt(digits, readInt(ptr, uint8(n.keySize)), 10)
			} else {
				digits = strconv.AppendUint(digits, readUint(ptr, uint8(n.keySize)), 10)
			}
			names = append(names, unsafe.String(&digits[at], len(digits)-at))
		}
		ms.digits = digits
	case keyText:
		for i := range filled {
			k := ms.keys.Index(i)
			name := ""
			if k.Kind() != reflect.Pointer || !k.IsNil() {
				text, err := k.Interface().(encoding.TextMarshaler).MarshalText()
				if err != nil {
					ms.names = names
					return b, false
				}
				name = string(text)
			}
			names = append(names, name)
		}
	}
	ms.names = names

	s := e.space()
	first := len(s.order)
	shared := 0
	if len(names) > smallMap {
		shared = len(names[0])
		for _, name := range names[1:] {
			if shared = commonPrefix(names[0], name, shared); shared == 0 {
				break
			}
		}
	}
	for i, name := range names {
		s.order = append(s.order, sortKey{keyPrefix(name[shared:]), int32(i)})
	}
	sortOrder(s.order[first:], func(x, y int32) int { return strings.Compare(names[x], names[y]) })

	open := len(b)
	e.level++
	for j := range filled {
		// Nested maps may reallocate the order scratch; index it afresh.
		idx := int(s.order[first+j].idx)
		b = append(e.comma(b), '"')
		b = appendStringTail(b, names[idx], e.html)
		b = e.colon(b)
		var ok bool
		if b, ok = e.value(b, n.elem, unsafe.Add(vbase, uintptr(idx)*n.elemSize), false, false); !ok {
			s.order = s.order[:first]
			return b, false
		}
	}
	b[open] = '{'
	s.order = s.order[:first]
	e.level--
	return e.closer(b, '}'), true
}

// ifaceToAny converts the value of non-empty interface type t at p to an
// empty interface.
func ifaceToAny(t reflect.Type, p unsafe.Pointer) any {
	type iface struct{ tab, data unsafe.Pointer }
	in := (*iface)(p)
	if in.tab == nil {
		return nil
	}
	if !itabLayoutOK {
		return reflect.NewAt(t, p).Elem().Interface()
	}
	var out any
	ef := (*eface)(unsafe.Pointer(&out))
	// The method table's second word is the dynamic type.
	ef.typ = *(*unsafe.Pointer)(unsafe.Add(in.tab, unsafe.Sizeof(uintptr(0))))
	ef.data = in.data
	return out
}

// itabLayoutOK confirms at startup that the layout ifaceToAny relies on holds
// in this Go version; if not, it goes through reflect instead.
var itabLayoutOK = func() bool {
	type iface struct{ tab, data unsafe.Pointer }
	var probe error = errBail
	var want any = errBail
	in := (*iface)(unsafe.Pointer(&probe))
	got := *(*unsafe.Pointer)(unsafe.Add(in.tab, unsafe.Sizeof(uintptr(0))))
	return got == (*eface)(unsafe.Pointer(&want)).typ
}()

var timeType = reflect.TypeFor[time.Time]()

// appendTime writes t as time.Time.MarshalJSON does, without the slice that
// method allocates: RFC 3339 with nanoseconds, quoted. The method refuses a
// year that is not four digits and a zone offset of 24 hours or more; those
// are reported false here, for encoding/json to produce the error.
func appendTime(b []byte, t *time.Time) ([]byte, bool) {
	at := len(b)
	b = append(b, '"')
	b = t.AppendFormat(b, time.RFC3339Nano)
	s := b[at+1:]
	if len(s) < 5 || s[4] != '-' {
		return b[:at], false
	}
	if last := s[len(s)-1]; last != 'Z' {
		// The offset ends the text as +hh:mm; a digit before the sign
		// means it ran longer.
		off := s[len(s)-6:]
		if off[0] >= '0' && off[0] <= '9' || (off[1]-'0')*10+(off[2]-'0') >= 24 {
			return b[:at], false
		}
	}
	return append(b, '"'), true
}
