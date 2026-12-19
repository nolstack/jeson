package jeson

import (
	"math"
	"math/bits"
)

// appendShortest appends abs, a float64 that is not a whole number and lies
// between 1e-3 and 1e15, as the shortest decimal that reads back as the same
// float64, which is what strconv prints. It reports false for the few values
// it leaves to strconv, and whether the result has sixteen digits or more.
//
// abs is m/2^s exactly, with m its 53-bit mantissa. Scaled by 10^k so that it
// has seventeen digits before the point, it is the 128-bit integer N = m*10^k
// over 2^s, and every question below is answered on those integers without
// rounding anywhere:
//
//   - The seventeen-digit value is N>>s, the bits shifted out saying which
//     way it rounds. Seventeen digits always read back as the same float.
//   - A decimal c/10^k reads back as abs exactly when it lies less than half
//     the gap between neighbouring floats away, that is when c*2^s differs
//     from N by less than 10^k/2.
//
// The shortest decimal is found from the long end. If the nearest
// sixteen-digit decimal does not read back, none of sixteen digits or fewer
// does, and it takes seventeen. If it does, a shorter one may: any decimal of
// fifteen digits or fewer that reads back is the nearest fifteen-digit one
// with its trailing zeros dropped, since floats are spaced closer than
// fifteen-digit decimals are.
//
// Left to strconv: a mantissa of all zeros, where the float below is closer
// than the one above and "nearest" no longer decides; and any exact tie, in
// rounding or at the edge of the range that reads back.
func appendShortest(dst []byte, f, abs float64) (out []byte, ok, long bool) {
	neg := f < 0
	b := math.Float64bits(abs)
	frac := b & (1<<52 - 1)
	exp := int(b >> 52)
	if frac == 0 {
		return dst, false, false
	}
	m := frac | 1<<52
	s := 1075 - exp
	if s < 1 || s > 63 {
		return dst, false, false
	}

	// 1233/4096 approximates log10(2). The estimate of the decimal exponent
	// it gives is right or one too low, which makes k right or one too high.
	k := min(16-((exp-1023)*1233)>>12, len(pow10u)-1)
	var hi, lo, n17 uint64
	for {
		if k < 1 {
			return dst, false, false
		}
		hi, lo = bits.Mul64(m, pow10u[k])
		if hi>>s == 0 {
			if n17 = hi<<(64-s) | lo>>s; n17 < 1e17 {
				break
			}
		}
		k--
	}
	if n17 < 1e16 {
		return dst, false, false
	}
	rest := lo & (1<<s - 1) // what was shifted out, in units of 1/2^s
	reach := pow10u[k] / 2

	// Sixteen digits first, rounded to nearest from the exact value: most
	// floats that get here need all seventeen, and if the nearest
	// sixteen-digit decimal does not read back, no shorter one does.
	q16, r := n17/10, n17%10
	if r == 5 && rest == 0 {
		return dst, false, false
	}
	q16 += b2u(r >= 5)
	switch readsBack(q16*10, hi, lo, s, reach) {
	case 0:
		// Seventeen.
		switch half := uint64(1) << (s - 1); {
		case rest > half:
			n17++
		case rest == half:
			return dst, false, false
		}
		return appendScaled(dst, neg, n17, k), true, true
	case -1:
		return dst, false, false
	}

	// Sixteen read back; fifteen or fewer may too, but only if the nearest
	// fifteen-digit decimal lies within half a float's spacing of n17. That
	// spacing, in units of n17's last digit, is 10^k/2^s, below 1e17/2^52,
	// so a fifteen-digit decimal more than 12 units away cannot read back.
	q, r := n17/100, n17%100
	if r > 12 && r < 88 {
		return appendScaled(dst, neg, q16, k-1), true, true
	}
	if r == 50 && rest == 0 {
		return dst, false, false
	}
	q += b2u(r >= 50)
	switch readsBack(q*100, hi, lo, s, reach) {
	case 0:
		return appendScaled(dst, neg, q16, k-1), true, true
	case -1:
		return dst, false, false
	}
	// Trailing zeros come off in steps of eight, four, two and one: q has
	// at most fifteen digits.
	scale := k - 2
	if q%1e8 == 0 {
		q, scale = q/1e8, scale-8
	}
	if q%1e4 == 0 {
		q, scale = q/1e4, scale-4
	}
	if q%100 == 0 {
		q, scale = q/100, scale-2
	}
	if q%10 == 0 {
		q, scale = q/10, scale-1
	}
	if scale < 1 {
		return dst, false, false
	}
	return appendScaled(dst, neg, q, scale), true, false
}

// readsBack compares c*2^s with the 128-bit number hi:lo. It returns 1 if they
// differ by less than reach, -1 if by exactly reach, and 0 otherwise. The
// difference is taken in 128 bits; when it is near enough to matter, its high
// word is all zeros or, for a negative difference, all ones.
func readsBack(c, hi, lo uint64, s int, reach uint64) int {
	dl, borrow := bits.Sub64(lo, c<<s, 0)
	dh, _ := bits.Sub64(hi, c>>(64-s), borrow)
	if dh != 0 {
		if dh != ^uint64(0) || dl == 0 {
			return 0
		}
		dl = -dl
	}
	if dl < reach {
		return 1
	}
	if dl == reach {
		return -1
	}
	return 0
}

// b2u is 1 for true and 0 for false, without a branch.
func b2u(b bool) uint64 {
	var u uint64
	if b {
		u = 1
	}
	return u
}
