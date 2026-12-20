package jeson

import (
	"encoding"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/bits"
	"reflect"
	"strconv"
	"strings"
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
	s      string
	depth  int
	arrays [4]int // last []any length seen per depth, as a capacity guess

	// scratch is where escaped strings are unescaped, taken from a pool on
	// first use; box is what it came out of the pool in. See unescape.
	scratch []byte
	box     *[]byte

	// When copying is set, the validating scan also copies the input to out
	// without the whitespace between tokens: from is where the part not yet
	// copied begins. With escape set it rewrites string literals too.
	copying, escape, html, seps bool
	out                         []byte
	from                        int

	// blocks are the arrays that pointed-to values are currently being
	// carved from, for the pointer types met most recently.
	blocks    [4]block
	nextBlock int

	// For a Decoder reading a stream: s[memoAt:memoEnd] is a member without
	// a field that was already found valid and is stepped over, and
	// shortAt is set to where such a member starts when the input ends
	// inside it. See decoder.object.
	memoAt, memoEnd int
	shortAt         int

	// floats is where numbers decoded into interfaces are kept; see
	// boxFloat. strs is where short strings are copied; see keep.
	floats []float64
	strs   []byte
	kept   int

	// spaced selects the whitespace skipping for input indented with
	// spaces; see spacedLayout.
	spaced bool
}

// keep returns a copy of a string read from the input.
//
// The first few strings of a call are copied one by one, a small document
// gaining nothing from more: short values through a table of values seen
// before, which returns a repeated one with no allocation. Past those, short
// strings are copied into shared arrays of up to 8 KiB, one allocation for
// many of them. A string keeps the array it is in alive, so the arrays stay
// small and long strings get memory of their own.
func (d *decoder) keep(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	if n <= valueMaxLen && d.kept < keepFirst {
		d.kept++
		return internValue(s)
	}
	if n > keepMax || d.kept < keepFirst {
		d.kept++
		return strings.Clone(s)
	}
	if cap(d.strs)-len(d.strs) < n {
		// The strings kept never add up to more than the input, which
		// bounds the array for a short one. The memory is not cleared:
		// only bytes copied in are ever seen.
		d.strs = outputBuffer(max(min(max(2*cap(d.strs), 1024), keepArray, len(d.s)), n))
	}
	at := len(d.strs)
	d.strs = append(d.strs, s...)
	return unsafe.String(&d.strs[at], n)
}

const (
	keepFirst = 32      // strings copied one by one before arrays are used
	keepMax   = 512     // longest string copied into a shared array
	keepArray = 8 << 10 // largest shared array
)

// value decodes the JSON value starting at s[i] into p. i must already be past
// any whitespace.
func (d *decoder) value(n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if i >= len(s) {
		return i, errBail
	}
	c := s[i]
	if c == 'n' {
		switch n.kind {
		case kUnmarshaler, kRaw, kQuoted:
			// These see the null themselves.
		case kUnsupported:
			return i, errBail
		default:
			return d.null(n, p, i)
		}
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
			*pp = d.alloc(n)
		}
		return d.value(n.elem, *pp, i)
	case kSlice:
		return d.slice(n, p, i)
	case kStruct:
		return d.object(n, p, i)
	case kArray:
		return d.array(n, p, i)
	case kBytes:
		if c == '[' {
			return d.slice(n, p, i)
		}
		if c != '"' {
			return i, errBail
		}
		return d.bytes(p, i+1)
	case kMapStrAny:
		if c != '{' {
			return i, errBail
		}
		mp := (*map[string]any)(p)
		if *mp == nil {
			*mp = map[string]any{}
		}
		return d.anyObject(*mp, i+1)
	case kMapStrStr:
		return d.mapStrStr(p, i)
	case kMapTyped:
		return d.mapTyped(n, p, i)
	case kMap:
		return d.mapReflect(n, p, i)
	case kAny:
		return d.iface(p, i)
	case kIface:
		// An interface with methods can only be decoded through a non-nil
		// pointer it already holds.
		cur := ifaceToAny(n.rtype, p)
		if !holdsPointer(cur) {
			return i, errBail
		}
		target := (*eface)(unsafe.Pointer(&cur))
		root := lookup(target.typ, cur)
		if root == nil {
			return i, errBail
		}
		return d.value(root, target.data, i)
	case kNumber:
		return d.jsonNumber(p, i)
	case kRaw:
		end, err := d.skip(i)
		if err != nil {
			return end, err
		}
		bp := (*[]byte)(p)
		*bp = append((*bp)[:0], s[i:end]...)
		return end, nil
	case kUnmarshaler:
		end, err := d.skip(i)
		if err != nil {
			return end, err
		}
		// Hand over the caller's own bytes, capped so an append cannot
		// overwrite what follows.
		raw := unsafe.Slice(unsafe.StringData(s), len(s))[i:end:end]
		u := reflect.NewAt(n.rtype, p).Interface().(json.Unmarshaler)
		if u.UnmarshalJSON(raw) != nil {
			return i, errBail
		}
		return end, nil
	case kTextUnmarshaler:
		if c != '"' {
			return i, errBail
		}
		out, end, _, err := d.text(i + 1)
		if err != nil {
			return end, err
		}
		u := reflect.NewAt(n.rtype, p).Interface().(encoding.TextUnmarshaler)
		if u.UnmarshalText([]byte(out)) != nil {
			return i, errBail
		}
		return end, nil
	case kQuoted:
		if c == 'n' {
			return d.value(n.elem, p, i)
		}
		if c != '"' {
			return i, errBail
		}
		out, end, _, err := d.text(i + 1)
		if err != nil {
			return end, err
		}
		sub := decoder{s: out}
		if e, err := sub.value(n.elem, p, 0); err != nil || e != len(out) {
			return i, errBail
		}
		return end, nil
	}
	return i, errBail
}

