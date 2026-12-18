package jeson

import (
	"cmp"
	"reflect"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// hop is a pointer to an embedded struct that must be followed, and allocated
// when nil, to reach a promoted field.
type hop struct {
	offset uintptr
	elem   reflect.Type
	fixed  bool // unexported embedded pointer: cannot be allocated
}

type candidate struct {
	name      string
	tagged    bool
	quoted    bool
	omitEmpty bool
	omitZero  bool
	index     []int
	offset    uintptr
	hops      []hop
	typ       reflect.Type
}

type embedded struct {
	typ    reflect.Type
	index  []int
	offset uintptr
	hops   []hop
}

// structFields lists the JSON-visible fields of t with embedded structs
// flattened, applying the Go rules for which of several same-named fields wins:
// the shallowest, then the only tagged one, otherwise none.
func structFields(t reflect.Type) []candidate {
	var found []candidate
	level := []embedded{{typ: t}}
	visited := map[reflect.Type]bool{}
	count := map[reflect.Type]int{}
	for len(level) > 0 {
		var next []embedded
		nextCount := map[reflect.Type]int{}
		for _, e := range level {
			if visited[e.typ] {
				continue
			}
			visited[e.typ] = true
			for i := range e.typ.NumField() {
				sf := e.typ.Field(i)
				ft := sf.Type
				if ft.Name() == "" && ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if sf.Anonymous {
					if !sf.IsExported() && ft.Kind() != reflect.Struct {
						continue
					}
				} else if !sf.IsExported() {
					continue
				}
				tag := sf.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, opts, _ := strings.Cut(tag, ",")
				if !validName(name) {
					name = ""
				}
				index := append(slices.Clone(e.index), i)
				offset := e.offset + sf.Offset

				if name != "" || !sf.Anonymous || ft.Kind() != reflect.Struct {
					c := candidate{
						name: name, tagged: name != "", index: index,
						offset: offset, hops: e.hops, typ: sf.Type,
						quoted:    hasOption(opts, "string") && isScalar(ft.Kind()),
						omitEmpty: hasOption(opts, "omitempty"),
						omitZero:  hasOption(opts, "omitzero"),
					}
					if c.name == "" {
						c.name = sf.Name
					}
					found = append(found, c)
					if count[e.typ] > 1 {
						// The same type embedded twice at one depth: its
						// fields cancel each other out.
						found = append(found, c)
					}
					continue
				}

				if nextCount[ft]++; nextCount[ft] == 1 {
					em := embedded{typ: ft, index: index, offset: offset, hops: e.hops}
					if sf.Type.Kind() == reflect.Pointer {
						em.hops = append(slices.Clone(e.hops), hop{offset: offset, elem: ft, fixed: !sf.IsExported()})
						em.offset = 0
					}
					next = append(next, em)
				}
			}
		}
		level, count = next, nextCount
	}

	slices.SortStableFunc(found, func(a, b candidate) int {
		if c := cmp.Compare(a.name, b.name); c != 0 {
			return c
		}
		if c := cmp.Compare(len(a.index), len(b.index)); c != 0 {
			return c
		}
		if a.tagged != b.tagged {
			if a.tagged {
				return -1
			}
			return 1
		}
		return slices.Compare(a.index, b.index)
	})
	var out []candidate
	for i := 0; i < len(found); {
		j := i + 1
		for j < len(found) && found[j].name == found[i].name {
			j++
		}
		if j == i+1 || len(found[i+1].index) != len(found[i].index) || found[i+1].tagged != found[i].tagged {
			out = append(out, found[i])
		}
		i = j
	}
	slices.SortFunc(out, func(a, b candidate) int { return slices.Compare(a.index, b.index) })
	return out
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c) {
			continue
		}
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) {
			return false
		}
	}
	return true
}

func hasOption(opts, want string) bool {
	for opts != "" {
		var o string
		o, opts, _ = strings.Cut(opts, ",")
		if o == want {
			return true
		}
	}
	return false
}

func isScalar(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// foldKey appends a case-folded form of name to buf: two names match without
// regard to case exactly when their folded forms are equal.
func foldKey(buf []byte, name string) []byte {
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 0x80 {
			return foldKeyUnicode(buf[:0], name)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf = append(buf, c)
	}
	return buf
}

func foldKeyUnicode(buf []byte, name string) []byte {
	for _, r := range name {
		// Walk the fold orbit to its smallest member.
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				r = next
				break
			}
			r = next
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		buf = utf8.AppendRune(buf, r)
	}
	return buf
}
