package bench

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	gojson "github.com/goccy/go-json"

	"github.com/nolstack/jeson"
)

type valueDecoder interface{ Decode(any) error }

type valueEncoder interface{ Encode(any) error }

var streamDecoders = []struct {
	name string
	new  func(io.Reader) valueDecoder
}{
	{"std", func(r io.Reader) valueDecoder { return json.NewDecoder(r) }},
	{"goccy", func(r io.Reader) valueDecoder { return gojson.NewDecoder(r) }},
	{"jeson", func(r io.Reader) valueDecoder { return jeson.NewDecoder(r) }},
}

var streamEncoders = []struct {
	name string
	new  func(io.Writer) valueEncoder
}{
	{"std", func(w io.Writer) valueEncoder { return json.NewEncoder(w) }},
	{"goccy", func(w io.Writer) valueEncoder { return gojson.NewEncoder(w) }},
	{"jeson", func(w io.Writer) valueEncoder { return jeson.NewEncoder(w) }},
}

// ndjson is 60 orders, one per line.
func ndjson() []byte {
	var out bytes.Buffer
	for i := range 60 {
		out.Write(mustMarshal(makeOrder(i), false))
		out.WriteByte('\n')
	}
	return out.Bytes()
}

func BenchmarkStreamDecode(b *testing.B) {
	lines := ndjson()
	single := mustMarshal(makeOrder(7), false)
	for _, d := range streamDecoders {
		// A long-lived stream of many values.
		b.Run("Lines/"+d.name, func(b *testing.B) {
			b.SetBytes(int64(len(lines)))
			b.ReportAllocs()
			for b.Loop() {
				dec := d.new(bytes.NewReader(lines))
				for {
					var o Order
					if err := dec.Decode(&o); err == io.EOF {
						break
					} else if err != nil {
						b.Fatal(err)
					}
				}
			}
		})
		// One decoder per value, as for a request body.
		b.Run("Body/"+d.name, func(b *testing.B) {
			b.SetBytes(int64(len(single)))
			b.ReportAllocs()
			for b.Loop() {
				var o Order
				if err := d.new(bytes.NewReader(single)).Decode(&o); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkStreamEncode(b *testing.B) {
	order := makeOrder(7)
	for _, e := range streamEncoders {
		b.Run("Reused/"+e.name, func(b *testing.B) {
			b.ReportAllocs()
			enc := e.new(io.Discard)
			for b.Loop() {
				if err := enc.Encode(&order); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Response/"+e.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := e.new(io.Discard).Encode(&order); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestStreamsMatchStd(t *testing.T) {
	lines := ndjson()
	std, own := json.NewDecoder(bytes.NewReader(lines)), jeson.NewDecoder(bytes.NewReader(lines))
	n := 0
	for {
		var want, got Order
		wantErr, gotErr := std.Decode(&want), own.Decode(&got)
		if wantErr != gotErr {
			t.Fatalf("value %d: std err %v, jeson err %v", n, wantErr, gotErr)
		}
		if wantErr == io.EOF {
			break
		}
		a, _ := json.Marshal(want)
		c, _ := json.Marshal(got)
		if !bytes.Equal(a, c) {
			t.Fatalf("value %d differs", n)
		}
		n++
	}
	if n != 60 {
		t.Fatalf("decoded %d values", n)
	}
}