// block is a run of values of one pointer type allocated together.
type block struct {
	node  *node
	base  unsafe.Pointer
	used  int
	count int
	step  int // index into node.blocks of the next array to allocate
}

// alloc returns zeroed memory for one value that a pointer of type n points
// to. Values of a type that recurs within one input are carved out of small
// shared arrays, doubling from one up to blockMax, instead of being allocated
// one by one. The first value of a type always stands alone, so a type seen
// once costs nothing extra; the price is that values sharing an array are
// freed together.
func (d *decoder) alloc(n *node) unsafe.Pointer {
	if n.blocks[0] == nil {
		return reflect.New(n.rtype).UnsafePointer()
	}
	var b *block
	for k := range d.blocks {
		if d.blocks[k].node == n {
			b = &d.blocks[k]
			break
		}
	}
	if b == nil {
		b = &d.blocks[d.nextBlock]
		d.nextBlock = (d.nextBlock + 1) % len(d.blocks)
		*b = block{node: n}
	}
	if b.used == b.count {
		b.base = reflect.New(n.blocks[b.step]).UnsafePointer()
		b.used, b.count = 0, 1<<b.step
		if b.step+1 < len(n.blocks) && n.blocks[b.step+1] != nil {
			b.step++
		}
	}
	ptr := unsafe.Add(b.base, uintptr(b.used)*n.elemSize)
	b.used++
	return ptr
}

func (d *decoder) null(n *node, p unsafe.Pointer, i int) (int, error) {
	if !strings.HasPrefix(d.s[i:], "null") {
		return i, errBail
	}
	switch n.kind {
	case kPtr, kMap, kMapStrAny, kMapStrStr, kMapTyped:
		*(*unsafe.Pointer)(p) = nil
	case kSlice, kBytes:
		*(*sliceHeader)(p) = sliceHeader{}
	case kAny:
		if holdsPointer(*(*any)(p)) {
			return i, errBail
		}
		*(*any)(p) = nil
	case kIface:
		if holdsPointer(ifaceToAny(n.rtype, p)) {
			return i, errBail
		}
		*(*[2]unsafe.Pointer)(p) = [2]unsafe.Pointer{}
	case kTextUnmarshaler:
		// UnmarshalText is not called for null; the value is cleared the
		// way its underlying kind would be.
		switch n.rtype.Kind() {
		case reflect.Slice:
			*(*sliceHeader)(p) = sliceHeader{}
		case reflect.Map:
			*(*unsafe.Pointer)(p) = nil
		}
	}
	return i + 4, nil
}

func holdsPointer(v any) bool {
	if v == nil {
		return false
	}
	rv := reflect.ValueOf(v)
	return rv.Kind() == reflect.Pointer && !rv.IsNil()
}

