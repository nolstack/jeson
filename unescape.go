package jeson

import (
	"encoding/binary"
	"math/bits"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// unescapes maps the character after a backslash to the byte it stands for.
// 'u' maps to unescapeU, which no escape stands for; characters that are not
// escapes map to zero.
var unescapes = [256]byte{
	'"': '"', '\\': '\\', '/': '/',
	'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t',
	'u': unescapeU,
}

const unescapeU = 1

// unescapeBuffers holds unescape buffers between calls.
var unescapeBuffers sync.Pool

// maxScratch is the largest unescape buffer kept for reuse.
const maxScratch = 64 << 10

// release gives the unescape buffer back. Nothing decoded points into it:
// unescape copies each string out.
func (d *decoder) release() {
	if d.box == nil {
		return
	}
	if cap(d.scratch) <= maxScratch {
		*d.box = d.scratch[:0]
		unescapeBuffers.Put(d.box)
	}
	d.box, d.scratch = nil, nil
}

// unescape decodes a string that starts at start and has its first escape or
// control byte at j. It reads the string once: plain stretches are copied a
// word at a time, escapes are checked and decoded as they come, and the result
// is copied out of a reused buffer into a string of its exact length.
//
// seen has high bits set if s[start:j] may hold a non-ASCII byte.
func (d *decoder) unescape(start, j int, seen uint64) (string, int, error) {
	s := d.s
	if d.box == nil {
		if d.box, _ = unescapeBuffers.Get().(*[]byte); d.box == nil {
			d.box = new([]byte)
		}
		d.scratch = *d.box
	}
	buf := append(d.scratch[:0], s[start:j]...)
	for {
		// A stretch with nothing to decode, a word at a time. The whole
		// word is stored and the length then cut back to before the byte
		// that ends the stretch. Escapes often follow one another, and the
		// stretch is then skipped.
		for j+8 <= len(s) && s[j] != '\\' {
			w := load64(s, j)
			if cap(buf)-len(buf) < 8 {
				buf = slices.Grow(buf, 8)
			}
			o := len(buf)
			binary.LittleEndian.PutUint64(buf[o:o+8], w)
			m := stringMask(w)
			if m == 0 {
				seen |= w
				buf, j = buf[:o+8], j+8
				continue
			}
			k := bits.TrailingZeros64(m) >> 3
			seen |= w & (1<<(8*k) - 1)
			buf, j = buf[:o+k], j+k
			break
		}
		if j >= len(s) {
			d.scratch = buf
			return "", j, errShort
		}
		c := s[j]
		if c == '"' {
			break
		}
		if c < 0x20 {
			d.scratch = buf
			return "", j, errBail
		}
		if c != '\\' {
			// Fewer than eight bytes of input are left.
			buf = append(buf, c)
			seen |= uint64(c)
			j++
			continue
		}
		if j+1 >= len(s) {
			d.scratch = buf
			return "", j, errShort
		}
		e := unescapes[s[j+1]]
		if e == 0 {
			d.scratch = buf
			return "", j, errBail
		}
		if e != unescapeU {
			buf = append(buf, e)
			j += 2
			continue
		}
		r, ok := hex4(s, j+2)
		if !ok {
			d.scratch = buf
			return "", j, hexFault(s, j+2)
		}
		j += 6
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
	}
	d.scratch = buf

	if seen&msb != 0 && !validUTF8(unsafe.String(unsafe.SliceData(buf), len(buf))) {
		return toValidUTF8(unsafe.String(unsafe.SliceData(buf), len(buf))), j + 1, nil
	}
	return d.keep(unsafe.String(unsafe.SliceData(buf), len(buf))), j + 1, nil
}

// hexFault tells a \u escape cut off by the end of the input, whose digits
// are valid as far as they go, from a malformed one.
func hexFault(s string, i int) error {
	for k := i; k < i+4; k++ {
		if k >= len(s) {
			return errShort
		}
		if !isHex(s[k]) {
			break
		}
	}
	return errBail
}
