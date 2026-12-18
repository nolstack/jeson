package jeson

import (
	"bytes"
	"encoding/json"
	"unsafe"
)

// These are the encoding/json types themselves, so code written against the
// standard library, including errors.As on its error types, works unchanged.
type (
	Marshaler   = json.Marshaler
	Unmarshaler = json.Unmarshaler
	RawMessage  = json.RawMessage
	Number      = json.Number

	SyntaxError           = json.SyntaxError
	UnmarshalTypeError    = json.UnmarshalTypeError
	InvalidUnmarshalError = json.InvalidUnmarshalError
	UnsupportedTypeError  = json.UnsupportedTypeError
	UnsupportedValueError = json.UnsupportedValueError
	MarshalerError        = json.MarshalerError
)

// MarshalIndent is like Marshal but indents the output.
func MarshalIndent(v any, prefix, indent string) ([]byte, error) {
	b, err := Marshal(v)
	if err != nil {
		return nil, err
	}
	// Indented output is usually somewhat under twice the compact size.
	if out, ok := appendIndent(make([]byte, 0, len(b)*2), b, prefix, indent, true); ok {
		return out, nil
	}
	var out bytes.Buffer
	if err := json.Indent(&out, b, prefix, indent); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Valid reports whether data is a valid JSON encoding.
func Valid(data []byte) bool {
	d := decoder{s: unsafe.String(unsafe.SliceData(data), len(data))}
	if end, err := d.skip(d.ws(0)); err == nil && d.ws(end) == len(data) {
		return true
	}
	// Not valid as far as the scanner goes, which stops at a nesting depth
	// encoding/json still accepts; let it have the last word.
	return json.Valid(data)
}

// Compact appends to dst the JSON-encoded src with insignificant space
// characters elided.
func Compact(dst *bytes.Buffer, src []byte) error {
	// The result is never longer than src; make room once.
	dst.Grow(len(src))
	out, ok := appendCompact(dst.AvailableBuffer(), src, false, false)
	if !ok {
		// encoding/json builds the error and leaves dst as it was.
		return json.Compact(dst, src)
	}
	dst.Write(out)
	return nil
}

// Indent appends to dst an indented form of the JSON-encoded src.
func Indent(dst *bytes.Buffer, src []byte, prefix, indent string) error {
	dst.Grow(len(src) + len(src)/2)
	out, ok := appendIndent(dst.AvailableBuffer(), src, prefix, indent, false)
	if !ok {
		// encoding/json builds the error and leaves dst as it was.
		return json.Indent(dst, src, prefix, indent)
	}
	dst.Write(out)
	return nil
}

// appendIndent appends src, one valid JSON value, laid out with every element
// on a line of its own: prefix, then one indent per nesting level. Space
// before the value is dropped and space after it is kept, as encoding/json
// does. It reports false if src is not valid JSON.
//
// trusted says that src is jeson's own compact output, optionally followed by
// a newline: it is then laid out without being validated again.
func appendIndent(dst, src []byte, prefix, indent string, trusted bool) ([]byte, bool) {
	s := unsafe.String(unsafe.SliceData(src), len(src))
	d := decoder{s: s}
	start, end := 0, len(s)
	if trusted {
		for end > 0 && s[end-1] == '\n' {
			end--
		}
	} else {
		start = d.ws(0)
		var err error
		if end, err = d.skip(start); err != nil || d.ws(end) != len(s) {
			return dst, false
		}
		// Trailing space is copied as it is, except that Go versions
		// disagree on a newline followed by more space on the same line.
		// That rare tail is left to encoding/json.
		for k := end; k+1 < len(s); k++ {
			if s[k] == '\n' && s[k+1] != '\n' {
				return dst, false
			}
		}
	}
	depth := 0
	for i := start; i < end; {
		// Copy up to the next byte that changes the layout.
		j := i
	run:
		for j < end {
			switch s[j] {
			case ' ', '\t', '\n', '\r', '"', '{', '}', '[', ']', ',', ':':
				break run
			}
			j++
		}
		dst = append(dst, s[i:j]...)
		if j >= end {
			break
		}
		switch c := s[j]; c {
		case '"':
			k := j + 1
			for {
				k = quoteOrBackslash(s, k)
				if s[k] == '"' {
					break
				}
				k += 2
			}
			dst = append(dst, s[j:k+1]...)
			i = k + 1
			continue
		case '{', '[':
			dst = append(dst, c)
			// An empty object or array stays on one line. The closing
			// bracket is two code points after the opening one.
			if k := d.ws(j + 1); s[k] == c+2 {
				dst = append(dst, c+2)
				i = k + 1
				continue
			}
			depth++
			dst = appendNewline(dst, prefix, indent, depth)
		case '}', ']':
			depth--
			dst = appendNewline(dst, prefix, indent, depth)
			dst = append(dst, c)
		case ',':
			dst = append(dst, ',')
			dst = appendNewline(dst, prefix, indent, depth)
		case ':':
			dst = append(dst, ':', ' ')
		}
		i = j + 1
	}
	return append(dst, s[end:]...), true
}

func appendNewline(dst []byte, prefix, indent string, depth int) []byte {
	dst = append(dst, '\n')
	dst = append(dst, prefix...)
	for range depth {
		dst = append(dst, indent...)
	}
	return dst
}

// HTMLEscape appends to dst the JSON-encoded src with <, >, &, U+2028 and
// U+2029 inside string literals escaped so it is safe to embed in HTML.
func HTMLEscape(dst *bytes.Buffer, src []byte) {
	// Like encoding/json, this rewrites the bytes wherever they occur; in
	// valid JSON that can only be inside string literals.
	out := dst.AvailableBuffer()
	start := 0
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch {
		case c == '<' || c == '>' || c == '&':
			out = append(out, src[start:i]...)
			out = append(out, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xF])
			start = i + 1
		case c == 0xE2 && i+2 < len(src) && src[i+1] == 0x80 && src[i+2]&^1 == 0xA8:
			out = append(out, src[start:i]...)
			out = append(out, '\\', 'u', '2', '0', '2', hexDigits[src[i+2]&0xF])
			start = i + 3
			i += 2
		}
	}
	dst.Write(append(out, src[start:]...))
}
