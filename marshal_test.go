package jeson_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"net"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nolstack/jeson"
)

func checkMarshal(t testing.TB, v any) {
	t.Helper()
	want, wantErr := json.Marshal(v)
	got, gotErr := jeson.Marshal(v)
	if errText(wantErr) != errText(gotErr) {
		t.Errorf("%T %+v:\nstd   err %v\njeson err %v", v, v, wantErr, gotErr)
	} else if string(want) != string(got) {
		t.Errorf("%T:\nwant %s\ngot  %s", v, want, got)
	}
	// The indented form is written by the encoder itself, so it gets the
	// same comparison.
	for _, style := range [][2]string{{"", "  "}, {">", "\t"}, {"", ""}} {
		want, wantErr := json.MarshalIndent(v, style[0], style[1])
		got, gotErr := jeson.MarshalIndent(v, style[0], style[1])
		if errText(wantErr) != errText(gotErr) {
			t.Errorf("indent %q %T %+v:\nstd   err %v\njeson err %v", style, v, v, wantErr, gotErr)
		} else if string(want) != string(got) {
			t.Errorf("indent %q %T:\nwant %s\ngot  %s", style, v, want, got)
		}
	}
}

// Marshalers in every receiver combination.
type valM struct{ N int }

func (v valM) MarshalJSON() ([]byte, error) { return fmt.Appendf(nil, `{"valM": %d}`, v.N), nil }

type ptrM struct{ N int }

func (p *ptrM) MarshalJSON() ([]byte, error) { return fmt.Appendf(nil, `[ "ptrM" , %d ]`, p.N), nil }

type valTM struct{ N int }

func (v valTM) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "valTM<%d>&", v.N), nil }

type ptrTM struct{ N int }

func (p *ptrTM) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "ptrTM %d", p.N), nil }

// ptrMvalTM has a pointer-receiver MarshalJSON and a value-receiver
// MarshalText: which one applies depends on addressability.
type ptrMvalTM struct{ N int }

func (p *ptrMvalTM) MarshalJSON() ([]byte, error) { return fmt.Appendf(nil, `"json %d"`, p.N), nil }
func (v ptrMvalTM) MarshalText() ([]byte, error)  { return fmt.Appendf(nil, "text %d", v.N), nil }

type valMptrTM struct{ N int }

func (v valMptrTM) MarshalJSON() ([]byte, error)  { return fmt.Appendf(nil, `"json %d"`, v.N), nil }
func (p *valMptrTM) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "text %d", p.N), nil }

type failM struct{}

func (failM) MarshalJSON() ([]byte, error) { return nil, errors.New("failM: no") }

type badM struct{ out string }

func (b badM) MarshalJSON() ([]byte, error) { return []byte(b.out), nil }

type mapM map[string]int

func (m mapM) MarshalJSON() ([]byte, error) { return fmt.Appendf(nil, `%d`, len(m)), nil }

type byteM uint8

func (b byteM) MarshalJSON() ([]byte, error) { return fmt.Appendf(nil, `"b%d"`, uint8(b)), nil }

type keyTM struct{ A, B int }

func (k keyTM) MarshalText() ([]byte, error) { return fmt.Appendf(nil, "%d:%d", k.A, k.B), nil }

type zeroPtr struct{ N int }

func (z *zeroPtr) IsZero() bool { return z == nil || z.N == 42 }

type methods struct {
	V   valM
	P   ptrM
	T   valTM
	PT  ptrTM
	X   ptrMvalTM
	Y   valMptrTM
	PV  *valM
	PP  *ptrM
	PX  *ptrMvalTM
	Vs  []ptrM
	Arr [2]ptrM
	Map map[string]ptrM
	MX  map[string]ptrMvalTM
	Any any
	M   mapM
	Bs  []byteM
}

type omits struct {
	B   bool           `json:"b,omitempty"`
	I   int            `json:"i,omitempty"`
	U8  uint8          `json:"u8,omitempty"`
	F   float64        `json:"f,omitempty"`
	F32 float32        `json:"f32,omitempty"`
	S   string         `json:"s,omitempty"`
	P   *int           `json:"p,omitempty"`
	L   []int          `json:"l,omitempty"`
	M   map[string]int `json:"m,omitempty"`
	A   [0]int         `json:"a,omitempty"`
	A2  [2]int         `json:"a2,omitempty"`
	E   any            `json:"e,omitempty"`
	St  base           `json:"st,omitempty"`
	T   time.Time      `json:"t,omitempty"`

	ZT  time.Time `json:"zt,omitzero"`
	ZI  int       `json:"zi,omitzero"`
	ZS  base      `json:"zs,omitzero"`
	ZP  zeroPtr   `json:"zp,omitzero"`
	ZPP *zeroPtr  `json:"zpp,omitzero"`
	ZE  any       `json:"ze,omitzero,omitempty"`
}

type directs struct {
	One  struct{ P *int }
	Arr  [1]*edge
	Wrap struct{ M map[string]int }
	Any1 any
	Any2 any
	Any3 any
	Err  error
	Str  fmt.Stringer
}

type htmlKeys struct {
	A string `json:"<a&b>"`
	B string `json:"plain"`
}

type selfRef struct {
	Name string
	Next *selfRef
}