// iface decodes into an empty interface. A non-nil pointer already stored in
// it is decoded into; anything else is replaced by a generic value.
func (d *decoder) iface(p unsafe.Pointer, i int) (int, error) {
	ip := (*any)(p)
	if holdsPointer(*ip) {
		root := lookup((*eface)(p).typ, *ip)
		if root == nil {
			return i, errBail
		}
		return d.value(root, (*eface)(p).data, i)
	}
	v, end, err := d.any(i)
	if err != nil {
		return end, err
	}
	*ip = v
	return end, nil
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
		if h.data == nil {
			h.data = n.empty
		}
		h.len = 0
		d.depth--
		return i + 1, nil
	}

	// Start from the length slices of this type had lately, to avoid
	// regrowing.
	hint := int(n.hint.Load())
	want := hint
	if want == 0 {
		want = 4
	}
	// Like encoding/json, an existing backing array is reused and its
	// elements are decoded into without being cleared first.
	length, capacity := 0, h.cap
	if h.data == nil {
		capacity = 0
	} else if capacity > 0 {
		want = capacity * 2
	}
	h.len = 0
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
			// Rise to a longer length at once and decay toward shorter
			// ones slowly, as varying lengths are best served by the
			// longer; but after a slice that used under a quarter of its
			// array and left more than 4 KiB unused, drop to its length,
			// so that one long slice among short ones, as in geometry,
			// does not leave the next many with long arrays.
			next := length
			switch {
			case length < hint/4 && uintptr(hint-length)*n.elemSize > 4<<10:
				next = length
			case length < hint:
				next = hint - (hint-length+7)/8
			}
			if next != hint {
				n.hint.Store(int32(min(next, 1<<20)))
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

// array fills a fixed-size array: extra input elements are validated and
// dropped, missing ones leave zero values.
func (d *decoder) array(n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '[' {
		return i, errBail
	}
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i = d.ws(i + 1)
	if i >= len(s) {
		return i, errBail
	}
	k := 0
	if s[i] == ']' {
		i++
	} else {
		for {
			var err error
			if k < n.length {
				i, err = d.value(n.elem, unsafe.Add(p, uintptr(k)*n.elemSize), i)
			} else {
				i, err = d.skip(i)
			}
			if err != nil {
				return i, err
			}
			k++
			i = d.ws(i)
			if i >= len(s) {
				return i, errBail
			}
			if s[i] == ']' {
				i++
				break
			}
			if s[i] != ',' {
				return i, errBail
			}
			i = d.ws(i + 1)
		}
	}
	if k < n.length {
		av := reflect.NewAt(n.rtype, p).Elem()
		for ; k < n.length; k++ {
			av.Index(k).SetZero()
		}
	}
	d.depth--
	return i, nil
}

// bytes decodes a base64 string whose opening quote is at s[i-1].
func (d *decoder) bytes(p unsafe.Pointer, i int) (int, error) {
	out, end, _, err := d.text(i)
	if err != nil {
		return end, err
	}
	b := make([]byte, base64.StdEncoding.DecodedLen(len(out)))
	n, err := base64.StdEncoding.Decode(b, unsafe.Slice(unsafe.StringData(out), len(out)))
	if err != nil {
		return i, errBail
	}
	*(*[]byte)(p) = b[:n]
	return end, nil
}

func (d *decoder) jsonNumber(p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '"' {
		end, err := d.skipNumber(i)
		if err != nil {
			return end, err
		}
		*(*string)(p) = strings.Clone(s[i:end])
		return end, nil
	}
	out, end, raw, err := d.text(i + 1)
	if err != nil {
		return end, err
	}
	sub := decoder{s: out}
	if out == "" {
		return i, errBail
	}
	if e, err := sub.skipNumber(0); err != nil || e != len(out) {
		return i, errBail
	}
	if raw {
		out = strings.Clone(out)
	}
	*(*string)(p) = out
	return end, nil
}

// text decodes the string whose opening quote is at s[i-1]. raw reports that
// out is a slice of the input, which the caller must copy before keeping.
func (d *decoder) text(i int) (out string, end int, raw bool, err error) {
	s := d.s
	j, seen := d.strEnd(i)
	if j >= len(s) {
		return "", j, false, errBail
	}
	if s[j] != '"' {
		out, end, err = d.unescape(i, j, seen)
		return out, end, false, err
	}
	if seen&msb != 0 && !validUTF8(s[i:j]) {
		return toValidUTF8(s[i:j]), j + 1, false, nil
	}
	return s[i:j], j + 1, true, nil
}

// str decodes a string whose opening quote is at s[i-1] into p.
func (d *decoder) str(p unsafe.Pointer, i int) (int, error) {
	out, end, raw, err := d.text(i)
	if err != nil {
		return end, err
	}
	if raw {
		out = d.keep(out)
	}
	*(*string)(p) = out
	return end, nil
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

// eightDigitsAt reports whether all eight bytes of w are ASCII digits: adding
// 0x46 carries out of any byte above '9', subtracting '0' borrows out of any
// byte below it.
func eightDigitsAt(w uint64) bool {
	return ((w+0x4646464646464646)|(w-0x3030303030303030))&msb == 0
}

// eightDigitsValue returns the number written by the eight ASCII digits of w,
// the first in the lowest byte. The three multiplies fold the digit values
// pairwise into one number.
func eightDigitsValue(w uint64) uint64 {
	w -= 0x3030303030303030
	w = (w * 10) + (w >> 8)
	return (((w & 0x000000FF000000FF) * 0x000F424000000064) + (((w >> 16) & 0x000000FF000000FF) * 0x0000271000000001)) >> 32
}

// digits reads an unsigned decimal integer, rejecting leading zeros, fractions,
// exponents and values beyond uint64.
func (d *decoder) digits(i int) (uint64, int, bool) {
	s := d.s
	start := i
	var u uint64
	// Eight digits at a time while there are that many.
	for i+8 <= len(s) {
		w := load64(s, i)
		if !eightDigitsAt(w) {
			break
		}
		u = u*100000000 + eightDigitsValue(w)
		i += 8
	}
	for i < len(s) {
		c := s[i] - '0'
		if c > 9 {
			break
		}
		u = u*10 + uint64(c)
		i++
	}
	n := i - start
	if n == 0 || (n > 1 && s[start] == '0') {
		return 0, i, false
	}
	if i < len(s) && (s[i] == '.' || s[i]|0x20 == 'e') {
		return 0, i, false
	}
	if n >= 20 {
		// Only here can the accumulation above have wrapped.
		v, err := strconv.ParseUint(s[start:i], 10, 64)
		if err != nil {
			return 0, i, false
		}
		u = v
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
	var v int64
	if neg {
		if u > 1<<63 {
			return i, errBail
		}
		v = -int64(u)
	} else {
		if u >= 1<<63 {
			return i, errBail
		}
		v = int64(u)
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
	f, end, ok := d.number(i, bitSize)
	if !ok {
		return end, errBail
	}
	if bitSize == 32 {
		*(*float32)(p) = float32(f)
	} else {
		*(*float64)(p) = f
	}
	return end, nil
}

// significantDigits counts the mantissa digits of a number, leaving out
// leading zeros.
func significantDigits(num string) int {
	n := 0
	for i := 0; i < len(num); i++ {
		c := num[i]
		if c|0x20 == 'e' {
			break
		}
		if c < '0' || c > '9' || (n == 0 && c == '0') {
			continue
		}
		n++
	}
	return n
}

// number parses the JSON number at s[i] as a float of the given size.
func (d *decoder) number(i, bitSize int) (float64, int, bool) {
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
		return 0, i, false
	}

	exp := 0
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		// Fractions are often long: eight digits at a time first.
		for i+8 <= len(s) {
			w := load64(s, i)
			if eightDigitsAt(w) {
				mant = mant*100000000 + eightDigitsValue(w)
				i += 8
				continue
			}
			break
		}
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
			return 0, i, false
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
			return 0, i, false
		}
		if expNeg {
			e = -e
		}
		exp += e
	}

	// With a mantissa and a power of ten that float64 both represent exactly,
	// a single multiply or divide is correctly rounded. The mantissa read
	// above is exact unless it overflowed, which takes more than 19 digits
	// not counting leading zeros.
	if bitSize == 64 && mant <= 1<<53 && exp >= -22 && exp <= 22 &&
		(nd <= 19 || significantDigits(s[start:i]) <= 19) {
		f := float64(mant)
		if exp < 0 {
			f /= pow10[-exp]
		} else {
			f *= pow10[exp]
		}
		if neg {
			f = -f
		}
		return f, i, true
	}

	// Next, exact integer arithmetic, for the sixteen and seventeen digit
	// numbers that a float64 prints as.
	if bitSize == 64 && (nd <= 19 || significantDigits(s[start:i]) <= 19) {
		f, ok := productFloat(mant, exp)
		if !ok {
			f, ok = exactFloat(mant, exp)
		}
		if ok {
			if neg {
				f = -f
			}
			return f, i, true
		}
	}

	f, err := strconv.ParseFloat(s[start:i], bitSize)
	return f, i, err == nil
}
