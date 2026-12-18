package jeson

import (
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

// appendUint appends u in decimal. One- and two-digit numbers are written
// directly; longer ones are built two digits at a time from the right.
func appendUint(b []byte, u uint64) []byte {
	if u < 10 {
		return append(b, byte('0'+u))
	}
	if u < 100 {
		return append(b, digitPairs[u*2], digitPairs[u*2+1])
	}
	var buf [20]byte
	i := len(buf)
	for u >= 100 {
		q := u / 100
		r := (u - q*100) * 2
		i -= 2
		buf[i], buf[i+1] = digitPairs[r], digitPairs[r+1]
		u = q
	}
	if u >= 10 {
		i -= 2
		buf[i], buf[i+1] = digitPairs[u*2], digitPairs[u*2+1]
	} else {
		i--
		buf[i] = byte('0' + u)
	}
	return append(b, buf[i:]...)
}

func appendInt(b []byte, v int64) []byte {
	if v >= 0 {
		return appendUint(b, uint64(v))
	}
	// Negating as unsigned also covers the smallest int64.
	return appendUint(append(b, '-'), -uint64(v))
}
