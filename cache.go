package jeson

import (
	"encoding/binary"
	"sync/atomic"
	"unsafe"
)

// typeCache is a small direct-mapped cache in front of the plan maps: one
// atomic load and a compare for a type seen recently, instead of a map lookup
// on every call.
type typeCache[T any] struct {
	slots [256]atomic.Pointer[typeEntry[T]]
}

type typeEntry[T any] struct {
	typ unsafe.Pointer
	val *T
}

func typeSlot(typ unsafe.Pointer) uint8 {
	return uint8(uint64(uintptr(typ)) * 0x9E3779B97F4A7C15 >> 56)
}

func (c *typeCache[T]) get(typ unsafe.Pointer) (*T, bool) {
	if e := c.slots[typeSlot(typ)].Load(); e != nil && e.typ == typ {
		return e.val, true
	}
	return nil, false
}

func (c *typeCache[T]) put(typ unsafe.Pointer, val *T) {
	c.slots[typeSlot(typ)].Store(&typeEntry[T]{typ, val})
}

const digitPairs = "00010203040506070809" +
	"10111213141516171819" +
	"20212223242526272829" +
	"30313233343536373839" +
	"40414243444546474849" +
	"50515253545556575859" +
	"60616263646566676869" +
	"70717273747576777879" +
	"80818283848586878889" +
	"90919293949596979899"

// appendUint appends u in decimal. Up to four digits are written directly.
// Longer numbers are cut into blocks of eight and four digits whose divisions
// do not depend on one another, and every full block of eight is written with
// one eight-byte store.
func appendUint(b []byte, u uint64) []byte {
	switch {
	case u < 10000:
		return appendUpTo4(b, u)
	case u < 1e8:
		return appendUpTo8(b, u)
	case u < 1e16:
		hi := u / 1e8
		return appendEight(appendUpTo8(b, hi), u-hi*1e8)
	}
	top := u / 1e16
	rest := u - top*1e16
	mid := rest / 1e8
	return appendEight(appendEight(appendUpTo4(b, top), mid), rest-mid*1e8)
}

// appendUpTo4 appends u, below 10000.
func appendUpTo4(b []byte, u uint64) []byte {
	if u < 10 {
		return append(b, byte('0'+u))
	}
	if u < 100 {
		return append(b, digitPairs[u*2], digitPairs[u*2+1])
	}
	q := u / 100
	r := (u - q*100) * 2
	if q < 10 {
		return append(b, byte('0'+q), digitPairs[r], digitPairs[r+1])
	}
	return append(b, digitPairs[q*2], digitPairs[q*2+1], digitPairs[r], digitPairs[r+1])
}

// appendUpTo8 appends u, below 1e8.
func appendUpTo8(b []byte, u uint64) []byte {
	if u < 10000 {
		return appendUpTo4(b, u)
	}
	hi := u / 10000
	w := fourDigits(u - hi*10000)
	return binary.LittleEndian.AppendUint32(appendUpTo4(b, hi), uint32(w))
}

// appendEight appends u, below 1e8, as exactly eight digits.
func appendEight(b []byte, u uint64) []byte {
	return binary.LittleEndian.AppendUint64(b, eightDigits(u))
}

// eightDigits returns u, below 1e8, as eight ASCII digits in one word, the
// first digit in the lowest byte. All digits are found at once: u is split
// into two four-digit halves in 32-bit lanes, each lane into two two-digit
// halves in 16-bit lanes, and each of those into two digits in bytes. Every
// division is a multiply and a shift that is exact for the range its lane
// holds: x/100 as x*5243>>19 for x below 43699, x/10 as x*103>>10 for x
// below 179. No lane overflows into the next.
func eightDigits(u uint64) uint64 {
	hi := u / 10000
	v := hi | (u-hi*10000)<<32
	q := (v * 5243 >> 19) & 0x0000007F_0000007F
	v = q | (v-q*100)<<16
	t := (v * 103 >> 10) & 0x000F000F_000F000F
	v = t | (v-t*10)<<8
	return v | 0x30303030_30303030
}

// fourDigits returns u, below 10000, as four ASCII digits in the low bytes of
// a word, the first digit lowest.
func fourDigits(u uint64) uint64 {
	q := u / 100
	r := u - q*100
	return uint64(digitPairs[q*2]) | uint64(digitPairs[q*2+1])<<8 |
		uint64(digitPairs[r*2])<<16 | uint64(digitPairs[r*2+1])<<24
}

func appendInt(b []byte, v int64) []byte {
	if v >= 0 {
		return appendUint(b, uint64(v))
	}
	// Negating as unsigned also covers the smallest int64.
	return appendUint(append(b, '-'), -uint64(v))
}