func marshalValues() []any {
	seven := 7
	allCtl := make([]byte, 0, 40)
	for c := range byte(0x20) {
		allCtl = append(allCtl, c)
	}
	cycle := &selfRef{Name: "loop"}
	cycle.Next = cycle
	deep := &selfRef{Name: "end"}
	for range 1100 {
		deep = &selfRef{Name: "n", Next: deep}
	}
	raw := json.RawMessage(`{"a": [1, 2], "h": "<&>"}`)
	fullMethods := methods{
		V: valM{1}, P: ptrM{2}, T: valTM{3}, PT: ptrTM{4}, X: ptrMvalTM{5}, Y: valMptrTM{6},
		PV: &valM{7}, PP: &ptrM{8}, PX: &ptrMvalTM{9},
		Vs: []ptrM{{10}, {11}}, Arr: [2]ptrM{{12}, {13}},
		Map: map[string]ptrM{"k": {14}}, MX: map[string]ptrMvalTM{"k": {15}},
		Any: ptrM{16}, M: mapM{"a": 1}, Bs: []byteM{1, 2},
	}
	return []any{
		nil, true, false, 0, -1, int64(math.MinInt64), uint64(math.MaxUint64), int8(-128), uint8(255), uintptr(9),
		0.0, math.Copysign(0, -1), 1.0, -1.5, 0.1, 1e20, 1e21, 1e22, 1e-6, 1e-7, 123456789.123, 5e-324,
		math.MaxFloat64, 1e15, 999999999999999.0, 1e15 + 0.5, 4503599627370497.5, float64(1 << 53),
		float32(0.1), float32(1e21), float32(1e20), float32(1e-7), float32(1e-6), float32(16777216), float32(3.4e38),
		math.NaN(), math.Inf(1), float32(math.Inf(-1)),
		[]float64{1, 2.5, 1e100, 1e-100}, []float32{1, 2.5},

		"", "plain", "with \"quotes\" and \\ backslash", string(allCtl), "html <b>&amp;</b>",
		"line\u2028sep\u2029para", "bad \xff utf8 \xe2\x80 end", "\x7f del", "héllo wörld ☕ 😀",
		strings.Repeat("a", 100), strings.Repeat("a", 37) + "\n" + strings.Repeat("b", 41),
		strings.Repeat("é", 20), "1234567<", "12345678&", "123456789>", "\xe2\x80\xa8 raw sep",
		myStr("named"), json.Number(""), json.Number("12.50"), json.Number("bad"), json.Number("1e5"),

		[]byte(nil), []byte{}, []byte("hello"), [3]byte{1, 2, 3}, []byteM{1, 2}, []uint8{0, 255},
		[]int(nil), []int{}, []int{1, 2, 3}, [0]int{}, [2]string{"a", "b"}, []any{1, "a", nil, []any{}},
		[][]string{{"a"}, nil, {}},

		map[string]int(nil), map[string]int{}, map[string]int{"b": 2, "a": 1, "<c>": 3},
		map[int]string{3: "c", -1: "a", 20: "b"}, map[uint8]bool{2: true, 10: false},
		map[myStr]any{"z": 1, "a": []int{1}}, map[keyTM]int{{1, 2}: 1, {0, 5}: 2},
		map[string]any{"n": nil, "s": "x", "m": map[string]any{"k": 1.5}, "l": []any{true}},
		map[string]string{"k": "v", "a": "<x>"}, map[string]string(nil),
		map[float64]int{1: 1}, map[string]chan int{"c": nil}, map[string]ptrM{"a": {1}},
		map[string]*ptrM{"a": {1}, "b": nil}, map[string]valTM{"a": {1}},
		map[bool]int{true: 1},

		valM{1}, &valM{2}, ptrM{3}, &ptrM{4}, valTM{5}, &valTM{6}, ptrTM{7}, &ptrTM{8},
		ptrMvalTM{9}, &ptrMvalTM{10}, valMptrTM{11}, &valMptrTM{12},
		(*valM)(nil), (*ptrM)(nil), (*valTM)(nil), mapM(nil), mapM{"a": 1},
		[]valM{{1}}, []ptrM{{1}}, [1]ptrM{{1}}, &[1]ptrM{{1}}, []*ptrM{{1}, nil},
		failM{}, &failM{}, []any{1, failM{}},
		badM{`{"a":}`}, badM{``}, badM{` [1, 2 , "<&>" ] `}, badM{"\"\u2028\""}, badM{`1 2`},
		fullMethods, &fullMethods, methods{}, &methods{},

		omits{}, &omits{},
		omits{B: true, I: 1, U8: 1, F: math.Copysign(0, -1), F32: 1, S: "s", P: &seven, L: []int{}, M: map[string]int{},
			E: 0, ZI: 1, ZP: zeroPtr{42}, ZPP: &zeroPtr{42}, ZE: 0},
		omits{L: []int{1}, M: map[string]int{"a": 1}, ZT: time.Unix(0, 0).UTC(), ZP: zeroPtr{1}, ZPP: &zeroPtr{1}, ZE: ""},
		quoted{Int: 5, U8: 6, F: 1.5, B: true, S: `q"<`, P: &seven, L: []int{1}}, quoted{},
		embedAmbiguous{base: base{ID: 1, Name: "n"}, inner: &inner{Name: "i", Extra: "e"}, hidden: hidden{"h", 2}, Own: "o"},
		embedAmbiguous{}, embedShadow{base: base{1, "b"}, Name: "outer"}, embedTagged{Base: base{1, "b"}, myInt: 3, MyStr: "s"},
		embedTwice{}, embedFixed{}, embedFixed{hidden: &hidden{"h", 1}, Free: 2},
		htmlKeys{"1", "2"}, folds{Key: "k"}, odd{}, &odd{}, containers{}, maps{}, custom{},

		directs{}, &directs{},
		directs{
			One: struct{ P *int }{&seven}, Arr: [1]*edge{{S: "in"}},
			Wrap: struct{ M map[string]int }{map[string]int{"a": 1}},
			Any1: struct{ P *int }{&seven}, Any2: [1]*edge{{S: "any"}}, Any3: &seven,
			Err: errors.New("e"), Str: time.Duration(5),
		},
		struct{ P *int }{&seven}, struct{ P *int }{}, [1]*int{&seven}, [1]map[string]int{{"a": 1}},
		struct{ S struct{ P *edge } }{}, &seven, (*int)(nil), struct{}{}, &struct{}{},
		func() {}, make(chan int), complex(1, 2), []any{func() {}},
		struct {
			F func() `json:"-"`
			N int
		}{nil, 1},

		raw, &raw, json.RawMessage(nil), json.RawMessage(`bad`), []json.RawMessage{raw, nil},
		time.Date(2026, 12, 18, 1, 2, 3, 4, time.UTC), &time.Time{}, *big.NewInt(1 << 62), big.NewInt(-5),
		net.IPv4(10, 0, 0, 1), net.IP(nil), time.Duration(1500), errors.New("plain error"),
		cycle, deep, []any{cycle},
	}
}

func TestMarshalOracle(t *testing.T) {
	for range 2 {
		for _, v := range marshalValues() {
			checkMarshal(t, v)
		}
	}
}

