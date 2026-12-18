package jeson_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/nolstack/jeson"
)

type edge struct {
	S   string   `json:"s"`
	I   int      `json:"i"`
	I8  int8     `json:"i8"`
	U   uint     `json:"u"`
	F   float64  `json:"f"`
	F32 float32  `json:"f32"`
	B   bool     `json:"b"`
	P   *int     `json:"p"`
	L   []string `json:"l"`
	N   *edge    `json:"n"`
	Mix string
}

type nested struct {
	ID       string    `json:"id"`
	Count    uint32    `json:"count"`
	Ratio    float32   `json:"ratio"`
	Tags     []string  `json:"tags"`
	Children []*nested `json:"children"`
	Meta     *edge     `json:"meta"`
	Nums     []int16   `json:"nums"`
	Flags    []bool
}

var targets = []struct {
	name string
	new  func() any
}{
	{"edge", func() any { return new(edge) }},
	{"nested", func() any { return new(nested) }},
	{"edges", func() any { return new([]edge) }},
	{"nestedPtr", func() any { return new(*nested) }},
	{"string", func() any { return new(string) }},
	{"int", func() any { return new(int) }},
	{"float", func() any { return new(float64) }},
	{"bools", func() any { return new([]bool) }},
}

var inputs = []string{
	`{}`,
	` { "s" : "a" , "i" : -12 } `,
	`{"s":"tab\there \"q\" \\ \/ \u00e9 \ud83d\ude00 \ud83d x"}`,
	`{"s":"\ud83d\u0041"}`,
	`{"s":"\udc00 lone low"}`,
	`{"s":"plain ascii that is longer than eight bytes"}`,
	`{"s":"héllo wörld — ☕ and more text"}`,
	"{\"s\":\"bad \xff utf8 \xc3\x28 here\"}",
	"{\"s\":\"bad \xff\xfe run \\n escaped\"}",
	"{\"s\":\"truncated \xe2\x82\"}",
	`{"i":0,"i8":-128,"u":18446744073709551615}`,
	`{"i8":128}`,
	`{"i":1.5}`,
	`{"i":01}`,
	`{"i":-}`,
	`{"u":-1}`,
	`{"i":9223372036854775807}`,
	`{"i":-9223372036854775808}`,
	`{"i":9223372036854775808}`,
	`{"f":0.1,"f32":0.1}`,
	`{"f":-0}`,
	`{"f":1e22}`,
	`{"f":1e23}`,
	`{"f":123456789012345678901234567890}`,
	`{"f":4.9e-324}`,
	`{"f":1.7976931348623157e308}`,
	`{"f":1e400}`,
	`{"f":1.}`,
	`{"f":.5}`,
	`{"f":1e}`,
	`{"f":0.30000000000000004,"f32":16777217}`,
	`{"b":true,"p":5,"l":["a","b","c","d","e"]}`,
	`{"p":null,"l":null,"n":null,"s":null}`,
	`{"l":[]}`,
	`{"l":[ "a" , "b" ]}`,
	`{"l":["a",]}`,
	`{"n":{"n":{"s":"deep","l":["x"]}}}`,
	`{"mix":"folded","MIX":"again","unknown":{"a":[1,{"b":"}]"}],"c":null},"i":9}`,
	`{"i":9,"s":"out of order","i":10}`,
	`{"unknown":[{"a":[1,2,{"b":null}]},"x\u00e9",-1.5e+10,true,false],"i":3}`,
	`{"unknown":{"a":,},"i":3}`,
	`{"unknown":[1 2],"i":3}`,
	`{"unknown":"\x","i":3}`,
	`{"unknown":"\u12g4","i":3}`,
	`{"unknown":01,"i":3}`,
	`{"unknown":tru,"i":3}`,
	`{"unknown":-,"i":3}`,
	`{"unknown":1.e5,"i":3}`,
	`{"unknown":{"a":1,},"i":3}`,
	`{"unknown":{"a" 1},"i":3}`,
	`{"unknown":{1:1},"i":3}`,
	`{"unknown":[,1],"i":3}`,
	`{"unknown":nul,"i":3}`,
	`{"s":"unterminated`,
	`{"s":"a"`,
	`{"s":"a",}`,
	`{"s":"a"} trailing`,
	`{"s":"ctrl` + "\x01" + `"}`,
	`{"s":123}`,
	`{"b":tru}`,
	`{"id":"n1","count":4294967295,"ratio":0.25,"tags":["x"],"children":[{"id":"c1","children":[]},null,{"id":"c2","nums":[-32768,32767]}],"meta":{"s":"m"},"Flags":[true,false]}`,
	`{"id":"n1","count":4294967296}`,
	`{"nums":[32768]}`,
	`[{"s":"a","i":1},{"s":"b","i":2},{"i":3,"s":"c"},{},{"s":"d","i":4,"f":1.5}]`,
	`[true,false,true]`,
	`[true,false,]`,
	`"just a string"`,
	`42`,
	`-3.75`,
	`null`,
	`[]`,
	``,
	`   `,
	strings.Repeat(`{"n":`, 600) + `null` + strings.Repeat(`}`, 600),
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func check(t testing.TB, newTarget func() any, in []byte) {
	t.Helper()
	want, got := newTarget(), newTarget()
	wantErr := json.Unmarshal(in, want)
	gotErr := jeson.Unmarshal(in, got)
	if errText(wantErr) != errText(gotErr) {
		t.Errorf("%.300q into %T:\nstd   err %v\njeson err %v", in, want, wantErr, gotErr)
	} else if wantErr == nil && !reflect.DeepEqual(want, got) {
		t.Errorf("%.300q into %T:\nwant %+v\ngot  %+v", in, want, want, got)
	}
}

func TestOracle(t *testing.T) {
	// Several rounds so learning, replay and resync all see every input.
	for range 4 {
		for _, target := range targets {
			for _, in := range inputs {
				check(t, target.new, []byte(in))
			}
			if t.Failed() {
				t.Fatalf("stopping at target %s", target.name)
			}
		}
	}
}

// TestFallbackOnValidInput lists valid inputs that jeson still hands to
// encoding/json. The allowed set is small and deliberate.
func TestFallbackOnValidInput(t *testing.T) {
	allowed := func(target, in string) bool {
		switch {
		case strings.HasPrefix(in, strings.Repeat(`{"n":`, 600)):
			return true // deeper than jeson's own recursion limit
		case target == "odd":
			return true // types encoding/json itself cannot decode
		case target == "anyHoldingPtr" && in == `null`:
			return true
		case strings.HasPrefix(target, "embed") && strings.Contains(in, `"extra":null`):
			return true // null aimed through an embedded pointer
		}
		return false
	}
	valid, native, excused := 0, 0, 0
	for _, target := range targets {
		for _, in := range inputs {
			if json.Unmarshal([]byte(in), target.new()) != nil {
				continue
			}
			valid++
			before := jeson.Fallbacks()
			_ = jeson.Unmarshal([]byte(in), target.new())
			switch {
			case jeson.Fallbacks() == before:
				native++
			case allowed(target.name, in):
				excused++
			default:
				t.Errorf("%s: fell back on valid input %.200q", target.name, in)
			}
		}
	}
	t.Logf("%d valid pairs: %d native, %d excused fallbacks", valid, native, excused)
}

func TestLayouts(t *testing.T) {
	note := "catatan"
	src := nested{
		ID: "root", Count: 7, Ratio: 1.5, Tags: []string{"a", "b"},
		Children: []*nested{{ID: "c1", Nums: []int16{1, 2, 3}}, {ID: "c2", Meta: &edge{S: note, L: []string{"x"}}}},
		Meta:     &edge{S: "meta", I: 3, P: new(int)},
		Flags:    []bool{true},
	}
	compact, err := json.Marshal(src)
	if err != nil {
		t.Fatal(err)
	}
	indented, _ := json.MarshalIndent(src, "", "\t")
	var generic any
	if err := json.Unmarshal(compact, &generic); err != nil {
		t.Fatal(err)
	}
	sorted, _ := json.Marshal(generic)
	stripNulls(generic)
	sparse, _ := json.Marshal(generic)

	layouts := [][]byte{compact, indented, sorted, sparse}
	for round := range 40 {
		check(t, func() any { return new(nested) }, layouts[round%len(layouts)])
	}
}

func stripNulls(v any) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			if e == nil {
				delete(v, k)
				continue
			}
			stripNulls(e)
		}
	case []any:
		for _, e := range v {
			stripNulls(e)
		}
	}
}

