//go:build go1.24

package jeson

// encoding/json honours the omitzero tag option from Go 1.24 on.
const omitZeroSupported = true