// TestMarshalDecoded marshals every decode target after filling it from every
// input, both through the pointer and as a plain value.
func TestMarshalDecoded(t *testing.T) {
	for _, target := range targets {
		for _, in := range inputs {
			ptr := target.new()
			_ = json.Unmarshal([]byte(in), ptr)
			checkMarshal(t, ptr)
			checkMarshal(t, reflect.ValueOf(ptr).Elem().Interface())
		}
		if t.Failed() {
			t.Fatalf("stopping at target %s", target.name)
		}
	}
}

// TestFloatDecimals compares float output for values built from short
// decimals, and for the floats right next to them, which are not short.
// checkShortest compares the float formatter with strconv for one value in
// its range and reports whether it took the value on.
func checkShortest(t testing.TB, f float64) bool {
	t.Helper()
	abs := math.Abs(f)
	if !(abs >= 1e-3 && abs < 1e15) || abs == math.Trunc(abs) {
		return false
	}
	got, ok := jeson.AppendShortest(nil, f < 0, abs)
	if !ok {
		return false
	}
	if want := strconv.FormatFloat(f, 'f', -1, 64); string(got) != want {
		t.Fatalf("%b: got %s, want %s", f, got, want)
	}
	return true
}

// TestFloatShortest runs the float formatter against strconv on random
// floats of every size in its range, on decimals of every length and their
// neighbours, and around the powers of two and ten.
func TestFloatShortest(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	total, taken := 0, 0
	check := func(f float64) {
		for _, g := range [...]float64{f, -f, math.Nextafter(f, 0), math.Nextafter(f, math.Inf(1))} {
			total++
			if checkShortest(t, g) {
				taken++
			}
		}
	}
	rounds := 1_500_000
	if testing.Short() {
		rounds = 100_000
	}
	for range rounds {
		// Any mantissa, at any exponent the formatter covers.
		check(math.Float64frombits(uint64(1023-10+rng.IntN(60))<<52 | rng.Uint64()>>12))
		// A decimal of one to seventeen digits, scaled into range.
		digits := rng.IntN(17) + 1
		check(float64(rng.Uint64N(uint64(math.Pow10(digits)))+1) / math.Pow10(rng.IntN(20)))
		// Few mantissa bits set: ratios of small numbers, halves and tenths.
		check(float64(rng.IntN(1<<20)+1) / float64(rng.IntN(1<<12)+1))
	}
	for e := -10; e <= 50; e++ {
		p := math.Ldexp(1, e)
		for range 3 {
			check(p)
			p = math.Nextafter(p, math.Inf(1))
		}
	}
	for e := -3; e <= 15; e++ {
		for _, d := range []float64{1, 1.5, 2.5, 4.5, 5, 9.5, 9.999999999999999} {
			check(d * math.Pow10(e))
		}
	}
	if taken < total/2 {
		t.Errorf("the formatter took only %d of %d values", taken, total)
	}
}

func TestFloatDecimals(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	batch := make([]float64, 0, 4096)
	narrow := make([]float32, 0, 4096)
	flush := func() {
		want32, _ := json.Marshal(narrow)
		got32, _ := jeson.Marshal(narrow)
		if string(want32) != string(got32) {
			w, g := strings.Split(string(want32), ","), strings.Split(string(got32), ",")
			for i := range w {
				if i >= len(g) || w[i] != g[i] {
					t.Fatalf("float32 %v: want %s got %s", narrow[i], w[i], g[i])
				}
			}
		}
		narrow = narrow[:0]
		want, _ := json.Marshal(batch)
		got, _ := jeson.Marshal(batch)
		if string(want) != string(got) {
			w, g := strings.Split(string(want), ","), strings.Split(string(got), ",")
			for i := range w {
				if i >= len(g) || w[i] != g[i] {
					t.Fatalf("float %v: want %s got %s", batch[i], w[i], g[i])
				}
			}
		}
		batch = batch[:0]
	}
	for range 400_000 {
		digits := rng.IntN(17) + 1
		n := rng.Uint64N(uint64(math.Pow10(digits)))
		f := float64(n) / math.Pow10(rng.IntN(10))
		if rng.IntN(2) == 0 {
			f = -f
		}
		batch = append(batch, f, math.Nextafter(f, math.Inf(1)), math.Nextafter(f, math.Inf(-1)))
		// Short decimals as float32, their neighbours, and arbitrary bits.
		g := float32(float64(rng.Uint64N(uint64(math.Pow10(rng.IntN(9)+1)))) / math.Pow10(rng.IntN(9)))
		narrow = append(narrow, g, -g, math.Nextafter32(g, 1e30), math.Nextafter32(g, -1e30))
		if r := math.Float32frombits(rng.Uint32()); r == r && !math.IsInf(float64(r), 0) {
			narrow = append(narrow, r)
		}
		if len(batch) >= 4000 {
			flush()
		}
	}
	flush()
}

// TestIntegerDigits decodes integers of every length, valid and not, as both
// signed and unsigned, and compares with encoding/json.
// TestIntegerOutput checks the integer writer over every length, at the
// powers of ten and at the limits of the types.
func TestIntegerOutput(t *testing.T) {
	check := func(u uint64) {
		t.Helper()
		if got, _ := jeson.Marshal(u); string(got) != strconv.FormatUint(u, 10) {
			t.Fatalf("uint64 %d: got %s", u, got)
		}
		i := int64(u)
		if got, _ := jeson.Marshal(i); string(got) != strconv.FormatInt(i, 10) {
			t.Fatalf("int64 %d: got %s", i, got)
		}
		if got, _ := jeson.Marshal(-i); string(got) != strconv.FormatInt(-i, 10) {
			t.Fatalf("int64 %d: got %s", -i, got)
		}
	}
	for p := uint64(1); ; p *= 10 {
		for _, d := range []uint64{0, 1, 2, 9, 10, 11, 99, 100} {
			check(p - d)
			check(p + d)
		}
		if p > math.MaxUint64/10 {
			break
		}
	}
	for _, u := range []uint64{0, math.MaxInt64, math.MaxInt64 + 1, math.MaxUint64, math.MaxUint32, 1 << 53} {
		check(u)
		check(u - 1)
		check(u + 1)
	}
	rng := rand.New(rand.NewPCG(5, 6))
	for range 200_000 {
		check(rng.Uint64() >> rng.IntN(64))
	}
}

