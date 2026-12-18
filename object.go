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
	start := i

	// Fast path: replay a layout learned from an earlier object. Each entry
	// is one memory compare covering separator, key, colon and whitespace.
	var sh *shape
	if list := n.shapes.Load(); list != nil {
		for _, c := range *list {
			if strings.HasPrefix(s[i:], c.entries[0].pre) {
				sh = c
				break
			}
		}
	}
	k := 0
	if sh != nil {
		entries := sh.entries
		for k < len(entries) {
			e := &entries[k]
			if !strings.HasPrefix(s[i:], e.pre) {
				j := resync(entries, k, s[i:])
				if j < 0 {
					break
				}
				k, e = j, &entries[j]
			}
			i += len(e.pre)
			if i < len(s) && s[i] <= ' ' {
				i = d.ws(i)
			}
			var err error
			if e.field >= 0 {
				f := &n.fields[e.field]
				i, err = d.value(f.node, unsafe.Add(p, f.offset), i)
			} else {
				i, err = d.skip(i)
			}
			if err != nil {
				return i, err
			}
			k++
		}
		if strings.HasPrefix(s[i:], sh.tail) {
			d.depth--
			return i + len(sh.tail), nil
		}
	}
	return d.objectSlow(n, p, sh, start, i, k > 0)
}

// resync finds a later entry matching rest, for objects that omit optional
// keys. Entries after the first begin with a comma, so they are only valid
// once a value has been consumed.
func resync(entries []shapeEntry, k int, rest string) int {
	if k == 0 {
		return -1
	}
	for j := k + 1; j < len(entries) && j <= k+resyncWindow; j++ {
		if strings.HasPrefix(rest, entries[j].pre) {
			return j
		}
	}
	return -1
}

// objectSlow parses the rest of an object key by key. i is either just past
// '{' or just past a value, as told by after. While the node still has relearn
// budget it re-reads the object from start and records its layout.
func (d *decoder) objectSlow(n *node, p unsafe.Pointer, sh *shape, start, i int, after bool) (int, error) {
	s := d.s
	learn := n.relearns.Load() < maxRelearns
	var rec []shapeEntry
	if learn {
		n.relearns.Add(1)
		i, after = start, false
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
				n.remember(sh, &shape{entries: rec, tail: strings.Clone(s[gap : i+1])})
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
			j, _ := d.strEnd(i + 1)
			if j >= len(s) || s[j] != '"' {
				return i, errBail
			}
			if found, ok := n.find(s[i+1 : j]); ok {
				idx = found
			}
			i = j + 1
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
				rec = append(rec, shapeEntry{pre: strings.Clone(s[gap:i]), field: int32(idx)})
			}
		}

		var err error
		if idx >= 0 {
			next = idx + 1
			i, err = d.value(fields[idx].node, unsafe.Add(p, fields[idx].offset), i)
		} else {
			i, err = d.skip(i)
		}
		if err != nil {
			return i, err
		}
		gap = i
		after = true
	}
}

func (n *node) find(name string) (int, bool) {
	var buf [64]byte
	if len(name) > len(buf) {
		return 0, false
	}
	for k := range len(name) {
		c := name[k]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[k] = c
	}
	idx, ok := n.byFold[string(buf[:len(name)])]
	return idx, ok
}
