package jeson

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"unicode/utf8"
	"unsafe"
)

const hexDigits = "0123456789abcdef"

// escapeBadUTF8 records how this Go version's encoding/json writes an invalid
// UTF-8 byte: as a six-character escape (true) or as the replacement
// character itself. It changed between releases, so it is probed once.
var escapeBadUTF8 = func() bool {
	out, err := json.Marshal("\xff")
	return err != nil || len(out) == 8
}()

// alwaysEscapeSeparators records whether this Go version's encoding/json
// escapes U+2028 and U+2029 in a Marshaler's output even with HTML escaping
// turned off. It also changed between releases.
var alwaysEscapeSeparators = func() bool {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(json.RawMessage("\"\xe2\x80\xa8\""))
	return out.Len() > 6
}()

// plainSafe and htmlSafe mark the ASCII bytes that can be copied into a JSON
// string unchanged, without and with HTML escaping.
var plainSafe, htmlSafe [utf8.RuneSelf]bool

func init() {
	for c := range plainSafe {
		ok := c >= 0x20 && c != '"' && c != '\\'
		plainSafe[c] = ok
		htmlSafe[c] = ok && c != '<' && c != '>' && c != '&'
	}
}

// dirtyPlain and dirtyHTML set the high bit of each byte in w that needs
// attention: a control byte, quote, backslash or non-ASCII byte, and for
// dirtyHTML '<', '>' or '&' as well. Bytes above the first marked one may be
// marked spuriously; the lowest mark is always right.
//
// They are two functions so that each is small enough to be inlined into the
// loops that test a word at a time.
// swar holds the constants of those tests as variables, for loops that are
// better off loading them once than having them rebuilt on every pass.
var swar = struct {
	one, high, ctl, bsl, quo uint64
	orQA, isQA, orLG, isLG   uint64
	orLB, isLB               uint64 // '<', '>' and '\\' at once, and a few more
}{
	one: lsb, high: msb, ctl: lsb * 0x20, bsl: lsb * '\\', quo: lsb * '"',
	orQA: lsb * 0x04, isQA: lsb * '&', orLG: lsb * 0x02, isLG: lsb * '>',
	orLB: lsb * 0x62, isLB: lsb * 0x7E,
}

func dirtyPlain(w uint64) uint64 {
	b := w ^ (lsb * '\\')
	q := w ^ (lsb * '"')
	return ((q-lsb)&^q | (b-lsb)&^b | (w-lsb*0x20)&^w | w) & msb
}

func dirtyHTML(w uint64) uint64 {
	b := w ^ (lsb * '\\')
	// Two tests cover four bytes: '"' and '&' differ only in bit 2, '<' and
	// '>' only in bit 1.
	qa := (w | lsb*0x04) ^ (lsb * '&')
	lg := (w | lsb*0x02) ^ (lsb * '>')
	return ((qa-lsb)&^qa | (lg-lsb)&^lg | (b-lsb)&^b | (w-lsb*0x20)&^w | w) & msb
}

// appendString appends s as a quoted JSON string.
func appendString(dst []byte, s string, html bool) []byte {
	return appendStringTail(append(dst, '"'), s, html)
}