func TestIntegerDigits(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for range 300_000 {
		digits := rng.IntN(21) + 1
		var b []byte
		if rng.IntN(3) == 0 {
			b = append(b, '-')
		}
		for k := range digits {
			d := byte('0' + rng.IntN(10))
			if k == 0 && digits > 1 && d == '0' && rng.IntN(8) != 0 {
				d = '1'
			}
			b = append(b, d)
		}
		// Now and then a byte that is not a digit, somewhere inside.
		if rng.IntN(50) == 0 {
			b[rng.IntN(len(b))] = "/:.e+ a"[rng.IntN(7)]
		}
		var wantI, gotI int64
		var wantU, gotU uint64
		if we, ge := json.Unmarshal(b, &wantI), jeson.Unmarshal(b, &gotI); (we == nil) != (ge == nil) || (we == nil && wantI != gotI) {
			t.Fatalf("int64 %q: std %d %v, jeson %d %v", b, wantI, we, gotI, ge)
		}
		if we, ge := json.Unmarshal(b, &wantU), jeson.Unmarshal(b, &gotU); (we == nil) != (ge == nil) || (we == nil && wantU != gotU) {
			t.Fatalf("uint64 %q: std %d %v, jeson %d %v", b, wantU, we, gotU, ge)
		}
	}
}

// TestBlockAllocation decodes many pointers of several types in one input, so
// that they share arrays, and checks every value after a collection.
func TestBlockAllocation(t *testing.T) {
	type leaf struct {
		N    int
		Name *string
	}
	type tree struct {
		Leaves []*leaf
		Kids   []*tree
		Ints   []*int
	}
	var src tree
	for i := range 40 {
		name := fmt.Sprint("leaf-", i)
		n := i
		src.Leaves = append(src.Leaves, &leaf{N: i, Name: &name})
		src.Ints = append(src.Ints, &n)
		kid := &tree{}
		for j := range i % 5 {
			kid.Leaves = append(kid.Leaves, &leaf{N: i*100 + j})
		}
		src.Kids = append(src.Kids, kid)
	}
	data, err := json.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	var got []*tree
	for range 50 {
		v := new(tree)
		if err := jeson.Unmarshal(data, v); err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
	// Keep one value from each decode and let the rest go.
	kept := make([]*leaf, len(got))
	for i, v := range got {
		kept[i] = v.Leaves[i%40]
	}
	runtime.GC()
	for i, v := range got {
		if !reflect.DeepEqual(v, &src) {
			t.Fatalf("decode %d differs from the source", i)
		}
	}
	runtime.GC()
	for i, l := range kept {
		if l.N != i%40 || *l.Name != fmt.Sprint("leaf-", i%40) {
			t.Fatalf("kept leaf %d is %d %q", i, l.N, *l.Name)
		}
	}
}

// TestFloatParsing decodes numbers of every digit count and exponent, with and
// without a fraction, and compares each with strconv.
func TestFloatParsing(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	var b []byte
	for range 2_000_000 {
		b = b[:0]
		if rng.IntN(4) == 0 {
			b = append(b, '-')
		}
		digits := rng.IntN(20) + 1
		point := rng.IntN(digits + 1) // digits before the decimal point
		if point == 0 {
			b = append(b, '0')
		}
		for k := range digits {
			if k == point {
				b = append(b, '.')
			}
			d := byte('0' + rng.IntN(10))
			// Runs of zeros and nines sit close to rounding boundaries.
			switch rng.IntN(12) {
			case 0:
				d = '0'
			case 1:
				d = '9'
			}
			// JSON has no leading zeros.
			if k == 0 && point > 1 && d == '0' {
				d = '7'
			}
			b = append(b, d)
		}
		if rng.IntN(3) == 0 {
			b = strconv.AppendInt(append(b, 'e'), int64(rng.IntN(45)-22), 10)
		}
		want, err := strconv.ParseFloat(string(b), 64)
		var got float64
		gotErr := jeson.Unmarshal(b, &got)
		if (err == nil) != (gotErr == nil) || (err == nil && math.Float64bits(want) != math.Float64bits(got)) {
			t.Fatalf("%s: strconv %v (%v), jeson %v (%v)", b, want, err, got, gotErr)
		}
	}
	// Halfway cases and their neighbours, written out in full.
	for range 200_000 {
		f := math.Float64frombits(rng.Uint64()>>12 | uint64(1023-60+rng.IntN(120))<<52)
		for _, x := range []float64{f, math.Nextafter(f, 0), math.Nextafter(f, math.Inf(1))} {
			for _, prec := range []int{15, 16, 17, 18, 19} {
				text := strconv.AppendFloat(nil, x, 'g', prec, 64)
				if bytes.ContainsAny(text, "e") && !bytes.Contains(text, []byte("e+")) && !bytes.Contains(text, []byte("e-")) {
					continue
				}
				want, _ := strconv.ParseFloat(string(text), 64)
				var got float64
				if err := jeson.Unmarshal(text, &got); err != nil || math.Float64bits(want) != math.Float64bits(got) {
					t.Fatalf("%s: strconv %v, jeson %v (%v)", text, want, got, err)
				}
			}
		}
	}
}

// TestWordMaps covers string-keyed maps of every element size that is ranged
// over directly, with elements that hold pointers.
func TestWordMaps(t *testing.T) {
	if !jeson.WordMapsOK() {
		t.Log("direct map iteration is disabled on this Go version; maps go through reflect")
	}
	type two struct {
		P *int
		N int
	}
	type five struct {
		S string
		L []int
	}
	type eight struct {
		A, B string
		C, D *two
		E    map[string]int
		F    any
	}
	seven := 7
	fill := func(n int) []any {
		w1, w2, w3, w5, w8 := map[myStr]*two{}, map[string]two{}, map[string][]string{}, map[myStr]five{}, map[string]eight{}
		nested := map[string]map[string]int{}
		for i := range n {
			k := fmt.Sprintf("key-%03d", (i*7919)%1000)
			w1[myStr(k)] = &two{&seven, i}
			w2[k] = two{&seven, i}
			w3[k] = []string{k, "<&>"}
			w5[myStr(k)] = five{k, []int{i}}
			w8[k] = eight{A: k, C: &two{nil, i}, E: map[string]int{k: i}, F: i}
			nested[k] = map[string]int{"b": i, "a": -i}
		}
		// Scalar elements, which small maps write without pooled space.
		ints, uints, floats := map[string]int{}, map[myStr]uint64{}, map[string]float64{}
		names, flags := map[myStr]string{}, map[string]bool{}
		for i := range n {
			k := fmt.Sprintf("k<%d>&\"%03d", i%3, (i*7919)%1000)
			ints[k], uints[myStr(k)], floats[k] = i-n/2, uint64(i)<<40, float64(i)/8
			names[myStr(k)], flags[k] = "v<"+k+">", i%2 == 0
		}
		return []any{w1, w2, w3, w5, w8, nested, &w8, ints, uints, floats, names, flags,
			map[string]float64{"nan": math.NaN()}, map[string]map[string]int{"outer": ints}}
	}
	for _, n := range []int{0, 1, 2, 9, 16, 17, 60, 400} {
		for _, v := range fill(n) {
			checkMarshal(t, v)
			runtime.GC()
			checkMarshal(t, v)
		}
	}
}

func TestMarshalIndent(t *testing.T) {
	for _, v := range []any{map[string]any{"a": []int{1, 2}, "b": edge{S: "<x>"}}, []any{}, nil, failM{}} {
		want, wantErr := json.MarshalIndent(v, ">", "  ")
		got, gotErr := jeson.MarshalIndent(v, ">", "  ")
		if errText(wantErr) != errText(gotErr) || string(want) != string(got) {
			t.Errorf("%T:\nwant %s (%v)\ngot  %s (%v)", v, want, wantErr, got, gotErr)
		}
	}
}

func TestMarshalValidStaysNative(t *testing.T) {
	seven := 7
	valid := []any{
		edge{S: "a", I: 1, P: &seven, L: []string{"x"}, N: &edge{S: "n"}},
		&nested{ID: "r", Tags: []string{"t"}, Children: []*nested{{ID: "c"}}},
		map[string]any{"a": 1.5, "b": []any{"x", nil}},
		methods{}, omits{}, quoted{}, directs{}, containers{B: []byte("x")},
		time.Now(), []any{json.Number("1"), json.RawMessage(`{}`)},
	}
	for _, v := range valid {
		before := jeson.EncodeFallbacks()
		if _, err := jeson.Marshal(v); err != nil {
			t.Fatalf("%T: %v", v, err)
		}
		if n := jeson.EncodeFallbacks() - before; n != 0 {
			t.Errorf("%T: fell back to encoding/json", v)
		}
	}
}

// TestMarshalFallbackReport lists values encoding/json can marshal that jeson
// still hands over to it.
func TestMarshalFallbackReport(t *testing.T) {
	valid, native := 0, 0
	seen := map[string]bool{}
	try := func(v any) {
		out, err := json.Marshal(v)
		if err != nil {
			return
		}
		valid++
		before := jeson.EncodeFallbacks()
		_, _ = jeson.Marshal(v)
		if jeson.EncodeFallbacks() == before {
			native++
		} else if name := fmt.Sprintf("%T/%d", v, min(len(out), 2000)/500); !seen[name] {
			seen[name] = true
			t.Logf("falls back: %s (%d bytes) %.90s", name, len(out), out)
		}
	}
	for _, v := range marshalValues() {
		try(v)
	}
	for _, target := range targets {
		for _, in := range inputs {
			ptr := target.new()
			_ = json.Unmarshal([]byte(in), ptr)
			try(ptr)
			try(reflect.ValueOf(ptr).Elem().Interface())
		}
	}
	t.Logf("%d valid values: %d native, %d fell back", valid, native, valid-native)
}

func FuzzMarshal(f *testing.F) {
	for _, in := range inputs {
		f.Add([]byte(in))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, target := range targets {
			ptr := target.new()
			_ = json.Unmarshal(data, ptr)
			checkMarshal(t, ptr)
			checkMarshal(t, reflect.ValueOf(ptr).Elem().Interface())
		}
	})
}

