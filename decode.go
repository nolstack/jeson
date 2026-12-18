package jeson

import (
	"errors"
	"math/bits"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// errBail means "not handled here"; Unmarshal retries with encoding/json.
var errBail = errors.New("jeson: bail")

const maxDepth = 512

type sliceHeader struct {
	data     unsafe.Pointer
	len, cap int
}

type decoder struct {
	s     string
	depth int
}

// value decodes the JSON value starting at s[i] into p. i must already be past
// any whitespace.
func (d *decoder) value(n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if i >= len(s) {
		return i, errBail
	}
	c := s[i]
	if c == 'n' {
		if !strings.HasPrefix(s[i:], "null") {
			return i, errBail
		}
		switch n.kind {
		case kPtr:
			*(*unsafe.Pointer)(p) = nil
		case kSlice:
			*(*sliceHeader)(p) = sliceHeader{}
		}
		return i + 4, nil
	}

	switch n.kind {
	case kString:
		if c != '"' {
			return i, errBail
		}
		return d.str(p, i+1)
	case kInt:
		return d.integer(n, p, i)
	case kUint:
		return d.unsigned(n, p, i)
	case kFloat64:
		return d.float(p, i, 64)
	case kFloat32:
		return d.float(p, i, 32)
	case kBool:
		if strings.HasPrefix(s[i:], "true") {
			*(*bool)(p) = true
			return i + 4, nil
		}
		if strings.HasPrefix(s[i:], "false") {
			*(*bool)(p) = false
			return i + 5, nil
		}
		return i, errBail
	case kPtr:
		pp := (*unsafe.Pointer)(p)
		if *pp == nil {
			*pp = reflect.New(n.rtype).UnsafePointer()
		}
		return d.value(n.elem, *pp, i)
	case kSlice:
		return d.slice(n, p, i)
	case kStruct:
		return d.object(n, p, i)
	}
	return i, errBail
}

func (d *decoder) slice(n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '[' {
		return i, errBail
	}
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i = d.ws(i + 1)
	h := (*sliceHeader)(p)
	if i < len(s) && s[i] == ']' {
		*h = sliceHeader{data: n.empty}
		d.depth--
		return i + 1, nil
	}

	// Start from the length this slice had last time to avoid regrowing.
	hint := int(n.hint.Load())
	want := hint
	if want == 0 {
		want = 4
	}
	*h = sliceHeader{}
	length, capacity := 0, 0
	for {
		if length == capacity {
			capacity = n.grow(p, length, want)
			want = capacity * 2
		}
		var err error
		i, err = d.value(n.elem, unsafe.Add(h.data, uintptr(length)*n.elemSize), i)
		if err != nil {
			return i, err
		}
		length++

		if i < len(s) && s[i] <= ' ' {
			i = d.ws(i)
		}
		if i >= len(s) {
			return i, errBail
		}
		switch s[i] {
		case ',':
			if i++; i < len(s) && s[i] <= ' ' {
				i = d.ws(i)
			}
		case ']':
			h.len = length
			// Rise to a longer length at once, decay toward shorter ones.
			if length > hint {
				n.hint.Store(int32(min(length, 1<<20)))
			} else if length < hint {
				n.hint.Store(int32(hint - (hint-length+7)/8))
			}
			d.depth--
			return i + 1, nil
		default:
			return i, errBail
		}
	}
}

// grow moves the slice at p into a fresh backing array holding at least want
// elements and returns the new capacity.
func (n *node) grow(p unsafe.Pointer, length, want int) int {
	k := bits.Len(uint(want - 1))
	var at reflect.Type
	if k < len(n.arrays) {
		at = n.arrays[k]
	} else {
		at = reflect.ArrayOf(1<<k, n.rtype.Elem())
	}
	arr := reflect.New(at)
	h := (*sliceHeader)(p)
	if length > 0 {
		h.len = length
		reflect.Copy(arr.Elem(), reflect.NewAt(n.rtype, p).Elem())
	}
	*h = sliceHeader{data: arr.UnsafePointer(), len: length, cap: 1 << k}
	return 1 << k
}

// str decodes a string whose opening quote is at s[i-1].
func (d *decoder) str(p unsafe.Pointer, i int) (int, error) {
	s := d.s
	j, seen := d.strEnd(i)
	if j >= len(s) {
		return j, errBail
	}
	if s[j] != '"' {
		return d.strEscaped(p, i, j)
	}
	if seen&msb != 0 && !utf8.ValidString(s[i:j]) {
		*(*string)(p) = toValidUTF8(s[i:j])
	} else {
		*(*string)(p) = strings.Clone(s[i:j])
	}
	return j + 1, nil
}

// toValidUTF8 replaces every invalid byte with U+FFFD.
func toValidUTF8(s string) string {
	b := make([]byte, 0, len(s)+8)
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		b = utf8.AppendRune(b, r)
		s = s[size:]
	}
	return string(b)
}

