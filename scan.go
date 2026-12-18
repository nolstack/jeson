package jeson

import (
	"errors"
	"math/bits"
	"strings"
)

const (
	lsb = 0x0101010101010101
	msb = 0x8080808080808080
)

// errShort is a bail caused by running out of input: what is there so far is
// a valid beginning. A stream reader uses it to decide to wait for more data
// instead of reporting an error. Everywhere else it is just a bail.
var errShort = errors.New("jeson: input ends early")

// fail classifies a failure at index i: past the end means the input stopped
// early, anything else means the byte there is wrong.
func (d *decoder) fail(i int) error {
	if i >= len(d.s) {
		return errShort
	}
	return errBail
}

// load64 reads eight bytes as a little-endian word on any architecture; the
// compiler fuses the byte loads into a single load where it can.
func load64(s string, i int) uint64 {
	b := s[i : i+8]
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
		uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56
}

func (d *decoder) ws(i int) int {
	s := d.s
	for i < len(s) {
		c := s[i]
		if c != ' ' && c != '\n' && c != '\t' && c != '\r' {
			break
		}
		i++
	}
	return i
}

// strEnd returns the index of the first quote, backslash or control byte at or
// after i, or len(s) if there is none. The second result has its high bits set
// if a non-ASCII byte may precede that index; it can report false positives.
func (d *decoder) strEnd(i int) (int, uint64) {
	s := d.s
	var seen uint64
	for i+8 <= len(s) {
		w := load64(s, i)
		seen |= w
		q := w ^ (lsb * '"')
		b := w ^ (lsb * '\\')
		if m := ((q-lsb)&^q | (b-lsb)&^b | (w-lsb*0x20)&^w) & msb; m != 0 {
			return i + bits.TrailingZeros64(m)>>3, seen
		}
		i += 8
	}
	for i < len(s) {
		c := s[i]
		if c == '"' || c == '\\' || c < 0x20 {
			break
		}
		seen |= uint64(c)
		i++
	}
	return i, seen
}

func hex4(s string, i int) (rune, bool) {
	if i+4 > len(s) {
		return 0, false
	}
	var r rune
	for _, c := range []byte(s[i : i+4]) {
		switch {
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return 0, false
		}
		r = r<<4 | rune(c)
	}
	return r, true
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// literal checks for word at s[i]. A cut-off word that matches as far as the
// input goes is short rather than wrong.
func (d *decoder) literal(i int, word string) (int, error) {
	rest := d.s[i:]
	if strings.HasPrefix(rest, word) {
		return i + len(word), nil
	}
	if len(rest) < len(word) && strings.HasPrefix(word, rest) {
		return i, errShort
	}
	return i, errBail
}

// skip validates one value starting at s[i] and returns the index after it.
func (d *decoder) skip(i int) (int, error) {
	s := d.s
	if i >= len(s) {
		return i, errShort
	}
	switch c := s[i]; {
	case c == '"':
		return d.skipString(i + 1)
	case c == '{':
		return d.skipObject(i + 1)
	case c == '[':
		return d.skipArray(i + 1)
	case c == 't':
		return d.literal(i, "true")
	case c == 'f':
		return d.literal(i, "false")
	case c == 'n':
		return d.literal(i, "null")
	case c == '-' || c-'0' <= 9:
		return d.skipNumber(i)
	}
	return i, errBail
}

// skipString validates a string whose opening quote is at s[i-1].
func (d *decoder) skipString(i int) (int, error) {
	s := d.s
	for {
		i, _ = d.strEnd(i)
		if i >= len(s) {
			return i, errShort
		}
		if s[i] < 0x20 {
			return i, errBail
		}
		if s[i] == '"' {
			return i + 1, nil
		}
		if i+1 >= len(s) {
			return i, errShort
		}
		switch s[i+1] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i += 2
		case 'u':
			if _, ok := hex4(s, i+2); !ok {
				// Short only if every digit present so far is valid.
				for k := i + 2; k < i+6; k++ {
					if k >= len(s) {
						return i, errShort
					}
					if !isHex(s[k]) {
						break
					}
				}
				return i, errBail
			}
			i += 6
		default:
			return i, errBail
		}
	}
}

func (d *decoder) skipNumber(i int) (int, error) {
	s := d.s
	if s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return i, errShort
	}
	switch c := s[i]; {
	case c == '0':
		i++
	case c-'1' <= 8:
		i = digitsEnd(s, i)
	default:
		return i, errBail
	}
	if i < len(s) && s[i] == '.' {
		end := digitsEnd(s, i+1)
		if end == i+1 {
			return end, d.fail(end)
		}
		i = end
	}
	if i < len(s) && s[i]|0x20 == 'e' {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		end := digitsEnd(s, i)
		if end == i {
			return end, d.fail(end)
		}
		i = end
	}
	return i, nil
}

func digitsEnd(s string, i int) int {
	for i < len(s) && s[i]-'0' <= 9 {
		i++
	}
	return i
}

// skipObject validates an object whose opening brace is at s[i-1].
func (d *decoder) skipObject(i int) (int, error) {
	s := d.s
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i = d.ws(i)
	if i < len(s) && s[i] == '}' {
		d.depth--
		return i + 1, nil
	}
	for {
		if i >= len(s) || s[i] != '"' {
			return i, d.fail(i)
		}
		var err error
		if i, err = d.skipString(i + 1); err != nil {
			return i, err
		}
		i = d.ws(i)
		if i >= len(s) || s[i] != ':' {
			return i, d.fail(i)
		}
		if i, err = d.skip(d.ws(i + 1)); err != nil {
			return i, err
		}
		i = d.ws(i)
		if i >= len(s) {
			return i, errShort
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

// skipArray validates an array whose opening bracket is at s[i-1].
func (d *decoder) skipArray(i int) (int, error) {
	s := d.s
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i = d.ws(i)
	if i < len(s) && s[i] == ']' {
		d.depth--
		return i + 1, nil
	}
	for {
		var err error
		if i, err = d.skip(i); err != nil {
			return i, err
		}
		i = d.ws(i)
		if i >= len(s) {
			return i, errShort
		}
		switch s[i] {
		case ',':
			i = d.ws(i + 1)
		case ']':
			d.depth--
			return i + 1, nil
		default:
			return i, errBail
		}
	}
}