func TestValidInputStaysNative(t *testing.T) {
	valid := []string{
		`{"s":"a","i":1,"f":2.5,"b":true,"p":3,"l":["x","y"],"n":{"s":"in"}}`,
		`{"s":"esc \n \u00e9","unknown":{"deep":[1,2,{"k":"v"}]},"i":-4}`,
		` { "s" : "spaced" , "l" : [ ] } `,
		`{"p":null,"l":null,"n":null}`,
	}
	for _, in := range valid {
		before := jeson.Fallbacks()
		for range 3 {
			if err := jeson.Unmarshal([]byte(in), new(edge)); err != nil {
				t.Fatalf("%q: %v", in, err)
			}
		}
		if n := jeson.Fallbacks() - before; n != 0 {
			t.Errorf("%q: %d calls fell back to encoding/json", in, n)
		}
	}
}

func TestNoThirdPartyDependencies(t *testing.T) {
	mod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(mod), "require") {
		t.Errorf("go.mod must not require any module:\n%s", mod)
	}
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	if deps := strings.Fields(string(out)); len(deps) != 1 || deps[0] != "github.com/nolstack/jeson" {
		t.Errorf("non-standard packages in the build: %v", deps)
	}
}

func FuzzUnmarshal(f *testing.F) {
	for _, in := range inputs {
		f.Add([]byte(in))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, target := range targets {
			check(t, target.new, data)
		}
	})
}
