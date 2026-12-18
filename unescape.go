package jeson

import (
	"encoding/binary"
	"math/bits"
	"strings"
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

// unescapeExact decodes a string that starts at start and has its first
// escape at j, into a buffer sized by first scanning to the closing quote.
func (d *decoder) unescapeExact(start, j int) (string, int, error) {
	s := d.s
	end, err := d.skipString(j)
	if err != nil {
		return "", end, err
	}
	// Unescaping never grows a string, so the raw length bounds the result:
	// every write below lands at or before the position it was read from.
	last := end - 1
	buf := make([]byte, last-start)
	o := copy(buf, s[start:j])
	for j < last {
		// A stretch without escapes is copied a word at a time, the last
		// word counted only up to the backslash in it.
		for j+8 <= last {
			w := load64(s, j)
			binary.LittleEndian.PutUint64(buf[o:], w)
			b := w ^ (lsb * '\\')
			if m := (b - lsb) &^ b & msb; m != 0 {
				k := bits.TrailingZeros64(m) >> 3
				j, o = j+k, o+k
				break
			}
			j, o = j+8, o+8
		}
		// Escapes, which often come several in a row, and the plain bytes
		// of a tail shorter than a word.
		for j < last {
			c := s[j]
			if c != '\\' {
				if j+8 <= last {
					break
				}
				buf[o] = c
				j, o = j+1, o+1
				continue
			}
			if e := unescapes[s[j+1]]; e != unescapeU {
				buf[o] = e
				j, o = j+2, o+1
				continue
			}
			r, _ := hex4(s, j+2)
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
			o += utf8.EncodeRune(buf[o:], r)
		}
	}

	// buf is not written again, so it can back the string directly.
	out := unsafe.String(unsafe.SliceData(buf), o)
	if !utf8.ValidString(out) {
		out = toValidUTF8(out)
	}
	return out, end, nil
}
