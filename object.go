package jeson

import (
	"strings"
	"unsafe"
)

const (
	resyncWindow = 4
	maxRelearns  = 16
	maxShapeLen  = 512
)

func (d *decoder) object(n *node, p unsafe.Pointer, i int) (int, error) {
	s := d.s
	if s[i] != '{' {
		return i, errBail
	}
	if d.depth++; d.depth > maxDepth {
		return i, errBail
	}
	i++

	// Fast path: replay a layout learned from an earlier object. Each entry
	// is one memory compare covering separator, key, colon and whitespace.
	var sh *shape
	if list := n.shapes.Load(); list != nil {
		// The layout that matched last time is tried first.
		shapes := *list
		hot := int(n.hot.Load())
		if hot < len(shapes) && shapes[hot].entries[0].at(s, i) {
			sh = shapes[hot]
		} else {
			for idx, c := range shapes {
				if idx != hot && c.entries[0].at(s, i) {
					sh = c
					n.hot.Store(int32(idx))
					break
				}
			}
		}
	}
	k := 0
	if sh != nil {
		entries := sh.entries
		// Picking the layout already matched its first entry.
		e := &entries[0]
		for {
			i += len(e.pre)
			if i < len(s) && s[i] <= ' ' {
				i = d.ws(i)
			}
			var err error
			if e.field >= 0 {
				i, err = d.field(&n.fields[e.field], p, i)
			} else if at := i; d.memoEnd != 0 && i == d.memoAt {
				i = d.memoEnd
			} else if i, err = d.skip(i); err == errShort {
				d.shortAt = at
			}
			if err != nil {
				return i, err
			}
			if k++; k == len(entries) {
				break
			}

			e = &entries[k]
			var hit bool
			if e.short && i+16 <= len(s) {
				hit = (load64(s, i)^e.lo)&e.mlo|(load64(s, i+8)^e.hi)&e.mhi == 0
			} else {
				hit = strings.HasPrefix(s[i:], e.pre)
			}
			if !hit {
				// Most misses are an object that leaves out its last
				// keys and simply ends here.
				if sh.plainTail && i < len(s) && s[i] == '}' {
					d.depth--
					return i + 1, nil
				}
				j := resync(entries, k, s, i)
				if j < 0 {
					// Objects of one type that start alike and then
					// differ, as tagged unions do: another layout may
					// go on from here.
					alt := n.alike(sh, k, s, i)
					if alt == nil {
						break
					}
					sh, entries, j = alt, alt.entries, k
				}
				k, e = j, &entries[j]
			}
		}
		if sh.plainTail {
			if i < len(s) && s[i] == '}' {
				d.depth--
				return i + 1, nil
			}
		} else if strings.HasPrefix(s[i:], sh.tail) {
			d.depth--
			return i + len(sh.tail), nil
		}
	}
	return d.objectSlow(n, p, sh, k, i)
}

// alike returns a layout other than cur whose entry k matches the input at
// i, and makes it the one tried first next time.
func (n *node) alike(cur *shape, k int, s string, i int) *shape {
	list := n.shapes.Load()
	if list == nil {
		return nil
	}
	for idx, c := range *list {
		if c != cur && k < len(c.entries) && c.entries[k].at(s, i) {
			n.hot.Store(int32(idx))
			return c
		}
	}
	return nil
}

// at reports whether the input continues with this entry's bytes at i.
func (e *shapeEntry) at(s string, i int) bool {
	if e.short && i+16 <= len(s) {
		return (load64(s, i)^e.lo)&e.mlo|(load64(s, i+8)^e.hi)&e.mhi == 0
	}
	return strings.HasPrefix(s[i:], e.pre)
}

// mayLearn rations layout recording: freely at first, then once every 32
// objects that needed the slow path, so a type can still adapt later on.
func (n *node) mayLearn() bool {
	c := n.relearns.Add(1)
	return c <= maxRelearns || c&31 == 0
}

