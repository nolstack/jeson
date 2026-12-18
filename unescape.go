package jeson

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

// unescapeExact decodes a string that starts at start and has its first
// escape at j, into a buffer sized by first scanning to the closing quote.
func (d *decoder) unescapeExact(start, j int) (string, int, error) {
	s := d.s
	end, err := d.skipString(j)
	if err != nil {
		return "", end, err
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
	return out, end, nil
}
