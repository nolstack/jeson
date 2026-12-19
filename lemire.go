package jeson

import (
	"math"
	"math/big"
	"math/bits"
)

// productFloat returns the float64 nearest to mant * 10^exp by the method of
// Eisel and Lemire (D. Lemire, "Number Parsing at a Gigabyte per Second",
// Software: Practice and Experience, 2021): a multiply by a 128-bit
// approximation of 5^exp in place of any division. It reports false when exp
// is outside the table or when the approximation leaves the rounding
// undecided, which callers settle exactly instead.
//
// Write 10^exp as 5^exp * 2^exp and 5^exp as T * 2^e with T a 128-bit
// integer, 2^127 <= T < 2^128: exact for exp >= 0 in this range, and for
// exp < 0 the floor of the true value, under it by less than one. Shift mant
// so its top bit is set, w = mant << l, and take R, the top 128 bits of the
// 192-bit product w * T. R falls short of the exact top 128 bits by less than
// two units: under one for the bits below R that are dropped, under one for
// the truncation of T. R has its top bit at 127 or 126; its 53 bits from
// there are the float's significand, the rest decide the rounding. The
// rounding is certain unless the rest lies within two units below one half
// or exactly at it, which is when false is returned.
func productFloat(mant uint64, exp int) (float64, bool) {
	if mant == 0 {
		return 0, true
	}
	if exp < -pow5Range || exp > pow5Range {
		return 0, false
	}
	t := &pow5Table[exp+pow5Range]
	l := bits.LeadingZeros64(mant)
	w := mant << l
	h1, l1 := bits.Mul64(w, t.hi)
	h2, l2 := bits.Mul64(w, t.lo)
	mid, carry := bits.Add64(l1, h2, 0)
	top := h1 + carry

	// The significand is top >> sh, top being R's high word: 11 bits come
	// off when R's top bit is at 127, 10 when it is at 126. What is left of
	// top, with mid below it, is the rest, compared with one half, halfHi:0.
	sh := 10 + uint(top>>63)
	m := top >> sh
	restHi := top & (1<<sh - 1)
	halfHi := uint64(1) << (sh - 1)
	// When T is exact, as it is for exp from 0 to 55, and nothing below R
	// was dropped, R is the exact product: the rest is compared with one
	// half as it is, and a tie goes to the even significand.
	exact := exp >= 0 && exp <= 55 && l2 == 0
	switch {
	case exact:
		if restHi > halfHi || restHi == halfHi && (mid != 0 || m&1 == 1) {
			m++
			if m == 1<<53 {
				m >>= 1
				sh++
			}
		}
	case restHi < halfHi-1 || restHi == halfHi-1 && mid <= math.MaxUint64-2:
		// Below one half by more than the shortfall: round down.
	case restHi > halfHi || restHi == halfHi && mid != 0:
		m++
		if m == 1<<53 {
			m >>= 1
			sh++
		}
	default:
		return 0, false
	}
	// mant * 10^exp ~ R * 2^(64-l+e+exp) and m = top >> sh = R >> (64+sh),
	// so the value is m * 2^E; the biased exponent counts from the
	// significand's top bit.
	e := 128 + int(sh) - l + t.e + exp
	biased := e + 52 + 1023
	if biased < 1 || biased > 2046 {
		return 0, false
	}
	return math.Float64frombits(uint64(biased)<<52 | m&(1<<52-1)), true
}

// pow5Range bounds the decimal exponents productFloat covers. JSON numbers
// with a 19-digit mantissa and an exponent beyond it are rare.
const pow5Range = 64

// pow5 is 5^q as T * 2^e, T = hi:lo with its top bit set.
type pow5 struct {
	hi, lo uint64
	e      int
}

// pow5Table holds 5^q for q from -pow5Range to pow5Range: exact where it
// fits in 128 bits, rounded down otherwise. It is computed once at startup.
var pow5Table = func() (t [2*pow5Range + 1]pow5) {
	one := big.NewInt(1)
	for q := -pow5Range; q <= pow5Range; q++ {
		p := new(big.Int).Exp(big.NewInt(5), big.NewInt(int64(abs(q))), nil)
		var v *big.Int
		var e int
		if q >= 0 {
			// Shift 5^q so it has 128 bits; below 2^128 the shift is to
			// the left and nothing is lost.
			n := p.BitLen()
			if n <= 128 {
				v = new(big.Int).Lsh(p, uint(128-n))
			} else {
				v = new(big.Int).Rsh(p, uint(n-128))
			}
			e = n - 128
		} else {
			// floor(2^b / 5^-q) with b chosen to give 128 bits: 5^-q is
			// not a power of two, so the quotient is below 2^128.
			b := 127 + p.BitLen()
			v = new(big.Int).Div(new(big.Int).Lsh(one, uint(b)), p)
			e = -b
		}
		words := v.Bits()
		var hi, lo uint64
		if bits.UintSize == 64 {
			lo, hi = uint64(words[0]), uint64(words[1])
		} else {
			lo = uint64(words[0]) | uint64(words[1])<<32
			hi = uint64(words[2]) | uint64(words[3])<<32
		}
		t[q+pow5Range] = pow5{hi, lo, e}
	}
	return t
}()

func abs(q int) int {
	if q < 0 {
		return -q
	}
	return q
}