// appendStringTail appends the contents of s and the closing quote; the
// opening quote is already in dst. It copies eight bytes at a time and checks
// each word as it goes, so a string that needs no escaping is read once.
func appendStringTail(dst []byte, s string, html bool) []byte {
	n := len(s)
	// Room for the contents and the closing quote.
	if cap(dst)-len(dst) < n+1 {
		dst = slices.Grow(dst, n+1)
	}
	off := len(dst)
	out := dst[off : off+n+1]
	if n >= 8 {
		// Eight to sixteen bytes are two words, overlapping unless there
		// are sixteen: one test, two stores. Anything longer is tested
		// whole first, two words at a time with the marks of all of them
		// gathered into one, and then copied in a single piece.
		var m uint64
		if n <= 16 {
			w0, w1 := load64(s, 0), load64(s, n-8)
			if html {
				m = dirtyHTML(w0) | dirtyHTML(w1)
			} else {
				m = dirtyPlain(w0) | dirtyPlain(w1)
			}
			if m == 0 {
				binary.LittleEndian.PutUint64(out, w0)
				binary.LittleEndian.PutUint64(out[n-8:], w1)
				out[n] = '"'
				return dst[:off+n+1]
			}
			return appendEscaped(dst[:off], s, 0, html)
		}
		// A leaner form of the tests in dirtyHTML and dirtyPlain, which may
		// also mark '^', '|' and '~': a string holding one of those is then
		// only sent the long way round for nothing. The constants are read
		// from variables once so that the loop keeps them in registers.
		k := &swar
		one, ctl := k.one, k.ctl
		i := 0
		if html {
			orQA, isQA, orLB, isLB := k.orQA, k.isQA, k.orLB, k.isLB
			for i+16 <= n {
				// The marks are looked at every sixty-four bytes, so
				// that a long string that needs escaping is not read
				// to its end first.
				from, stop := i, min(i+64, n-15)
				for ; i < stop; i += 16 {
					w, v := load64(s, i), load64(s, i+8)
					m |= (((w | orQA) ^ isQA) - one) | (((w | orLB) ^ isLB) - one) | (w - ctl) | w
					m |= (((v | orQA) ^ isQA) - one) | (((v | orLB) ^ isLB) - one) | (v - ctl) | v
				}
				if m&k.high != 0 {
					copy(out, s[:from])
					return appendEscaped(dst[:off+from], s, from, html)
				}
			}
			// What is left is under sixteen bytes: the two words that
			// end the string cover it, overlapping what was tested.
			for j := n - 16; j < n; j += 8 {
				w := load64(s, j)
				m |= (((w | orQA) ^ isQA) - one) | (((w | orLB) ^ isLB) - one) | (w - ctl) | w
			}
		} else {
			quo, bsl := k.quo, k.bsl
			for i+16 <= n {
				from, stop := i, min(i+64, n-15)
				for ; i < stop; i += 16 {
					w, v := load64(s, i), load64(s, i+8)
					m |= ((w ^ quo) - one) | ((w ^ bsl) - one) | (w - ctl) | w
					m |= ((v ^ quo) - one) | ((v ^ bsl) - one) | (v - ctl) | v
				}
				if m&k.high != 0 {
					copy(out, s[:from])
					return appendEscaped(dst[:off+from], s, from, html)
				}
			}
			for j := n - 16; j < n; j += 8 {
				w := load64(s, j)
				m |= ((w ^ quo) - one) | ((w ^ bsl) - one) | (w - ctl) | w
			}
		}
		if m&k.high == 0 {
			copy(out, s)
			out[n] = '"'
			return dst[:off+n+1]
		}
		// Everything before i was found clean.
		copy(out, s[:i])
		return appendEscaped(dst[:off+i], s, i, html)
	}
	i := 0
	for ; i+8 <= n; i += 8 {
		w := load64(s, i)
		if (html && dirtyHTML(w) != 0) || (!html && dirtyPlain(w) != 0) {
			return appendEscaped(dst[:off+i], s, i, html)
		}
		binary.LittleEndian.PutUint64(out[i:], w)
	}
	if i < n {
		if n >= 8 {
			// Finish with one word overlapping the bytes already copied.
			w := load64(s, n-8)
			if (html && dirtyHTML(w) != 0) || (!html && dirtyPlain(w) != 0) {
				return appendEscaped(dst[:off+i], s, i, html)
			}
			binary.LittleEndian.PutUint64(out[n-8:], w)
		} else if n >= 4 {
			// Four to seven bytes: two overlapping half words.
			lo := uint32(s[0]) | uint32(s[1])<<8 | uint32(s[2])<<16 | uint32(s[3])<<24
			t := s[n-4:]
			hi := uint32(t[0]) | uint32(t[1])<<8 | uint32(t[2])<<16 | uint32(t[3])<<24
			if w := uint64(lo) | uint64(hi)<<32; (html && dirtyHTML(w) != 0) || (!html && dirtyPlain(w) != 0) {
				return appendEscaped(dst[:off], s, 0, html)
			}
			binary.LittleEndian.PutUint32(out, lo)
			binary.LittleEndian.PutUint32(out[n-4:], hi)
		} else {
			safe := &plainSafe
			if html {
				safe = &htmlSafe
			}
			for ; i < n; i++ {
				c := s[i]
				if c >= utf8.RuneSelf || !safe[c] {
					return appendEscaped(dst[:off+i], s, i, html)
				}
				out[i] = c
			}
		}
	}
	out[n] = '"'
	return dst[:off+n+1]
}

