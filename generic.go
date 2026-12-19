package jeson

import (
	"encoding"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unsafe"
)

// any decodes the value at s[i] into its generic Go form. i must be in range.
func (d *decoder) any(i int) (any, int, error) {
	s := d.s
	switch c := s[i]; {
	case c == '"':
		out, end, raw, err := d.text(i + 1)
		if err != nil {
			return nil, end, err
		}
		if raw {
			out = d.keep(out)
		}
		return out, end, nil
	case c == '{':
		return d.anyNewObject(i + 1)
	case c == '[':
		return d.anyArray(i + 1)
	case c == 't':
		if strings.HasPrefix(s[i:], "true") {
			return true, i + 4, nil
		}
	case c == 'f':
		if strings.HasPrefix(s[i:], "false") {
			return false, i + 5, nil
		}
	case c == 'n':
		if strings.HasPrefix(s[i:], "null") {
			return nil, i + 4, nil
		}
	case c == '-' || c-'0' <= 9:
		if f, end, ok := d.number(i, 64); ok {
			return d.boxFloat(f), end, nil
		}
	}
	return nil, i, errBail
}

// boxFloat returns f in an interface. Converting a float64 to an interface
// allocates eight bytes for each value; here the values share arrays of up to
// 256 instead, one allocation for many numbers. An interface cannot change
// the value it holds, so sharing is safe; an array is freed once none of its
// values is referenced.
func (d *decoder) boxFloat(f float64) any {
	if math.Float64bits(f) == 0 {
		// Zero needs no memory of its own.
		return f
	}
	if len(d.floats) == cap(d.floats) {
		// Each number takes at least two bytes of input with its comma.
		d.floats = make([]float64, 0, max(min(max(2*cap(d.floats), 16), 256, len(d.s)/2), 1))
	}
	d.floats = append(d.floats, f)
	var v any
	e := (*eface)(unsafe.Pointer(&v))
	e.typ, e.data = typFloat64, unsafe.Pointer(&d.floats[len(d.floats)-1])
	return v
}

// anyNewObject decodes an object whose brace is at s[i-1] into a new map,
// sized from what an object with the same first key held last time.
func (d *decoder) anyNewObject(i int) (any, int, error) {
	s := d.s
	if d.depth++; d.depth > maxDepth {
		return nil, i, errBail
	}
	i = d.ws(i)
	if i < len(s) && s[i] == '}' {
		d.depth--
		return map[string]any{}, i + 1, nil
	}
	key, end, err := d.key(i)
	if err != nil {
		return nil, end, err
	}
	size := &objectSizes[hashKey(key)%uint64(len(objectSizes))]
	hint := size.Load()
	m := make(map[string]any, hint)
	end, err = d.anyMembers(m, key, end)
	if n := uint32(min(len(m), 1<<16)); err == nil && n != hint {
		size.Store(n)
	}
	return m, end, err
}

// anyObject decodes the members of an object whose brace is at s[i-1] into m.
func (d *decoder) anyObject(m map[string]any, i int) (int, error) {
	s := d.s
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i = d.ws(i)
	if i < len(s) && s[i] == '}' {
		d.depth--
		return i + 1, nil
	}
	key, end, err := d.key(i)
	if err != nil {
		return end, err
	}
	return d.anyMembers(m, key, end)
}

// anyMembers decodes the value for key at s[i] and every member after it.
func (d *decoder) anyMembers(m map[string]any, key string, i int) (int, error) {
	s := d.s
	for {
		v, end, err := d.any(i)
		if err != nil {
			return end, err
		}
		m[key] = v

		i = d.ws(end)
		if i >= len(s) {
			return i, errBail
		}
		switch s[i] {
		case ',':
			if key, i, err = d.key(d.ws(i + 1)); err != nil {
				return i, err
			}
		case '}':
			d.depth--
			return i + 1, nil
		default:
			return i, errBail
		}
	}
}

// key reads an object key at s[i] and its colon, returning a string safe to
// keep and the index of the value.
func (d *decoder) key(i int) (string, int, error) {
	s := d.s
	if i >= len(s) || s[i] != '"' {
		return "", i, errBail
	}
	key, end, raw, err := d.text(i + 1)
	if err != nil {
		return "", end, err
	}
	if raw {
		key = intern(key)
	}
	i = d.ws(end)
	if i >= len(s) || s[i] != ':' {
		return "", i, errBail
	}
	if i = d.ws(i + 1); i >= len(s) {
		return "", i, errBail
	}
	return key, i, nil
}

func (d *decoder) anyArray(i int) (any, int, error) {
	s := d.s
	if d.depth++; d.depth > maxDepth {
		return nil, i, errBail
	}
	i = d.ws(i)
	if i < len(s) && s[i] == ']' {
		d.depth--
		return []any{}, i + 1, nil
	}
	// Sibling arrays at one depth tend to share a length.
	hint := &d.arrays[d.depth&(len(d.arrays)-1)]
	out := make([]any, 0, max(*hint, 4))
	for {
		if i >= len(s) {
			return nil, i, errBail
		}
		v, end, err := d.any(i)
		if err != nil {
			return nil, end, err
		}
		out = append(out, v)

		i = d.ws(end)
		if i >= len(s) {
			return nil, i, errBail
		}
		switch s[i] {
		case ',':
			i = d.ws(i + 1)
		case ']':
			*hint = len(out)
			d.depth--
			return out, i + 1, nil
		default:
			return nil, i, errBail
		}
	}
}

