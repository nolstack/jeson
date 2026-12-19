package jeson

// Fallbacks reports how many calls were answered by encoding/json.
func Fallbacks() int64 { return fallbacks.Load() }

// WordMapsOK reports whether the direct map iteration passed its startup check.
func WordMapsOK() bool { return wordMapsOK }

// FrameEnd feeds s to the stream framing scanner step bytes at a time and
// reports where it sees the value close, or -1 if it does not.
func FrameEnd(s string, step int) int {
	var f frame
	for n := min(step, len(s)); ; n = min(n+step, len(s)) {
		if f.advance(s[:n], 0) {
			return f.off
		}
		if n == len(s) {
			return -1
		}
	}
}

// AppendShortest exposes the float formatter for testing against strconv.
func AppendShortest(dst []byte, neg bool, abs float64) ([]byte, bool) {
	f := abs
	if neg {
		f = -abs
	}
	out, ok, _ := appendShortest(dst, f, abs)
	return out, ok
}

// EncodeFallbacks reports how many Marshal calls were answered by encoding/json.
func EncodeFallbacks() int64 { return encodeFallbacks.Load() }

// WalkCompact exposes the compact-input check for testing.
func WalkCompact(s string, html, seps bool) bool { return walkCompact(s, html, seps) }

// ProductFloat exposes the multiply-based float parser for testing.
func ProductFloat(mant uint64, exp int) (float64, bool) { return productFloat(mant, exp) }

func ValidUTF8(s string) bool { return validUTF8(s) }