// TestStringEncodings runs every lead byte against continuation bytes at the
// edges of what UTF-8 allows, in the middle of a string and at its end.
func TestStringEncodings(t *testing.T) {
	edges := []byte{0x00, 0x22, 0x7F, 0x80, 0x8F, 0x90, 0x9F, 0xA0, 0xA8, 0xA9, 0xAA, 0xBF, 0xC0, 0xE2, 0xFF}
	for lead := 0x80; lead <= 0xFF; lead++ {
		for _, c1 := range edges {
			for _, c2 := range edges {
				seq := string([]byte{byte(lead), c1, c2})
				long := strings.Repeat("x", 21)
				for _, s := range []string{seq, "ab" + seq + "cdefghijkl", "abcdefghijkl" + seq, seq + seq + "x", seq[:2], "abcdefgh" + seq[:1],
					long + seq + "yyyyyyyy", seq + long, long + seq, long + seq + seq + seq[:2], "日本" + seq + "語のテキスト"} {
					want, _ := json.Marshal(s)
					if got, _ := jeson.Marshal(s); string(got) != string(want) {
						t.Fatalf("%q:\nwant %s\ngot  %s", s, want, got)
					}
				}
			}
		}
	}
	checkMarshal(t, "日本語のテキスト、ひらがな、カタカナ。Ünïcödé ελληνικά кириллица \u2028\u2029 😀 \xed\xa0\x80")
}

// TestKeyLengths encodes structs whose keys run through every length around
// the sizes at which the key is stored differently, plain and HTML-escaped.
func TestKeyLengths(t *testing.T) {
	for _, mark := range []string{"", "&", "<>"} {
		var fields []reflect.StructField
		for n := 1; n <= 40; n++ {
			name := mark + strings.Repeat("k", n)
			for i, typ := range []reflect.Type{reflect.TypeFor[string](), reflect.TypeFor[int](), reflect.TypeFor[[]int](), reflect.TypeFor[*int]()} {
				fields = append(fields, reflect.StructField{
					Name: fmt.Sprintf("F%d_%d", n, i),
					Type: typ,
					Tag:  reflect.StructTag(fmt.Sprintf(`json:"%s%d"`, name, i)),
				})
			}
		}
		v := reflect.New(reflect.StructOf(fields)).Elem()
		for i := 0; i < v.NumField(); i += 4 {
			v.Field(i).SetString("value")
			v.Field(i + 1).SetInt(int64(i) * 7919)
		}
		checkMarshal(t, v.Interface())
		checkMarshal(t, v.Addr().Interface())
	}
}

