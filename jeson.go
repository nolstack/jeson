// Package jeson is a JSON codec that follows encoding/json semantics. Inputs
// it cannot decode itself, including every malformed input, are handed to
// encoding/json so that results and errors match the standard library.
//
// When Unmarshal returns an error, the contents of v are unspecified.
package jeson

import (
	"encoding/json"
	"sync/atomic"
	"unsafe"
)

// fallbacks counts calls answered by encoding/json; tests assert on it.
var fallbacks atomic.Int64

type eface struct {
	typ, data unsafe.Pointer
}

// Unmarshal parses data into v with encoding/json semantics.
func Unmarshal(data []byte, v any) error {
	e := (*eface)(unsafe.Pointer(&v))
	if root := lookup(e.typ, v); root != nil && e.data != nil {
		d := decoder{s: unsafe.String(unsafe.SliceData(data), len(data))}
		d.spaced = spacedLayout(d.s)
		i, err := d.value(root, e.data, d.ws(0))
		d.release()
		if err == nil && d.ws(i) == len(d.s) {
			return nil
		}
	}
	fallbacks.Add(1)
	return json.Unmarshal(data, v)
}