// appendEscaped appends s[from:], which needs escaping somewhere, and the
// closing quote.
func appendEscaped(dst []byte, s string, from int, html bool) []byte {
	i := from
	for {
		// Room for the rest if nothing more in it needs escaping, and the
		// closing quote. A word is only copied whole while eight bytes of
		// input are left, so that is room enough for it too; asking for
		// more would outgrow a buffer sized exactly by the last output.
		if need := len(s) - i + 1; cap(dst)-len(dst) < need {
			dst = slices.Grow(dst, need)
		}
		// A stretch that needs nothing: copied a word at a time, the last
		// word cut back to the bytes before the first one to handle.
		for i+8 <= len(s) {
			w := load64(s, i)
			at := len(dst)
			dst = dst[:at+8]
			binary.LittleEndian.PutUint64(dst[at:], w)
			var m uint64
			if html {
				m = dirtyHTML(w)
			} else {
				m = dirtyPlain(w)
			}
			if m != 0 {
				k := bits.TrailingZeros64(m) >> 3
				dst = dst[:at+k]
				i += k
				break
			}
			i += 8
		}
		if i >= len(s) {
			break
		}
		// The bytes to handle, which in text often come several in a row,
		// and the plain ones of a tail shorter than a word.
		for i < len(s) {
			c := s[i]
			how := escapes[c]
			if how == escNone || how == escHTML && !html {
				if i+8 <= len(s) {
					break
				}
				dst = append(dst, c)
				i++
				continue
			}
			switch how {
			case escHTML, escControl:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xF])
				i++
			case escWide:
				// Text outside ASCII is mostly runs of well-formed two-
				// and three-byte characters: such a run is checked here
				// and copied in one piece. Whatever ends it and is not
				// ASCII takes the general decoder.
				if j := wideRun(s, i); j > i {
					dst = append(dst, s[i:j]...)
					i = j
					continue
				}
				r, size := utf8.DecodeRuneInString(s[i:])
				switch {
				case r == utf8.RuneError && size == 1:
					if escapeBadUTF8 {
						dst = append(dst, '\\', 'u', 'f', 'f', 'f', 'd')
					} else {
						dst = append(dst, 0xEF, 0xBF, 0xBD)
					}
				case r == 0x2028 || r == 0x2029:
					// Line and paragraph separators are valid JSON but
					// break JavaScript string literals.
					dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[r&0xF])
				default:
					dst = append(dst, s[i:i+size]...)
				}
				i += size
			default:
				// A two-character escape; how is its second character.
				dst = append(dst, '\\', how)
				i++
			}
		}
		if i >= len(s) {
			break
		}
	}
	return append(dst, '"')
}

// wideRun returns the end of the run of well-formed multi-byte characters
// that starts at s[i], leaving out U+2028 and U+2029, which are escaped.
func wideRun(s string, i int) int {
	for i+1 < len(s) {
		c := s[i]
		// Leading bytes E3 to EC, which cover the CJK scripts, start a
		// valid character whenever two continuation bytes follow.
		if c-0xE3 <= 0xEC-0xE3 && i+2 < len(s) &&
			(uint16(s[i+1])|uint16(s[i+2])<<8)&0xC0C0 == 0x8080 {
			i += 3
			continue
		}
		c1 := s[i+1]
		if c1&0xC0 != 0x80 {
			break
		}
		if c >= 0xC2 && c <= 0xDF {
			i += 2
			continue
		}
		if c >= 0xF0 {
			// F0 must not encode what fits three bytes, and nothing
			// past F4 8F is a character.
			if c > 0xF4 || i+3 >= len(s) || c == 0xF0 && c1 < 0x90 || c == 0xF4 && c1 >= 0x90 ||
				(uint16(s[i+2])|uint16(s[i+3])<<8)&0xC0C0 != 0x8080 {
				break
			}
			i += 4
			continue
		}
		if c < 0xE0 || i+2 >= len(s) {
			break
		}
		c2 := s[i+2]
		// E0 must not encode what fits two bytes, ED must not encode a
		// surrogate, and E2 80 A8/A9 are the two separators.
		if c2&0xC0 != 0x80 || c == 0xE0 && c1 < 0xA0 || c == 0xED && c1 >= 0xA0 ||
			c == 0xE2 && c1 == 0x80 && c2&^1 == 0xA8 {
			break
		}
		i += 3
	}
	return i
}

