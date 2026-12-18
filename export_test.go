package jeson

// Fallbacks reports how many calls were answered by encoding/json.
func Fallbacks() int64 { return fallbacks.Load() }

// EncodeFallbacks reports how many Marshal calls were answered by encoding/json.
func EncodeFallbacks() int64 { return encodeFallbacks.Load() }
