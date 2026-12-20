package jeson

import (
	"math/bits"
	"strings"
	"sync/atomic"
	"unsafe"
)

// Object keys repeat heavily, so decoded keys are shared through a small
// fixed-size cache instead of being allocated every time.
const (
	internSlots  = 512
	internMaxLen = 32
)

type internSlot struct {
	key  atomic.Pointer[string]
	miss atomic.Uint32
}

var internTable [internSlots]internSlot

// objectSizes remembers how many members an object starting with a given key
// had last time, to size the next map for it.
var objectSizes [256]atomic.Uint32

func hashKey(s string) uint64 {
	h := uint64(len(s))
	if len(s) >= 8 {
		h ^= load64(s, 0) ^ bits.RotateLeft64(load64(s, len(s)-8), 23)
	} else {
		for i := 0; i < len(s); i++ {
			h = h<<8 | uint64(s[i])
		}
	}
	h *= 0x9E3779B97F4A7C15
	return h ^ h>>29
}

// intern returns a string equal to raw that does not alias the input.
func intern(raw string) string {
	if len(raw) == 0 || len(raw) > internMaxLen {
		return strings.Clone(raw)
	}
	slot := &internTable[hashKey(raw)%internSlots]
	cached := slot.key.Load()
	if cached != nil && *cached == raw {
		return *cached
	}
	out := strings.Clone(raw)
	// Replace an occupied slot only now and then, so a stream of unique keys
	// does not keep evicting the ones that do repeat.
	if cached == nil || slot.miss.Add(1)&7 == 0 {
		slot.key.Store(&out)
	}
	return out
}

// Short string values repeat too: states, codes, units, names. They get a
// table of their own, so that values seen once do not push out the keys.
const (
	valueSlots  = 512
	valueMaxLen = 16
)

// valueCell holds a short value and its bytes in one allocation, so that
// offering it to the table costs nothing more.
type valueCell struct {
	s string
	b [valueMaxLen]byte
}

type valueSlot struct {
	cell atomic.Pointer[valueCell]
	miss atomic.Uint32
}

var valueTable [valueSlots]valueSlot

// internValue returns a string equal to raw, of at most valueMaxLen bytes,
// that does not alias the input: the cached one when the table has it, with
// no allocation, or else a new copy, which replaces an occupied slot only
// every eighth miss so that values seen once do not keep evicting the ones
// that repeat.
func internValue(raw string) string {
	slot := &valueTable[hashKey(raw)%valueSlots]
	cached := slot.cell.Load()
	if cached != nil && cached.s == raw {
		return cached.s
	}
	c := new(valueCell)
	copy(c.b[:], raw)
	c.s = unsafe.String(&c.b[0], len(raw))
	if cached == nil || slot.miss.Add(1)&7 == 0 {
		slot.cell.Store(c)
	}
	return c.s
}