// escapes says how each byte is written inside a JSON string: as it is, as
// \u00XX, as part of a multi-byte character to look at, or, for any other
// value, as a backslash followed by that value.
var escapes = func() (t [256]byte) {
	for c := range t {
		switch {
		case c < 0x20:
			t[c] = escControl
		case c >= utf8.RuneSelf:
			t[c] = escWide
		}
	}
	t['<'], t['>'], t['&'] = escHTML, escHTML, escHTML
	t['"'], t['\\'] = '"', '\\'
	t['\b'], t['\f'], t['\n'], t['\r'], t['\t'] = 'b', 'f', 'n', 'r', 't'
	return t
}()

const (
	escNone    = iota
	escHTML    // \u00XX, with HTML escaping only
	escControl // \u00XX
	escWide    // not ASCII
)

// plainScalar reports whether src is a short scalar that is certainly valid
// and is written out unchanged under every escaping rule: a string of plain
// ASCII without quotes, backslashes or the characters HTML escaping touches, a
// literal, or an integer. Marshalers return such values all the time. A false
// result says nothing about src.
func plainScalar(src []byte) bool {
	n := len(src)
	if n < 1 || n > 64 {
		return false
	}
	switch c := src[0]; {
	case c == '"':
		if n < 2 || src[n-1] != '"' {
			return false
		}
		for _, c := range src[1 : n-1] {
			if c >= utf8.RuneSelf || !htmlSafe[c] {
				return false
			}
		}
		return true
	case c == 't':
		return string(src) == "true"
	case c == 'f':
		return string(src) == "false"
	case c == 'n':
		return string(src) == "null"
	case c == '-' || c-'0' <= 9:
		digits := src
		if c == '-' {
			digits = src[1:]
		}
		if len(digits) == 0 || len(digits) > 1 && digits[0] == '0' {
			return false
		}
		for _, c := range digits {
			if c-'0' > 9 {
				return false
			}
		}
		return true
	}
	return false
}

// appendCompact appends src, which must be one valid JSON value, without
// insignificant whitespace. It reports false if src is not valid JSON.
func appendCompact(dst, src []byte, html, separators bool) ([]byte, bool) {
	if plainScalar(src) {
		return append(dst, src...), true
	}
	// An object or array is validated and copied in the same pass: the scan
	// flushes its input at each stretch of whitespace and at each string
	// that needs escaping, so input that is already compact is copied in
	// one piece.
	s := unsafe.String(unsafe.SliceData(src), len(src))
	if len(s) > 1 && (s[0] == '{' || s[0] == '[') && walkCompact(s, html, separators) {
		return append(dst, src...), true
	}
	d := decoder{s: s, copying: true, escape: html || separators, html: html, seps: separators, out: dst, spaced: spacedLayout(s)}
	if start := d.ws(0); start < len(s) && (s[start] == '{' || s[start] == '[') {
		d.from = start
		if end, err := d.skipNested(start); err == nil && d.ws(end) == len(s) {
			return append(d.out, s[d.from:end]...), true
		}
	}
	// Anything else, including input nested too deeply for that scan, takes
	// two passes.
	return appendCompactSlow(dst, src, html, separators)
}

func appendCompactSlow(dst, src []byte, html, separators bool) ([]byte, bool) {
	d := decoder{s: unsafe.String(unsafe.SliceData(src), len(src))}
	d.spaced = spacedLayout(d.s)
	end, err := d.skip(d.ws(0))
	if err != nil || d.ws(end) != len(src) {
		return dst, false
	}
	// The input is known to be valid from here on. It is copied in runs: up
	// to the next whitespace or string, and each string as a whole.
	s := d.s
	for i := 0; i < len(s); {
		j := spaceOrQuote(s, i)
		dst = append(dst, s[i:j]...)
		if j >= len(s) {
			break
		}
		if s[j] != '"' {
			i = j + 1
			continue
		}
		end := j + 1
		for {
			end = quoteOrBackslash(s, end)
			if s[end] == '"' {
				break
			}
			end += 2
		}
		end++
		if html || separators {
			dst = appendRawString(dst, s[j:end], html, separators)
		} else {
			dst = append(dst, s[j:end]...)
		}
		i = end
	}
	return dst, true
}

