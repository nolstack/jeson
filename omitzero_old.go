//go:build !go1.24

package jeson

// Before Go 1.24 encoding/json ignores the omitzero tag option.
const omitZeroSupported = false
