package bench

import (
	"encoding/json"
	"testing"

	gojson "github.com/goccy/go-json"

	"github.com/nolstack/jeson"
)

var encoders = []struct {
	name string
	fn   func(any) ([]byte, error)
}{
	{"std", json.Marshal},
	{"goccy", gojson.Marshal},
	{"jeson", jeson.Marshal},
}

type encodeCase struct {
	name  string
	value any
}

func encodeCases() []encodeCase {
	orders := make([]Order, 60)
	for i := range orders {
		orders[i] = makeOrder(i)
	}
	medium := makeOrder(7)
	var generic any
	if err := json.Unmarshal(mustMarshal(medium, false), &generic); err != nil {
		panic(err)
	}
	var headers map[string]string
	if err := json.Unmarshal(stringMap(), &headers); err != nil {
		panic(err)
	}
	return []encodeCase{
		{"Small", medium.Payment},
		{"SmallValue", *medium.Payment},
		{"Medium", &medium},
		{"Large", orders},
		{"MediumAny", generic},
		{"StringMap", headers},
		{"Ints", []int{1, 22, 333, 4444, 55555, 666666, 7777777, 88888888, -999999999}},
		{"Floats", []float64{0.5, 1.25, 3.14159, 1e-7, 12345.678, -0.001, 1e21, 42}},
		{"Strings", []string{"pendek", "agak panjang tanpa escape sama sekali di dalamnya", "ada \"kutip\" dan\nbaris baru", "unicode ☕ dan <html>"}},
	}
}

func BenchmarkEncode(b *testing.B) {
	for _, c := range encodeCases() {
		for _, e := range encoders {
			b.Run(c.name+"/"+e.name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := e.fn(c.value); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func TestEncodeMatchesStd(t *testing.T) {
	for _, c := range encodeCases() {
		want, err := json.Marshal(c.value)
		if err != nil {
			t.Fatal(err)
		}
		got, err := jeson.Marshal(c.value)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != string(got) {
			t.Errorf("%s:\nwant %s\ngot  %s", c.name, want, got)
		}
	}
}