// spaceOrQuote returns the index of the first byte at or after i that is a
// quote or is no greater than a space, or len(s).
func spaceOrQuote(s string, i int) int {
	for i+8 <= len(s) {
		w := load64(s, i)
		q := w ^ (lsb * '"')
		if m := ((q-lsb)&^q | (w-lsb*0x21)&^w) & msb; m != 0 {
			return i + bits.TrailingZeros64(m)>>3
		}
		i += 8
	}
	for i < len(s) && s[i] > ' ' && s[i] != '"' {
		i++
	}
	return i
}

// appendRawString appends a string literal that is already valid JSON,
// escaping only what html and separators ask for.
func appendRawString(dst []byte, lit string, html, separators bool) []byte {
	start, i := 0, 0
	for i < len(lit) {
		// Stretches with nothing to look at go a word at a time.
		for i+8 <= len(lit) {
			w := load64(lit, i)
			bs := w ^ (lsb * '\\')
			m := (bs - lsb) &^ bs
			if html {
				lg := (w | lsb*0x02) ^ (lsb * '>')
				amp := w ^ (lsb * '&')
				m |= (lg-lsb)&^lg | (amp-lsb)&^amp
			}
			if separators {
				e2 := w ^ (lsb * 0xE2)
				m |= (e2 - lsb) &^ e2
			}
			if m &= msb; m != 0 {
				i += bits.TrailingZeros64(m) >> 3
				break
			}
			i += 8
		}
		if i >= len(lit) {
			break
		}
		c := lit[i]
		switch {
		case c == '\\':
			// The escaped character is never one to rewrite.
			i += 2
		case html && (c == '<' || c == '>' || c == '&'):
			dst = append(dst, lit[start:i]...)
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xF])
			i++
			start = i
		case separators && c == 0xE2 && i+2 < len(lit) && lit[i+1] == 0x80 && lit[i+2]&^1 == 0xA8:
			dst = append(dst, lit[start:i]...)
			dst = append(dst, '\\', 'u', '2', '0', '2', hexDigits[lit[i+2]&0xF])
			i += 3
			start = i
		default:
			i++
		}
	}
	return append(dst, lit[start:]...)
}

// appendShortDecimal handles floats whose shortest decimal form has at most six
// fractional digits and fifteen digits in all, such as prices or coordinates.
//
// For each k it takes n = round(abs*10^k) and accepts it when n/10^k is
// exactly abs again. Both n and 10^k are exact in float64, so that division
// is correctly rounded and the test is the same as parsing the decimal back.
// With at most fifteen digits no other n can pass, and trying k in increasing
// order makes the result the shortest one, which is what strconv prints.
func appendShortDecimal(dst []byte, f, abs float64) ([]byte, bool) {
	// A number with at most six fractional digits is, times a million,
	// within the same error of a whole number. One test on that sends the
	// floats with long fractions on their way without trying each k.
	if v := abs * 1e6; v < 1e15 {
		if n := math.Round(v); math.Abs(v-n) > n*3e-16 {
			return dst, false
		}
	}
	for k := 1; k <= 6; k++ {
		scale := pow10[k]
		v := abs * scale
		n := math.Round(v)
		if n >= 1e15 {
			return dst, false
		}
		// If n/scale really is abs, v can be off from n only by the two
		// rounding errors, under n*2.3e-16. Anything further is no match
		// and skips the division.
		if math.Abs(v-n) > n*3e-16 || n/scale != abs {
			continue
		}
		return appendScaled(dst, f < 0, uint64(n), k), true
	}
	return dst, false
}

// appendScaled appends n with a decimal point before its last k digits.
//
// The digits are laid out on the stack in blocks of eight, each block one
// word store, and copied out around the point, with zeros after it where n
// has no more than k digits. n is below 1e17.
func appendScaled(dst []byte, neg bool, n uint64, k int) []byte {
	var tmp [24]byte
	var digits []byte
	switch {
	case n >= 1e16:
		top := n / 1e16
		rest := n - top*1e16
		hi := rest / 1e8
		tmp[7] = byte('0' + top)
		binary.LittleEndian.PutUint64(tmp[8:], eightDigits(hi))
		binary.LittleEndian.PutUint64(tmp[16:], eightDigits(rest-hi*1e8))
		digits = tmp[7:24]
	case n >= 1e8:
		hi := n / 1e8
		binary.LittleEndian.PutUint64(tmp[8:], eightDigits(hi))
		binary.LittleEndian.PutUint64(tmp[16:], eightDigits(n-hi*1e8))
		digits = tmp[24-decimalLen(n) : 24]
	default:
		binary.LittleEndian.PutUint64(tmp[16:], eightDigits(n))
		digits = tmp[24-decimalLen(n) : 24]
	}
	if neg {
		dst = append(dst, '-')
	}
	if whole := len(digits) - k; whole > 0 {
		dst = append(dst, digits[:whole]...)
		dst = append(dst, '.')
		return append(dst, digits[whole:]...)
	}
	dst = append(dst, '0', '.')
	for range k - len(digits) {
		dst = append(dst, '0')
	}
	return append(dst, digits...)
}

