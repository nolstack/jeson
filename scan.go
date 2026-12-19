package jeson

import (
	"encoding/binary"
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
	return shortAt(d.s, i)
}

// shortAt is errShort if i is past the end of s, where more input might have
// made the value valid, and errBail otherwise.
func shortAt(s string, i int) error {
	if i >= len(s) {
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
	// Compact input has no whitespace here, which costs one compare and no
	// call.
	if i < len(d.s) && d.s[i] <= ' ' {
		return d.spaces(i)
	}
	return i
}

// spaces skips whitespace starting at s[i].
func (d *decoder) spaces(i int) int {
	if d.spaced {
		return d.indentation(i)
	}
	s := d.s
	// Every whitespace byte is at most ' ', which settles the usual next
	// byte, a quote or a bracket, with one compare.
	for i < len(s) && s[i] <= ' ' && isSpace[s[i]] {
		i++
	}
	return i
}

// indentation is spaces for input laid out with lines indented by spaces:
// after each line break, a word read counts the spaces at its start, so the
// indentation takes a step per eight columns. For other input the work per
// line costs more than it saves.
func (d *decoder) indentation(i int) int {
	s := d.s
	for i < len(s) {
		c := s[i]
		if c > ' ' || !isSpace[c] {
			return i
		}
		i++
		if c != '\n' {
			continue
		}
		for i+8 <= len(s) {
			if m := load64(s, i) ^ lsb*' '; m != 0 {
				i += bits.TrailingZeros64(m) >> 3
				break
			}
			i += 8
		}
	}
	return i
}

// spacedLayout reports whether s looks indented with spaces: a line break
// among its first bytes, as after an opening bracket, followed by two spaces.
func spacedLayout(s string) bool {
	for i := 0; i < len(s) && i < 4; i++ {
		if s[i] == '\n' {
			return i+2 < len(s) && s[i+1] == ' ' && s[i+2] == ' '
		}
	}
	return false
}

var isSpace = [256]bool{' ': true, '\n': true, '\t': true, '\r': true}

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
	case c == '{' || c == '[':
		return d.skipNested(i)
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

// stringMask marks the bytes of w that end or interrupt a plain string: a
// quote, a backslash or a control byte. Only the lowest mark is reliable.
func stringMask(w uint64) uint64 {
	q := w ^ (lsb * '"')
	b := w ^ (lsb * '\\')
	return ((q-lsb)&^q | (b-lsb)&^b | (w-lsb*0x20)&^w) & msb
}

// escapeMask marks the bytes of w that a copy has to look at: '<', '>' and
// '&' for html, non-ASCII bytes for seps. It may mark more than those.
func escapeMask(w uint64, html, seps bool) uint64 {
	var m uint64
	if html {
		lg := (w | lsb*0x02) ^ (lsb * '>')
		amp := w ^ (lsb * '&')
		m = (lg-lsb)&^lg | (amp-lsb)&^amp
	}
	if seps {
		m |= w
	}
	return m & msb
}

// gap skips whitespace between tokens. When the scan is also copying its
// input, what came before the whitespace is flushed first, which is how the
// whitespace gets left out.
//
// It is split in two so that the common half is inlined into the scan.
func (d *decoder) gap(i int) int {
	if d.copying {
		return d.flushGap(i)
	}
	for s := d.s; i < len(s) && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r'); i++ {
	}
	return i
}

func (d *decoder) flushGap(i int) int {
	// In indented input the stretches between gaps are mostly short: up
	// to sixteen bytes are stored as two words, without a copy call.
	if n, out := i-d.from, d.out; n <= 16 && d.from+16 <= len(d.s) && cap(out)-len(out) >= 16 {
		at := len(out)
		out = out[:at+16]
		binary.LittleEndian.PutUint64(out[at:], load64(d.s, d.from))
		binary.LittleEndian.PutUint64(out[at+8:], load64(d.s, d.from+8))
		d.out = out[:at+n]
	} else {
		d.out = append(d.out, d.s[d.from:i]...)
	}
	i = d.ws(i)
	d.from = i
	return i
}