// mapOf decodes into a map[string]V without reflection. It is only valid for
// nodes whose Go type is exactly map[string]V.
func mapOf[V any](d *decoder, n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '{' {
		return i, errBail
	}
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	mp := (*map[string]V)(p)
	if *mp == nil {
		*mp = map[string]V{}
	}
	m := *mp
	i = d.ws(i + 1)
	if i < len(s) && s[i] == '}' {
		d.depth--
		return i + 1, nil
	}
	slot := new(V)
	for {
		key, end, err := d.key(i)
		if err != nil {
			return end, err
		}
		var zero V
		*slot = zero
		if i, err = d.value(n.elem, unsafe.Pointer(slot), end); err != nil {
			return i, err
		}
		m[key] = *slot

		i = d.ws(i)
		if i >= len(s) {
			return i, errBail
		}
		switch s[i] {
		case ',':
			i = d.ws(i + 1)
		case '}':
			d.depth--
			return i + 1, nil
		default:
			return i, errBail
		}
	}
}

// typedMaps lists the map types that get a reflection-free decoder.
var typedMaps = map[reflect.Type]uint8{
	reflect.TypeFor[map[string]int]():      1,
	reflect.TypeFor[map[string]int32]():    2,
	reflect.TypeFor[map[string]int64]():    3,
	reflect.TypeFor[map[string]uint64]():   4,
	reflect.TypeFor[map[string]float64]():  5,
	reflect.TypeFor[map[string]bool]():     6,
	reflect.TypeFor[map[string][]string](): 7,
	reflect.TypeFor[map[string][]any]():    8,
}

// mapTyped dispatches on the id from typedMaps. The calls are direct on
// purpose: calling through a func value would move the decoder to the heap.
func (d *decoder) mapTyped(n *node, p unsafe.Pointer, i int) (int, error) {
	switch n.size {
	case 1:
		return mapOf[int](d, n, p, i)
	case 2:
		return mapOf[int32](d, n, p, i)
	case 3:
		return mapOf[int64](d, n, p, i)
	case 4:
		return mapOf[uint64](d, n, p, i)
	case 5:
		return mapOf[float64](d, n, p, i)
	case 6:
		return mapOf[bool](d, n, p, i)
	case 7:
		return mapOf[[]string](d, n, p, i)
	case 8:
		return mapOf[[]any](d, n, p, i)
	}
	return i, errBail
}

func (d *decoder) mapStrStr(p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '{' {
		return i, errBail
	}
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	mp := (*map[string]string)(p)
	if *mp == nil {
		*mp = map[string]string{}
	}
	m := *mp
	i = d.ws(i + 1)
	if i < len(s) && s[i] == '}' {
		d.depth--
		return i + 1, nil
	}
	for {
		key, end, err := d.key(i)
		if err != nil {
			return end, err
		}
		i = end
		switch {
		case s[i] == '"':
			out, end, raw, err := d.text(i + 1)
			if err != nil {
				return end, err
			}
			if raw {
				out = d.keep(out)
			}
			m[key] = out
			i = end
		case strings.HasPrefix(s[i:], "null"):
			m[key] = ""
			i += 4
		default:
			return i, errBail
		}

		i = d.ws(i)
		if i >= len(s) {
			return i, errBail
		}
		switch s[i] {
		case ',':
			i = d.ws(i + 1)
		case '}':
			d.depth--
			return i + 1, nil
		default:
			return i, errBail
		}
	}
}

// mapReflect decodes into any other map type. Each value starts from zero and
// is stored over whatever the key held before.
func (d *decoder) mapReflect(n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '{' {
		return i, errBail
	}
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	mv := reflect.NewAt(n.rtype, p).Elem()
	if mv.IsNil() {
		mv.Set(reflect.MakeMap(n.rtype))
	}
	i = d.ws(i + 1)
	if i < len(s) && s[i] == '}' {
		d.depth--
		return i + 1, nil
	}
	// One slot each for the key and the value serves every entry: setting
	// a map entry copies both into the map.
	slot, kslot := reflect.New(n.rtype.Elem()), reflect.New(n.rtype.Key())
	for {
		key, end, err := d.key(i)
		if err != nil {
			return end, err
		}
		kv, ok := n.mapKey(key, kslot)
		if !ok {
			return i, errBail
		}
		slot.Elem().SetZero()
		if i, err = d.value(n.elem, slot.UnsafePointer(), end); err != nil {
			return i, err
		}
		mv.SetMapIndex(kv, slot.Elem())

		i = d.ws(i)
		if i >= len(s) {
			return i, errBail
		}
		switch s[i] {
		case ',':
			i = d.ws(i + 1)
		case '}':
			d.depth--
			return i + 1, nil
		default:
			return i, errBail
		}
	}
}

func (n *node) mapKey(key string, slot reflect.Value) (reflect.Value, bool) {
	kv := slot.Elem()
	switch n.keyKind {
	case keyText:
		kv.SetZero()
		if slot.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(key)) != nil {
			return kv, false
		}
		return kv, true
	case keyInt:
		v, err := strconv.ParseInt(key, 10, 64)
		if err != nil || kv.OverflowInt(v) {
			return kv, false
		}
		kv.SetInt(v)
		return kv, true
	case keyUint:
		v, err := strconv.ParseUint(key, 10, 64)
		if err != nil || kv.OverflowUint(v) {
			return kv, false
		}
		kv.SetUint(v)
		return kv, true
	}
	kv.SetString(key)
	return kv, true
}