func (d *decoder) strEscaped(p unsafe.Pointer, start, j int) (int, error) {
	s := d.s
	end, err := d.skipString(j)
	if err != nil {
		return end, err
	}
	// Unescaping never grows a string, so the raw length bounds the result.
	buf := make([]byte, 0, end-1-start)
	buf = append(buf, s[start:j]...)
	for j < end-1 {
		if s[j] != '\\' {
			k, _ := d.strEnd(j)
			buf = append(buf, s[j:k]...)
			j = k
			continue
		}
		j++
		switch s[j] {
		case 'b':
			buf = append(buf, '\b')
		case 'f':
			buf = append(buf, '\f')
		case 'n':
			buf = append(buf, '\n')
		case 'r':
			buf = append(buf, '\r')
		case 't':
			buf = append(buf, '\t')
		case 'u':
			r, _ := hex4(s, j+1)
			j += 5
			if utf16.IsSurrogate(r) {
				low, ok := rune(0), false
				if strings.HasPrefix(s[j:], `\u`) {
					low, ok = hex4(s, j+2)
				}
				if pair := utf16.DecodeRune(r, low); ok && pair != utf8.RuneError {
					r = pair
					j += 6
				} else {
					r = utf8.RuneError
				}
			}
			buf = utf8.AppendRune(buf, r)
			continue
		default:
			buf = append(buf, s[j])
		}
		j++
	}

	// buf is not written again, so it can back the string directly.
	out := unsafe.String(unsafe.SliceData(buf), len(buf))
	if !utf8.ValidString(out) {
		out = toValidUTF8(out)
	}
	*(*string)(p) = out
	return end, nil
}

// digits accumulates up to 18 decimal digits; longer runs bail.
func (d *decoder) digits(i int) (uint64, int, bool) {
	s := d.s
	start := i
	var u uint64
	for i < len(s) {
		c := s[i] - '0'
		if c > 9 {
			break
		}
		u = u*10 + uint64(c)
		i++
	}
	n := i - start
	if n == 0 || n > 18 || (n > 1 && s[start] == '0') {
		return 0, i, false
	}
	if i < len(s) && (s[i] == '.' || s[i]|0x20 == 'e') {
		return 0, i, false
	}
	return u, i, true
}

func (d *decoder) integer(n *node, p unsafe.Pointer, i int) (int, error) {
	neg := d.s[i] == '-'
	if neg {
		i++
	}
	u, i, ok := d.digits(i)
	if !ok {
		return i, errBail
	}
	v := int64(u)
	if neg {
		v = -v
	}
	switch n.size {
	case 1:
		if v != int64(int8(v)) {
			return i, errBail
		}
		*(*int8)(p) = int8(v)
	case 2:
		if v != int64(int16(v)) {
			return i, errBail
		}
		*(*int16)(p) = int16(v)
	case 4:
		if v != int64(int32(v)) {
			return i, errBail
		}
		*(*int32)(p) = int32(v)
	default:
		*(*int64)(p) = v
	}
	return i, nil
}

func (d *decoder) unsigned(n *node, p unsafe.Pointer, i int) (int, error) {
	u, i, ok := d.digits(i)
	if !ok {
		return i, errBail
	}
	switch n.size {
	case 1:
		if u != uint64(uint8(u)) {
			return i, errBail
		}
		*(*uint8)(p) = uint8(u)
	case 2:
		if u != uint64(uint16(u)) {
			return i, errBail
		}
		*(*uint16)(p) = uint16(u)
	case 4:
		if u != uint64(uint32(u)) {
			return i, errBail
		}
		*(*uint32)(p) = uint32(u)
	default:
		*(*uint64)(p) = u
	}
	return i, nil
}

var pow10 = [...]float64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11,
	1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22,
}

func (d *decoder) float(p unsafe.Pointer, i, bitSize int) (int, error) {
	s := d.s
	start := i
	neg := s[i] == '-'
	if neg {
		i++
	}

	var mant uint64
	intStart := i
	for i < len(s) {
		c := s[i] - '0'
		if c > 9 {
			break
		}
		mant = mant*10 + uint64(c)
		i++
	}
	nd := i - intStart
	if nd == 0 || (nd > 1 && s[intStart] == '0') {
		return i, errBail
	}

	exp := 0
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		for i < len(s) {
			c := s[i] - '0'
			if c > 9 {
				break
			}
			mant = mant*10 + uint64(c)
			i++
		}
		frac := i - fracStart
		if frac == 0 {
			return i, errBail
		}
		nd += frac
		exp = -frac
	}
	if i < len(s) && s[i]|0x20 == 'e' {
		i++
		expNeg := false
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			expNeg = s[i] == '-'
			i++
		}
		expStart, e := i, 0
		for i < len(s) {
			c := s[i] - '0'
			if c > 9 {
				break
			}
			if e < 10000 {
				e = e*10 + int(c)
			}
			i++
		}
		if i == expStart {
			return i, errBail
		}
		if expNeg {
			e = -e
		}
		exp += e
	}

	// With at most 15 digits and a power of ten that float64 represents
	// exactly, a single multiply or divide is correctly rounded.
	if bitSize == 64 && nd <= 15 && exp >= -22 && exp <= 22 {
		f := float64(mant)
		if exp < 0 {
			f /= pow10[-exp]
		} else {
			f *= pow10[exp]
		}
		if neg {
			f = -f
		}
		*(*float64)(p) = f
		return i, nil
	}

	f, err := strconv.ParseFloat(s[start:i], bitSize)
	if err != nil {
		return i, errBail
	}
	if bitSize == 32 {
		*(*float32)(p) = float32(f)
	} else {
		*(*float64)(p) = f
	}
	return i, nil
}