// rewrite replaces the string literal s[st:end] in the copy by an escaped one
// if it holds anything the copy has to escape.
func (d *decoder) rewrite(st, end int) {
	if needsRewrite(d.s[st:end], d.html, d.seps) {
		d.rewriteMarked(st, end)
	}
}

// rewriteMarked is rewrite for a literal known to hold something to escape.
func (d *decoder) rewriteMarked(st, end int) {
	d.out = append(d.out, d.s[d.from:st]...)
	d.out = appendRawString(d.out, d.s[st:end], d.html, d.seps)
	d.from = end
}

// needsRewrite reports whether lit may contain '<', '>' or '&' (for html) or
// the lead byte of U+2028 and U+2029 (for seps).
func needsRewrite(lit string, html, seps bool) bool {
	i := 0
	for ; i+8 <= len(lit); i += 8 {
		w := load64(lit, i)
		var m uint64
		if html {
			lg := (w | lsb*0x02) ^ (lsb * '>')
			amp := w ^ (lsb * '&')
			m = (lg-lsb)&^lg | (amp-lsb)&^amp
		}
		if seps {
			// U+2028 and U+2029 begin with 0xE2; other text outside
			// ASCII needs no rewrite.
			e2 := w ^ (lsb * 0xE2)
			m |= (e2 - lsb) &^ e2
		}
		if m&msb != 0 {
			return true
		}
	}
	for ; i < len(lit); i++ {
		c := lit[i]
		if html && (c == '<' || c == '>' || c == '&') || seps && c == 0xE2 {
			return true
		}
	}
	return false
}

// nestedInline is how many levels of nesting skipNested tracks itself, one bit
// each; deeper containers go through the recursive skipObject and skipArray.
const nestedInline = 64

// skipNested validates the object or array starting at s[i] in one loop, with
// a bit per open container instead of a call per value.
func (d *decoder) skipNested(i int) (int, error) {
	end, _, err := d.scanNested(i, scanState{})
	return end, err
}

// scanState is where a scan of a nested value stands between two tokens, so
// that a scan cut short by the end of the input can go on once there is more.
type scanState struct {
	kinds uint64 // open containers, innermost in bit 0, set for objects
	depth int
	phase uint8
}

// What a scan expects next at the position it stopped at.
const (
	scanValue = iota // a value
	scanAfter        // a comma or the closing bracket
	scanKey          // an object key
	scanColon        // the colon after a key
	scanStuck        // not resumable: nested deeper than nestedInline
)