// TestStringEveryByte puts every byte at every position of strings of the
// lengths at which the string writer changes its way of working.
func TestStringEveryByte(t *testing.T) {
	type both struct {
		S string
		M map[string]int
	}
	for _, n := range []int{1, 3, 4, 7, 8, 9, 15, 16, 17, 23, 24, 31, 32, 33, 47, 48, 49, 63, 64, 65, 79, 80, 81, 129} {
		base := []byte(strings.Repeat("a", n))
		for pos := range n {
			for c := 0; c < 256; c++ {
				base[pos] = byte(c)
				s := string(base)
				want, _ := json.Marshal(both{s, map[string]int{s: 1}})
				if got, _ := jeson.Marshal(both{s, map[string]int{s: 1}}); string(got) != string(want) {
					t.Fatalf("byte %#x at %d of %d:\nwant %s\ngot  %s", c, pos, n, want, got)
				}
			}
			base[pos] = 'a'
		}
	}
}

func FuzzMarshalScalars(f *testing.F) {
	f.Add("plain", 1.5, int64(-3))
	f.Add("<&>\u2028\xff\x00\"\\", 1e21, int64(math.MinInt64))
	f.Add(strings.Repeat("é", 9), 5e-324, int64(0))
	for _, x := range []float64{62500.75, -7.707, 110.407, 0.1, 0.000001, 0.0000015, 1.000001, 999999999.999999,
		123456789.123456, 0.3, 0.30000000000000004, 1.1, 2.675, 1e14 + 0.5, 99999999999999.9, 0.5, 4.35, 8.41, 1.005} {
		f.Add("x", x, int64(1))
		f.Add("x", -x, int64(1))
	}
	f.Fuzz(func(t *testing.T, s string, x float64, i int64) {
		checkMarshal(t, struct {
			S   string
			F   float64
			F32 float32
			I   int64
			Q   float64 `json:",string"`
			M   map[string]any
			N   json.Number
		}{s, x, float32(x), i, x, map[string]any{s: x}, json.Number(s)})
	})
}

