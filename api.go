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
	return json.Indent(dst, src, prefix, indent)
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