// decimalLen returns the number of decimal digits of u, taking zero to have
// none. 1233/4096 approximates log10(2), which gives the count or one less.
func decimalLen(u uint64) int {
	n := bits.Len64(u) * 1233 >> 12
	if u >= pow10u[n] {
		n++
	}
	return n
}

// appendShortDecimal32 is appendShortDecimal for a float32 held in f. It stops
// at six significant digits, the most for which only one decimal can read
// back as a given float32. The division is done in float64 and then narrowed;
// with so few digits the quotient is never close enough to a float32 rounding
// boundary for the two-step rounding to differ from rounding once.
func appendShortDecimal32(dst []byte, f, abs float64) ([]byte, bool) {
	for k := 1; k <= 6; k++ {
		scale := pow10[k]
		n := math.Round(abs * scale)
		if n >= 1e6 {
			return dst, false
		}
		if float32(n/scale) != float32(abs) {
			continue
		}
		return appendScaled(dst, f < 0, uint64(n), k), true
	}
	return dst, false
}

// appendFloat appends f the way encoding/json prints floats: shortest form,
// plain decimals except for very small or very large magnitudes. It reports
// false for NaN and infinities, which JSON cannot represent.
func appendFloat(dst []byte, f float64, bitSize int) ([]byte, bool) {
	var long bool
	return appendFloatGuess(dst, f, bitSize, &long)
}

// appendFloatGuess is appendFloat with a guess, kept by the caller across
// calls, of whether f needs sixteen or seventeen digits. Documents tend to
// hold one kind of number throughout: short decimals such as prices, for
// which appendShortDecimal is quicker, or measurements at full precision,
// which only appendShortest settles. The guess picks which to try first and
// is updated from the result; the output does not depend on it.
func appendFloatGuess(dst []byte, f float64, bitSize int, long *bool) ([]byte, bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return dst, false
	}
	abs := math.Abs(f)
	// Whole numbers small enough that every digit is significant print the
	// same as integers. For float32 that only holds below 2^24.
	limit := 1e15
	if bitSize == 32 {
		limit = 1 << 24
	}
	if abs < limit && f == math.Trunc(f) && (f != 0 || !math.Signbit(f)) {
		return appendInt(dst, int64(f)), true
	}
	if abs >= 1e-6 {
		if bitSize == 64 {
			guess := *long
			if !guess {
				if out, ok := appendShortDecimal(dst, f, abs); ok {
					return out, true
				}
			}
			if abs >= 1e-3 && abs < 1e15 {
				if out, ok, wasLong := appendShortest(dst, f, abs); ok {
					if wasLong != guess {
						*long = wasLong
					}
					return out, true
				}
			}
			if guess {
				if out, ok := appendShortDecimal(dst, f, abs); ok {
					*long = false
					return out, true
				}
			}
		} else if out, ok := appendShortDecimal32(dst, f, abs); ok {
			return out, true
		}
	}
	format := byte('f')
	if abs != 0 {
		if bitSize == 64 && (abs < 1e-6 || abs >= 1e21) ||
			bitSize == 32 && (float32(abs) < 1e-6 || float32(abs) >= 1e21) {
			format = 'e'
		}
	}
	dst = strconv.AppendFloat(dst, f, format, -1, bitSize)
	if format == 'e' {
		// Two-digit exponents lose their leading zero: e-09 becomes e-9.
		if n := len(dst); n >= 4 && dst[n-4] == 'e' && dst[n-2] == '0' {
			dst[n-2] = dst[n-1]
			dst = dst[:n-1]
		}
	}
	return dst, true
}
