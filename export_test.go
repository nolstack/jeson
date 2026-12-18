package jeson

// Fallbacks reports how many calls were answered by encoding/json.
func Fallbacks() int64 { return fallbacks.Load() }