// scanNested is skipNested started from state at. When it returns errShort,
// the position and state returned say where to pick up again: always between
// two tokens, so a token cut in half is read again from its start.
func (d *decoder) scanNested(i int, at scanState) (int, scanState, error) {
	s := d.s
	var (
		kinds              = at.kinds
		copying            = d.copying
		escape, html, seps = d.escape, d.html, d.seps
		depth              = at.depth
		c                  byte
		st                 int // where the token being read starts
		err                error
	)
	switch at.phase {
	case scanAfter:
		goto after
	case scanKey:
		goto key
	case scanColon:
		goto colon
	}
	if i >= len(s) {
		return i, scanState{kinds, depth, scanValue}, errShort
	}
	c = s[i]

value:
	st = i
	switch {
	case c == '"':
		// Most strings here are short: settle those with one word.
		if i+9 <= len(s) {
			w := load64(s, i+1)
			if m := stringMask(w); m != 0 {
				if k := bits.TrailingZeros64(m) >> 3; s[i+1+k] == '"' {
					i += k + 2
					// The same word shows whether the copy has anything
					// to escape in the bytes before the quote.
					if escape && escapeMask(w, html, seps)&(1<<(8*k)-1) != 0 {
						d.rewrite(st, i)
					}
					break
				}
			}
		}
		if escape {
			// One scan both checks the string and finds what the copy
			// has to escape.
			var dirty bool
			if i, dirty, err = d.skipStringMarked(i + 1); err != nil {
				goto cut
			}
			if dirty {
				d.rewriteMarked(st, i)
			}
		} else if i, err = d.skipString(i + 1); err != nil {
			goto cut
		}
	case c-'1' <= 8:
		// A plain integer is scanned in place; anything more goes through
		// skipNumber.
		j := i + 1
		if j+8 <= len(s) {
			// Eight bytes at once: the lowest mark is the first byte
			// that is not a digit.
			if m := nonDigits(load64(s, j)); m != 0 {
				j += bits.TrailingZeros64(m) >> 3
			} else {
				j = digitsEnd(s, j+8)
			}
		} else {
			j = digitsEnd(s, j)
		}
		if j < len(s) && s[j] != '.' && s[j]|0x20 != 'e' {
			i = j
			break
		}
		if i, err = d.skipNumber(i); err != nil {
			goto cut
		}
		if i >= len(s) {
			// More digits may follow.
			err = errShort
			goto cut
		}
	case c == '{':
		if depth == nestedInline {
			if d.copying {
				return i, scanState{}, errBail
			}
			d.depth += nestedInline
			i, err = d.skipObject(i + 1)
			d.depth -= nestedInline
			if err != nil {
				return i, scanState{phase: scanStuck}, err
			}
			break
		}
		if i++; i < len(s) && s[i] <= ' ' {
			if copying {
				i = d.flushGap(i)
			} else {
				i = d.ws(i)
			}
		}
		if i >= len(s) {
			err = errShort
			goto cut
		}
		if s[i] != '}' {
			kinds, depth = kinds<<1|1, depth+1
			goto key
		}
		i++
	case c == '[':
		if depth == nestedInline {
			if d.copying {
				return i, scanState{}, errBail
			}
			d.depth += nestedInline
			i, err = d.skipArray(i + 1)
			d.depth -= nestedInline
			if err != nil {
				return i, scanState{phase: scanStuck}, err
			}
			break
		}
		if i++; i < len(s) && s[i] <= ' ' {
			if copying {
				i = d.flushGap(i)
			} else {
				i = d.ws(i)
			}
		}
		if i >= len(s) {
			err = errShort
			goto cut
		}
		if s[i] != ']' {
			kinds, depth = kinds<<1, depth+1
			c = s[i]
			goto value
		}
		i++
	case c == '-' || c-'0' <= 9:
		if i, err = d.skipNumber(i); err != nil {
			goto cut
		}
		if i >= len(s) {
			err = errShort
			goto cut
		}
	case c == 't':
		if i+4 <= len(s) && s[i:i+4] == "true" {
			i += 4
		} else if i, err = d.literal(i, "true"); err != nil {
			goto cut
		}
	case c == 'f':
		if i+5 <= len(s) && s[i:i+5] == "false" {
			i += 5
		} else if i, err = d.literal(i, "false"); err != nil {
			goto cut
		}
	case c == 'n':
		if i+4 <= len(s) && s[i:i+4] == "null" {
			i += 4
		} else if i, err = d.literal(i, "null"); err != nil {
			goto cut
		}
	default:
		return i, scanState{}, errBail
	}

after:
	// A value has just ended at i.
	if depth == 0 {
		return i, scanState{}, nil
	}
	// In compact input a comma is followed at once by the next key or
	// value; that takes fewer tests than the general steps below.
	if i+1 < len(s) && s[i] == ',' && s[i+1] > ' ' {
		i++
		if kinds&1 != 0 {
			goto key
		}
		c = s[i]
		goto value
	}
	if i < len(s) && s[i] <= ' ' {
		if copying {
			i = d.flushGap(i)
		} else {
			i = d.ws(i)
		}
	}
	if i >= len(s) {
		return i, scanState{kinds, depth, scanAfter}, errShort
	}
	c = s[i]
	if kinds&1 != 0 {
		switch c {
		case ',':
			if i++; i < len(s) && s[i] <= ' ' {
				if copying {
					i = d.flushGap(i)
				} else {
					i = d.ws(i)
				}
			}
			goto key
		case '}':
			kinds, depth = kinds>>1, depth-1
			i++
			goto after
		}
		return i, scanState{}, errBail
	}
	switch c {
	case ',':
		if i++; i < len(s) && s[i] <= ' ' {
			if copying {
				i = d.flushGap(i)
			} else {
				i = d.ws(i)
			}
		}
		if i >= len(s) {
			return i, scanState{kinds, depth, scanValue}, errShort
		}
		c = s[i]
		goto value
	case ']':
		kinds, depth = kinds>>1, depth-1
		i++
		goto after
	}
	return i, scanState{}, errBail

cut:
	// A value failed. If the input ended inside it, it is read again from
	// its start, st, when the scan is resumed.
	if err == errShort {
		i = st
	}
	return i, scanState{kinds, depth, scanValue}, err

key:
	// An object key is expected at i.
	if i+16 <= len(s) {
		// One word holds the opening quote and, for a key of up to six
		// bytes, the key and its closing quote; the colon and the first
		// byte of the value follow within the window checked above.
		w := load64(s, i)
		if byte(w) == '"' {
			// Shifting leaves a zero top byte, which marks as a control
			// byte; only the lowest mark is used.
			body := w >> 8
			if m := stringMask(body); m != 0 {
				k := bits.TrailingZeros64(m) >> 3
				if k < 7 && byte(w>>(8*(k+1))) == '"' {
					if escape && escapeMask(body, html, seps)&(1<<(8*k)-1) != 0 {
						d.rewrite(i, i+k+2)
					}
					st, i = i, i+k+2
					if s[i] == ':' && s[i+1] > ' ' {
						i++
						c = s[i]
						goto value
					}
					goto colon
				}
			}
		}
	}
	if i >= len(s) {
		return i, scanState{kinds, depth, scanKey}, errShort
	}
	if s[i] != '"' {
		return i, scanState{}, errBail
	}
	st = i
	if i+9 <= len(s) {
		w := load64(s, i+1)
		if m := stringMask(w); m != 0 {
			if k := bits.TrailingZeros64(m) >> 3; s[i+1+k] == '"' {
				i += k + 2
				if escape && escapeMask(w, html, seps)&(1<<(8*k)-1) != 0 {
					d.rewrite(st, i)
				}
				goto colon
			}
		}
	}
	if escape {
		var dirty bool
		if i, dirty, err = d.skipStringMarked(i + 1); err != nil {
			if err == errShort {
				i = st
			}
			return i, scanState{kinds, depth, scanKey}, err
		}
		if dirty {
			d.rewriteMarked(st, i)
		}
	} else if i, err = d.skipString(i + 1); err != nil {
		if err == errShort {
			i = st
		}
		return i, scanState{kinds, depth, scanKey}, err
	}
colon:
	if i+1 < len(s) && s[i] == ':' && s[i+1] > ' ' {
		i++
		c = s[i]
		goto value
	}
	// Indented input has one space after the colon. A copy has to leave
	// it out, which the general steps below take care of.
	if !copying && i+2 < len(s) && s[i] == ':' && s[i+1] == ' ' && s[i+2] > ' ' {
		i += 2
		c = s[i]
		goto value
	}
	if i < len(s) && s[i] <= ' ' {
		if copying {
			i = d.flushGap(i)
		} else {
			i = d.ws(i)
		}
	}
	if i >= len(s) {
		return i, scanState{kinds, depth, scanColon}, errShort
	}
	if s[i] != ':' {
		return i, scanState{}, errBail
	}
	if i++; i < len(s) && s[i] <= ' ' {
		if copying {
			i = d.flushGap(i)
		} else {
			i = d.ws(i)
		}
	}
	if i >= len(s) {
		return i, scanState{kinds, depth, scanValue}, errShort
	}
	c = s[i]
	goto value
}

