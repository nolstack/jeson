package bench

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"reflect"
	"testing"

	"github.com/bytedance/sonic"
	gojson "github.com/goccy/go-json"

	"github.com/nolstack/jeson"
)

var decoders = []struct {
	name string
	fn   func([]byte, any) error
}{
	{"std", json.Unmarshal},
	{"stdv2", func(b []byte, v any) error { return jsonv2.Unmarshal(b, v) }},
	{"goccy", gojson.Unmarshal},
	{"sonic", sonic.Unmarshal},
	{"jeson", jeson.Unmarshal},
}

func BenchmarkDecode(b *testing.B) {
	for _, c := range Cases() {
		for _, d := range decoders {
			b.Run(c.Name+"/"+d.name, func(b *testing.B) {
				b.SetBytes(int64(len(c.Data)))
				b.ReportAllocs()
				for b.Loop() {
					if err := d.fn(c.Data, c.New()); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func TestMatchesStd(t *testing.T) {
	for _, c := range Cases() {
		t.Run(c.Name, func(t *testing.T) {
			want := c.New()
			if err := json.Unmarshal(c.Data, want); err != nil {
				t.Fatal(err)
			}
			// Repeat so both the learning pass and the replay pass are checked.
			for range 12 {
				got := c.New()
				if err := jeson.Unmarshal(c.Data, got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(want, got) {
					t.Fatalf("mismatch\nwant %+v\ngot  %+v", want, got)
				}
			}
		})
	}
}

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

func TestEdgesMatchStd(t *testing.T) {
	inputs := []string{
		`{}`,
		` { "s" : "a" , "i" : -12 } `,
		`{"s":"tab\there \"q\" \\ \/ \u00e9 \ud83d\ude00 \ud83d x"}`,
		`{"s":"\ud83d\u0041"}`,
		`{"s":"plain ascii that is longer than eight bytes"}`,
		`{"i":0,"i8":-128,"u":18446744073709551615}`,
		`{"i8":128}`,
		`{"i":1.5}`,
		`{"i":01}`,
		`{"u":-1}`,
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
		`{"f":0.30000000000000004,"f32":16777217}`,
		`{"b":true,"p":5,"l":["a","b","c","d","e"]}`,
		`{"p":null,"l":null,"n":null,"s":null}`,
		`{"l":[]}`,
		`{"n":{"n":{"s":"deep","l":["x"]}}}`,
		`{"mix":"folded","MIX":"again","unknown":{"a":[1,{"b":"}]"}],"c":null},"i":9}`,
		`{"i":9,"s":"out of order","i":10}`,
		`{"s":"unterminated`,
		`{"s":"a"`,
		`{"s":"a",}`,
		`{"s":"a"} trailing`,
		`{"s":"ctrl` + "\x01" + `"}`,
		`{"s":123}`,
		`{"b":tru}`,
		`null`,
		`[]`,
		``,
	}
	for _, in := range inputs {
		var want, got edge
		wantErr := json.Unmarshal([]byte(in), &want)
		gotErr := jeson.Unmarshal([]byte(in), &got)
		if (wantErr == nil) != (gotErr == nil) {
			t.Errorf("%q: std err %v, jeson err %v", in, wantErr, gotErr)
			continue
		}
		if wantErr == nil && !reflect.DeepEqual(want, got) {
			t.Errorf("%q:\nwant %+v\ngot  %+v", in, want, got)
		}
	}
}
