package jeson

import (
	"math"
	"math/bits"
)

// pow10u holds the powers of ten that fit in a uint64.
var pow10u = [...]uint64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9,
	1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19,
}

// exactFloat returns the float64 nearest to mant * 10^exp, for exp within
// plus or minus 19. It works in exact integer arithmetic, so the result is
// correctly rounded: a product of two 64-bit numbers is formed in full, and a
// quotient is taken to 64 bits with the remainder kept as a sticky bit. It
// reports false when exp is out of range.
func exactFloat(mant uint64, exp int) (float64, bool) {
	switch {
	case mant == 0:
		return 0, true
	case exp >= 0:
		if exp >= len(pow10u) {
			return 0, false
		}
		hi, lo := bits.Mul64(mant, pow10u[exp])
		return roundBits(hi, lo, 0, false), true
	case -exp >= len(pow10u):
		return 0, false
	}

	// mant / 10^k. Shift both until their top bits are set; the ratio of the
	// shifted values then lies between one half and two, and dividing with
	// 63 or 64 extra bits below gives a quotient that fills a word.
	div := pow10u[-exp]
	lm, ld := bits.LeadingZeros64(mant), bits.LeadingZeros64(div)
	m, d := mant<<lm, div<<ld
	var q, r uint64
	shift := 64
	if m >= d {
		q, r = bits.Div64(m>>1, m<<63, d)
		shift = 63
	} else {
		q, r = bits.Div64(m, 0, d)
	}
	return roundBits(0, q, ld-lm-shift, r != 0), true
}

// roundBits returns the float64 nearest to n * 2^exp2, where n is the 128-bit
// integer hi:lo and sticky says that the true value is slightly above it.
// Ties go to the even mantissa. n must be nonzero, and wider than 53 bits if
// sticky is set.
func roundBits(hi, lo uint64, exp2 int, sticky bool) float64 {
	width := bits.Len64(lo)
	if hi != 0 {
		width = 64 + bits.Len64(hi)
	}
	drop := width - 53
	if drop <= 0 {
		return math.Ldexp(float64(lo), exp2)
	}

	// Split n into the 53 bits that are kept and the bits that are dropped.
	var keep, rest, half uint64
	var restHigh bool // a dropped bit of hi is set
	switch {
	case drop < 64:
		keep = hi<<(64-drop) | lo>>drop
		rest = lo & (1<<drop - 1)
		half = 1 << (drop - 1)
	case drop == 64:
		keep = hi
		rest = lo
		half = 1 << 63
	default:
		keep = hi >> (drop - 64)
		rest = hi & (1<<(drop-64) - 1)
		half = 1 << (drop - 65)
		restHigh = lo != 0
	}
	if drop > 64 {
		// The dropped bits are rest (from hi) followed by all of lo.
		switch {
		case rest > half || (rest == half && (restHigh || sticky)):
			keep++
		case rest == half:
			keep += keep & 1
		}
	} else {
		switch {
		case rest > half || (rest == half && sticky):
			keep++
		case rest == half:
			keep += keep & 1
		}
	}
	return math.Ldexp(float64(keep), exp2+drop)
}
