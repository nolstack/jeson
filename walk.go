package jeson

import "math/bits"

// walkCompact checks that s is exactly one JSON object or array with no
// whitespace outside strings and nothing that escaping for html or separators
// would change, and reports whether it is. A false result says only that the
// general scan has to decide; s may still be valid.
//
// It is the general scan pared down to what compact output needs, which is
// what marshalers and stored documents usually hold: no whitespace to drop,
// no copy to keep, no state to resume, so each token takes few tests.
func walkCompact(s string, html, seps bool) bool {
	var kinds uint64 // open containers, innermost in bit 0, set for objects
	depth := 0
	i := 0
	n := len(s)
	esc := html || seps

value:
	if i >= n {
		return false
	}
	switch c := s[i]; {
	case c == '"':
		// Most strings fit in the next word: settled here, without a call.
		if i+9 <= n {
			w := load64(s, i+1)
			if m := stringMask(w); m != 0 {
				if k := bits.TrailingZeros64(m) >> 3; s[i+1+k] == '"' && (!esc || escapeMask(w, html, seps)&(1<<(8*k)-1) == 0) {
					i += k + 2
					break
				}
			}
		}
		if i = walkString(s, i+1, html, seps); i < 0 {
			return false
		}
	case c == '{':
		if depth == 64 || i+1 >= n {
			return false
		}
		kinds, depth = kinds<<1|1, depth+1
		if i++; s[i] == '}' {
			kinds, depth = kinds>>1, depth-1
			i++
			break
		}
		goto key
	case c == '[':
		if depth == 64 || i+1 >= n {
			return false
		}
		kinds, depth = kinds<<1, depth+1
		if i++; s[i] == ']' {
			kinds, depth = kinds>>1, depth-1
			i++
			break
		}
		goto value
	case c-'1' <= 8:
		j := i + 1
		if j+8 <= n {
			if m := nonDigits(load64(s, j)); m != 0 {
				j += bits.TrailingZeros64(m) >> 3
			} else {
				j = digitsEnd(s, j+8)
			}
		} else {
			j = digitsEnd(s, j)
		}
		if j < n && (s[j] == '.' || s[j]|0x20 == 'e') {
			var d decoder
			d.s = s
			var err error
			if j, err = d.skipNumber(i); err != nil {
				return false
			}
		}
		i = j
	case c == '-' || c == '0':
		var d decoder
		d.s = s
		var err error
		if i, err = d.skipNumber(i); err != nil {
			return false
		}
	case c == 't':
		if i+4 > n || s[i:i+4] != "true" {
			return false
		}
		i += 4
	case c == 'f':
		if i+5 > n || s[i:i+5] != "false" {
			return false
		}
		i += 5
	case c == 'n':
		if i+4 > n || s[i:i+4] != "null" {
			return false
		}
		i += 4
	default:
		return false
	}

after:
	if depth == 0 {
		return i == n
	}
	if i >= n {
		return false
	}
	switch s[i] {
	case ',':
		i++
		if kinds&1 != 0 {
			goto key
		}
		goto value
	case '}':
		if kinds&1 == 0 {
			return false
		}
	case ']':
		if kinds&1 != 0 {
			return false
		}
	default:
		return false
	}
	kinds, depth = kinds>>1, depth-1
	i++
	goto after

key:
	if i+9 <= n && s[i] == '"' {
		w := load64(s, i+1)
		if m := stringMask(w); m != 0 {
			if k := bits.TrailingZeros64(m) >> 3; s[i+1+k] == '"' && (!esc || escapeMask(w, html, seps)&(1<<(8*k)-1) == 0) {
				if i += k + 2; i >= n || s[i] != ':' {
					return false
				}
				i++
				goto value
			}
		}
	}
	if i >= n || s[i] != '"' {
		return false
	}
	if i = walkString(s, i+1, html, seps); i < 0 || i+1 >= n || s[i] != ':' {
		return false
	}
	i++
	goto value
}

// walkString checks the string whose opening quote is at s[i-1] and returns
// the index after its closing quote, or -1 if it is malformed or holds what
// escaping for html or separators would change.
func walkString(s string, i int, html, seps bool) int {
	n := len(s)
	k := &swar
	one, ctl, quo, bsl := k.one, k.ctl, k.quo, k.bsl
	orQA, isQA, orLG, isLG := k.orQA, k.isQA, k.orLG, k.isLG
	for {
		switch {
		case seps:
			// Non-ASCII bytes are looked at anyway, so the tests can
			// skip clearing what a byte with its high bit set leaves:
			// the lowest mark on an ASCII byte is still right. '"' and
			// '&' differ only in bit 2, '<' and '>' only in bit 1.
			for i+8 <= n {
				w := load64(s, i)
				var m uint64
				if html {
					m = w | (w - ctl) | (((w | orQA) ^ isQA) - one) | (((w | orLG) ^ isLG) - one) | ((w ^ bsl) - one)
				} else {
					m = w | (w - ctl) | ((w ^ quo) - one) | ((w ^ bsl) - one)
				}
				if m &= k.high; m != 0 {
					i += bits.TrailingZeros64(m) >> 3
					goto stop
				}
				i += 8
			}
		default:
			for i+8 <= n {
				w := load64(s, i)
				m := stringMask(w)
				if html {
					m |= escapeMask(w, html, false)
				}
				if m != 0 {
					i += bits.TrailingZeros64(m) >> 3
					goto stop
				}
				i += 8
			}
		}
		for i < n {
			c := s[i]
			if c == '"' || c == '\\' || c < 0x20 || html && (c == '<' || c == '>' || c == '&') || seps && c >= 0x80 {
				break
			}
			i++
		}
	stop:
		if i >= n {
			return -1
		}
		switch c := s[i]; {
		case c == '"':
			return i + 1
		case c == '\\':
			if i+1 >= n {
				return -1
			}
			switch s[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i += 2
			case 'u':
				if _, ok := hex4(s, i+2); !ok {
					return -1
				}
				i += 6
			default:
				return -1
			}
		case c >= 0x80:
			// Marked only for seps; any but the lead of U+2028 or U+2029
			// is fine.
			if c == 0xE2 && i+2 < n && s[i+1] == 0x80 && s[i+2]&^1 == 0xA8 {
				return -1
			}
			i++
		default:
			return -1
		}
	}
}