// skipString validates a string whose opening quote is at s[i-1].
func (d *decoder) skipString(i int) (int, error) {
	s := d.s
	for {
		// Escapes often come several in a row; only a plain byte after one
		// is worth a scan for the next.
		if i >= len(s) || s[i] != '\\' {
			// To the next quote, backslash or control byte, a word at a
			// time; unlike strEnd it need not note non-ASCII bytes.
			for i+8 <= len(s) {
				if m := stringMask(load64(s, i)); m != 0 {
					i += bits.TrailingZeros64(m) >> 3
					goto stop
				}
				i += 8
			}
			for i < len(s) && s[i] != '"' && s[i] != '\\' && s[i] >= 0x20 {
				i++
			}
		}
	stop:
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

// skipStringMarked is skipString for a copy that escapes: it also reports
// whether the string holds '<', '>' or '&' (with html) or the lead byte of
// U+2028 and U+2029 (with seps), so that the string need not be read again
// to find out.
func (d *decoder) skipStringMarked(i int) (int, bool, error) {
	s := d.s
	html, seps := d.html, d.seps
	dirty := false
	for {
		if i >= len(s) || s[i] != '\\' {
			for i+8 <= len(s) {
				w := load64(s, i)
				m := stringMask(w)
				if html {
					lg := (w | lsb*0x02) ^ (lsb * '>')
					amp := w ^ (lsb * '&')
					m |= ((lg - lsb) &^ lg) | ((amp - lsb) &^ amp)
				}
				if seps {
					e2 := w ^ (lsb * 0xE2)
					m |= (e2 - lsb) &^ e2
				}
				if m &= msb; m != 0 {
					i += bits.TrailingZeros64(m) >> 3
					goto stop
				}
				i += 8
			}
			for i < len(s) {
				c := s[i]
				if c == '"' || c == '\\' || c < 0x20 || html && (c == '<' || c == '>' || c == '&') || seps && c == 0xE2 {
					break
				}
				i++
			}
		}
	stop:
		if i >= len(s) {
			return i, dirty, errShort
		}
		switch c := s[i]; {
		case c == '"':
			return i + 1, dirty, nil
		case c < 0x20:
			return i, dirty, errBail
		case c != '\\':
			// A byte to escape; the scan goes on past it.
			dirty = true
			i++
			continue
		}
		if i+1 >= len(s) {
			return i, dirty, errShort
		}
		switch s[i+1] {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			i += 2
		case 'u':
			if _, ok := hex4(s, i+2); !ok {
				return i, dirty, hexFault(s, i+2)
			}
			i += 6
		default:
			return i, dirty, errBail
		}
	}
}

func (d *decoder) skipNumber(i int) (int, error) {
	return numberEnd(d.s, i)
}

// numberEnd validates the number starting at s[i] and returns the index after
// it. Input that ends where the number could still go on is short.
func numberEnd(s string, i int) (int, error) {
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
			return end, shortAt(s, end)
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
			return end, shortAt(s, end)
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

// nonDigits sets the high bit of each byte in w that is not an ASCII digit.
// Bytes above the first marked one may be marked spuriously; the lowest mark
// is always right.
func nonDigits(w uint64) uint64 {
	return ((w + lsb*0x46) | (w - lsb*0x30)) & msb
}

// skipObject validates an object whose opening brace is at s[i-1].
func (d *decoder) skipObject(i int) (int, error) {
	s := d.s
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i = d.gap(i)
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
		i = d.gap(i)
		if i >= len(s) || s[i] != ':' {
			return i, d.fail(i)
		}
		if i, err = d.skip(d.ws(i + 1)); err != nil {
			return i, err
		}
		i = d.gap(i)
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
	i = d.gap(i)
	if i < len(s) && s[i] == ']' {
		d.depth--
		return i + 1, nil
	}
	for {
		var err error
		if i, err = d.skip(i); err != nil {
			return i, err
		}
		i = d.gap(i)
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