// resync finds a later entry matching rest, for objects that omit optional
// keys. Entries after the first begin with a comma, so they are only valid
// once a value has been consumed.
func resync(entries []shapeEntry, k int, s string, i int) int {
	if k == 0 {
		return -1
	}
	for j := k + 1; j < len(entries) && j <= k+resyncWindow; j++ {
		if entries[j].at(s, i) {
			return j
		}
	}
	return -1
}

// objectSlow parses the rest of an object key by key, after the first k
// entries of sh were replayed. i is just past '{' when k is zero and just past
// a value otherwise. When allowed it records the layout: the replayed entries,
// including optional ones this object left out, followed by what it reads.
func (d *decoder) objectSlow(n *node, p unsafe.Pointer, sh *shape, k, i int) (int, error) {
	s := d.s
	after := k > 0
	learn := n.mayLearn()
	var rec []shapeEntry
	if learn && sh != nil {
		rec = append(make([]shapeEntry, 0, len(sh.entries)+4), sh.entries[:k]...)
	}

	fields := n.fields
	next := 0
	gap := i
	for {
		i = d.ws(i)
		if i >= len(s) {
			return i, errBail
		}
		if s[i] == '}' {
			if learn && len(rec) > 0 {
				tail := strings.Clone(s[gap : i+1])
				// A layout that ran to its end and was followed by more
				// keys is replaced by the longer one. One that was left
				// midway stays: this object is laid out differently, and
				// is remembered beside it.
				old := sh
				if sh != nil && k < len(sh.entries) {
					old = nil
				}
				n.remember(old, &shape{entries: rec, tail: tail, plainTail: tail == "}"})
			}
			d.depth--
			return i + 1, nil
		}
		if after {
			if s[i] != ',' {
				return i, errBail
			}
			i = d.ws(i + 1)
		}
		if i >= len(s) || s[i] != '"' {
			return i, errBail
		}

		// Keys usually arrive in declaration order, so try the next field first.
		idx := -1
		if next < len(fields) && strings.HasPrefix(s[i:], fields[next].key) {
			idx = next
			i += len(fields[next].key)
		} else {
			name, end, _, err := d.text(i + 1)
			if err != nil {
				return end, err
			}
			if found, ok := n.find(name); ok {
				idx = found
			}
			i = end
		}

		i = d.ws(i)
		if i >= len(s) || s[i] != ':' {
			return i, errBail
		}
		i = d.ws(i + 1)

		if learn {
			if len(rec) >= maxShapeLen || i-gap > maxShapeLen {
				learn, rec = false, nil
			} else {
				rec = append(rec, newShapeEntry(strings.Clone(s[gap:i]), idx))
			}
		}

		var err error
		if idx >= 0 {
			next = idx + 1
			i, err = d.field(&fields[idx], p, i)
		} else if at := i; d.memoEnd != 0 && i == d.memoAt {
			i = d.memoEnd
		} else if i, err = d.skip(i); err == errShort {
			d.shortAt = at
		}
		if err != nil {
			return i, err
		}
		gap = i
		after = true
	}
}

// field decodes the value at s[i] into field f of the struct at p.
func (d *decoder) field(f *field, p unsafe.Pointer, i int) (int, error) {
	if f.hops == nil {
		return d.value(f.node, unsafe.Add(p, f.offset), i)
	}
	// A null aimed through an embedded pointer is left to encoding/json.
	if i < len(d.s) && d.s[i] == 'n' {
		return i, errBail
	}
	fp, ok := f.addr(p)
	if !ok {
		return i, errBail
	}
	return d.value(f.node, fp, i)
}

// find resolves a key to a field index: an exact match first, then a
// case-insensitive one.
func (n *node) find(name string) (int, bool) {
	if idx, ok := n.byExact[name]; ok {
		return idx, true
	}
	var buf [64]byte
	idx, ok := n.byFold[string(foldKey(buf[:0], name))]
	return idx, ok
}