// TestMarshalSpareCapacity checks that whatever capacity a Marshal result has
// beyond its length reads as zeros: the output buffer is allocated without
// being cleared, and nothing it held before may show.
func TestMarshalSpareCapacity(t *testing.T) {
	type doc struct {
		S string
		L []int
	}
	for round := range 200 {
		n := (round * 7919) % 300
		v := doc{S: strings.Repeat("x", n), L: make([]int, n%17)}
		// Dirty some memory of about the same size first.
		junk := make([]byte, 64+n*3)
		for i := range junk {
			junk[i] = 0xAA
		}
		runtime.KeepAlive(junk)
		for _, out := range [][]byte{mustMarshal(t, v), mustMarshal(t, &v), mustMarshalIndent(t, v)} {
			for i, c := range out[len(out):cap(out)] {
				if c != 0 {
					t.Fatalf("round %d: byte %d past the output is %#x", round, len(out)+i, c)
				}
			}
		}
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	out, err := jeson.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustMarshalIndent(t *testing.T, v any) []byte {
	t.Helper()
	out, err := jeson.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestMarshalLists covers structs whose last field points to the next one,
// which the encoder follows without a call per node: lists of many lengths,
// with the link last or not, up to and past the nesting limit, and a cycle.
func TestMarshalLists(t *testing.T) {
	type last struct {
		ID   int
		Name string `json:"name,omitempty"`
		Next *last
	}
	type first struct {
		Next *first
		ID   int
	}
	type tagged struct {
		ID   int     `json:"id"`
		Next *tagged `json:"next,omitempty"`
	}
	for _, n := range []int{0, 1, 2, 3, 100, 999, 1000, 1001, 1500} {
		var l *last
		var f *first
		var g *tagged
		for i := n; i > 0; i-- {
			l = &last{ID: i, Name: strings.Repeat("<n>", i%3), Next: l}
			f = &first{Next: f, ID: i}
			g = &tagged{ID: i, Next: g}
		}
		checkMarshal(t, l)
		checkMarshal(t, f)
		checkMarshal(t, g)
		checkMarshal(t, []any{l, map[string]any{"l": l}})
	}
	c := &last{ID: 1}
	c.Next = &last{ID: 2, Next: c}
	checkMarshal(t, c)
}

// TestMarshalFlatRecords covers lists of small records, which take a lighter
// path than other structs, next to records that look alike but may not.
func TestMarshalFlatRecords(t *testing.T) {
	type inner struct{ X int8 }
	type flat struct {
		A int
		B string `json:"b"`
		C bool
		D uint16
		E int64 `json:"<e&>"`
		inner
	}
	type notFlat struct {
		A int
		F float64
		S string `json:"s,omitempty"`
		Q int    `json:",string"`
		L string `json:"a_key_longer_than_sixteen"`
	}
	type single struct{ Name string }
	var fs []flat
	var nfs []notFlat
	var ps []*single
	for i := range 40 {
		fs = append(fs, flat{A: -i * 7919, B: strings.Repeat("<é\"", i%4), C: i%2 == 0, D: uint16(i * 977), E: int64(i) << 40, inner: inner{int8(-i)}})
		nfs = append(nfs, notFlat{A: i, F: float64(i) / 3, S: strings.Repeat("s", i%2), Q: i, L: "x"})
		if i%5 == 0 {
			ps = append(ps, nil)
		} else {
			ps = append(ps, &single{Name: strings.Repeat("n", i)})
		}
	}
	for _, v := range []any{fs, nfs, ps, &fs, [3]flat{}, []flat{}, map[string][]flat{"k": fs}, struct{ L []*single }{ps}} {
		checkMarshal(t, v)
	}
}

// TestMarshalFloatGroups covers slices of small float arrays, which have a
// loop of their own.
func TestMarshalFloatGroups(t *testing.T) {
	type geo struct {
		Coordinates [][][2]float64 `json:"coordinates"`
		Triples     [][3]float64
		Empty       [][0]float64
		One         [][1]float64
		Named       []myPair
	}
	g := geo{
		Coordinates: [][][2]float64{{{-65.61361699999998, 43.42027300000001}, {-65.566101, 43.508331000000055}}, {}},
		Triples:     [][3]float64{{1, 2.5, -3e-7}, {1e21, 0, 5e-324}},
		Empty:       [][0]float64{{}, {}},
		One:         [][1]float64{{0.1}},
		Named:       []myPair{{1, 2}},
	}
	checkMarshal(t, g)
	checkMarshal(t, [][2]float64{{math.NaN(), 1}})
	checkMarshal(t, [][2]float64{})
}

type myPair [2]float64

// TestProductFloat holds the multiply-based float parser to strconv on random
// mantissas of every length and exponents across its range, on decimals next
// to the halfway points between floats, and on powers of ten, and checks that
// it leaves few values undecided.
func TestProductFloat(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	total, undecided := 0, 0
	check := func(mant uint64, exp int) {
		total++
		got, ok := jeson.ProductFloat(mant, exp)
		if !ok {
			undecided++
			return
		}
		want, err := strconv.ParseFloat(strconv.FormatUint(mant, 10)+"e"+strconv.Itoa(exp), 64)
		if err != nil || got != want {
			t.Fatalf("%de%d: got %v, want %v (%v)", mant, exp, got, want, err)
		}
	}
	rounds := 2_000_000
	if testing.Short() {
		rounds = 200_000
	}
	for range rounds {
		digits := rng.IntN(19) + 1
		mant := rng.Uint64N(uint64(math.Pow10(digits)))
		check(mant, rng.IntN(129)-64)
		check(rng.Uint64(), rng.IntN(129)-64)
	}
	// Random input should almost never be left undecided; the midpoints
	// below are, by design.
	if undecided*1000 > total {
		t.Errorf("%d of %d random values left undecided", undecided, total)
	}
	// Decimals at and next to the midpoint of two neighbouring floats, which
	// is where rounding is hardest. The midpoint of f and its successor is
	// exact in 17 to 19 digits for many f; those that need more are skipped.
	for range rounds / 4 {
		f := math.Float64frombits(uint64(1023-60+rng.IntN(120))<<52 | rng.Uint64()>>12)
		g := math.Nextafter(f, math.Inf(1))
		mid := new(big.Float).SetPrec(200).Add(new(big.Float).SetFloat64(f), new(big.Float).SetFloat64(g))
		mid.Quo(mid, big.NewFloat(2))
		text := mid.Text('e', 18)
		dot := strings.IndexByte(text, '.')
		ei := strings.IndexByte(text, 'e')
		mant, err := strconv.ParseUint(text[:dot]+text[dot+1:ei], 10, 64)
		if err != nil {
			continue
		}
		e, _ := strconv.Atoi(text[ei+1:])
		exp := e - (ei - dot - 1)
		for _, d := range []int64{-1, 0, 1} {
			check(uint64(int64(mant)+d), exp)
		}
	}
	for e := -64; e <= 64; e++ {
		check(1, e)
		check(math.MaxUint64, e)
		check(9007199254740993, e)
	}
	t.Logf("%d of %d values left undecided", undecided, total)
}

// TestInterfaceFloats checks numbers decoded into interfaces, which share
// arrays: every value must survive collections and later decoding, and keep
// its sign, zero included.
func TestInterfaceFloats(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("[")
	for i := range 2000 {
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, "%g", float64(i)*1.25-700)
	}
	sb.WriteString(",-0,0,0.0,-0.0,1e300,-5e-324]")
	in := []byte(sb.String())
	var want, got []any
	if err := json.Unmarshal(in, &want); err != nil {
		t.Fatal(err)
	}
	if err := jeson.Unmarshal(in, &got); err != nil {
		t.Fatal(err)
	}
	for round := range 3 {
		runtime.GC()
		var other []any
		if err := jeson.Unmarshal([]byte(strings.ReplaceAll(sb.String(), "1", "9")), &other); err != nil {
			t.Fatal(err)
		}
		for i := range want {
			w, g := want[i].(float64), got[i].(float64)
			if math.Float64bits(w) != math.Float64bits(g) {
				t.Fatalf("round %d, value %d: got %v, want %v", round, i, g, w)
			}
		}
	}
	var m map[string]any
	if err := jeson.Unmarshal([]byte(`{"a":1.5,"b":[2.5,{"c":-0}],"d":3}`), &m); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(m) != "map[a:1.5 b:[2.5 map[c:-0]] d:3]" {
		t.Fatalf("got %v", m)
	}
}

// TestDecodedStringsIndependent checks that strings decoded into shared
// arrays are copies: changing the input afterwards, or decoding more, leaves
// them as they were.
func TestDecodedStringsIndependent(t *testing.T) {
	type rec struct {
		A, B string
		L    []string
		M    map[string]string
		X    any
	}
	in := []byte(`{"A":"first","B":"seécond \"q\"","L":["x","yy","` + strings.Repeat("z", 700) + `"],"M":{"k":"v"},"X":["s",{"t":"u"}]}`)
	var got rec
	if err := jeson.Unmarshal(in, &got); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%#v", got)
	for i := range in {
		if in[i] >= 'a' && in[i] <= 'z' {
			in[i] = 'Q'
		}
	}
	for range 50 {
		var other rec
		if err := jeson.Unmarshal([]byte(`{"A":"AAAAAAAAAAAA","L":["BBBBBBBB","CCCCCCCC"]}`), &other); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	if now := fmt.Sprintf("%#v", got); now != want {
		t.Fatalf("decoded strings changed:\nwas %s\nnow %s", want, now)
	}
}

// TestMarshalTime compares times with encoding/json, including the values
// time.Time.MarshalJSON refuses.
func TestMarshalTime(t *testing.T) {
	type rec struct {
		T  time.Time
		P  *time.Time
		O  time.Time `json:",omitempty"`
		S  []time.Time
		M  map[string]time.Time
		Ts time.Time `json:",string"` //nolint:staticcheck // ignored by encoding/json, tested on purpose
	}
	east := time.FixedZone("", 7*3600+30*60)
	west := time.FixedZone("", -(23*3600 + 59*60))
	now := time.Date(2026, 12, 20, 13, 4, 5, 123456789, east)
	times := []time.Time{
		{}, now, now.UTC(), now.In(west), now.Truncate(time.Second),
		time.Date(1, 1, 1, 0, 0, 0, 1000, time.UTC),
		time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC),
		time.Unix(1e9, 5e5).In(time.Local),
	}
	for _, tm := range times {
		v := rec{T: tm, P: &tm, O: tm, S: []time.Time{tm, tm}, M: map[string]time.Time{"k": tm}, Ts: tm}
		want, werr := json.Marshal(v)
		got, gerr := jeson.Marshal(v)
		if (werr != nil) != (gerr != nil) || string(got) != string(want) {
			t.Fatalf("%v:\ngot  %s %v\nwant %s %v", tm, got, gerr, want, werr)
		}
	}
	for _, bad := range []time.Time{
		time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2000, 1, 1, 0, 0, 0, 0, time.FixedZone("", 24*3600)),
		time.Date(2000, 1, 1, 0, 0, 0, 0, time.FixedZone("", -25*3600)),
	} {
		_, werr := json.Marshal(rec{T: bad})
		_, gerr := jeson.Marshal(rec{T: bad})
		if werr == nil || gerr == nil {
			t.Fatalf("%v: errors %v and %v", bad, werr, gerr)
		}
	}
}

// TestStringWideBytes compares strings with every lead byte from C0 up
// followed by every continuation pattern that decides validity, after ASCII
// and after CJK text, with encoding/json.
func TestStringWideBytes(t *testing.T) {
	conts := []byte{0x7F, 0x80, 0x8F, 0x90, 0x9F, 0xA0, 0xA8, 0xA9, 0xBF, 0xC0}
	for lead := 0xC0; lead <= 0xFF; lead++ {
		for _, c1 := range conts {
			for _, c2 := range conts {
				for _, c3 := range conts {
					for _, pre := range []string{"", "a", "日本"} {
						for cut := 1; cut <= 4; cut++ {
							seq := []byte{byte(lead), c1, c2, c3}[:cut]
							s := pre + string(seq) + "語x"
							want, _ := json.Marshal(s)
							got, _ := jeson.Marshal(s)
							if string(got) != string(want) {
								t.Fatalf("%q: got %s, want %s", s, got, want)
							}
						}
					}
				}
			}
		}
	}
}

// TestValidUTF8 compares validUTF8 with utf8.ValidString on every lead byte
// with the continuation patterns that decide validity, at every alignment.
func TestValidUTF8(t *testing.T) {
	conts := []byte{0x00, 0x7F, 0x80, 0x8F, 0x90, 0x9F, 0xA0, 0xBF, 0xC0, 0xFF}
	for lead := 0x80; lead <= 0xFF; lead++ {
		for _, c1 := range conts {
			for _, c2 := range conts {
				for _, c3 := range conts {
					for pre := range 9 {
						for cut := 1; cut <= 4; cut++ {
							s := strings.Repeat("a", pre) + string([]byte{byte(lead), c1, c2, c3}[:cut]) + "é語"
							if got, want := jeson.ValidUTF8(s), utf8.ValidString(s); got != want {
								t.Fatalf("%q: got %v, want %v", s, got, want)
							}
						}
					}
				}
			}
		}
	}
}

// TestIndentationLayouts decodes, validates and compacts documents laid out
// with many kinds of indentation, which take either of two whitespace paths
// depending on how the document starts, and compares with encoding/json.
func TestIndentationLayouts(t *testing.T) {
	docs := []string{
		`{"a":[1,2,{"b":"c","d":[true,null,{}]}],"e":{"f":{"g":[[],[1.5e3]]}},"h":"x y"}`,
		`[{"k":"v"},[[["deep"]]],"s",-0.25,{"a":{"b":{"c":{"d":{"e":{"f":1}}}}}}]`,
	}
	indents := []string{" ", "  ", "    ", "        ", "             ", "\t", "\t  ", " \t"}
	for _, doc := range docs {
		for _, ind := range indents {
			for _, nl := range []string{"\n", "\r\n", "\n\n"} {
				var buf bytes.Buffer
				if err := json.Indent(&buf, []byte(doc), "", ind); err != nil {
					t.Fatal(err)
				}
				in := []byte(strings.ReplaceAll(buf.String(), "\n", nl))
				for _, tail := range []string{"", " ", "\n" + ind, "x", "\n" + ind + "]"} {
					in := append(bytes.Clone(in), tail...)
					var want, got any
					werr := json.Unmarshal(in, &want)
					gerr := jeson.Unmarshal(in, &got)
					// After an error jeson's target is unspecified.
					if (werr == nil) != (gerr == nil) || werr == nil && fmt.Sprint(want) != fmt.Sprint(got) {
						t.Fatalf("Unmarshal %q: got %v %v, want %v %v", in, got, gerr, want, werr)
					}
					if json.Valid(in) != jeson.Valid(in) {
						t.Fatalf("Valid %q", in)
					}
					var wb, gb bytes.Buffer
					werr, gerr = json.Compact(&wb, in), jeson.Compact(&gb, in)
					if (werr == nil) != (gerr == nil) || wb.String() != gb.String() {
						t.Fatalf("Compact %q: got %q %v, want %q %v", in, gb.String(), gerr, wb.String(), werr)
					}
				}
			}
		}
	}
}

// TestRepeatedValuesConcurrent decodes short values that repeat, from many
// goroutines at once, while the table of values is filled and replaced: every
// result must equal the input, and must not change when the input does.
func TestRepeatedValuesConcurrent(t *testing.T) {
	type rec struct {
		A, B, C string
		L       []string
	}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 2000 {
				a, b := fmt.Sprintf("v%d", i%40), fmt.Sprintf("g%d-%d", g, i%7)
				in := []byte(fmt.Sprintf(`{"A":%q,"B":%q,"C":"same","L":[%q,%q,"0123456789abcdef"]}`, a, b, b, a))
				var r rec
				if err := jeson.Unmarshal(in, &r); err != nil {
					t.Error(err)
					return
				}
				for k := range in {
					in[k] = 'X'
				}
				if r.A != a || r.B != b || r.C != "same" || len(r.L) != 3 || r.L[0] != b || r.L[1] != a || r.L[2] != "0123456789abcdef" {
					t.Errorf("got %+v for %q %q", r, a, b)
					return
				}
			}
		}()
	}
	wg.Wait()
}
