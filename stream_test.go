package jeson_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nolstack/jeson"
)

type streamDecoder interface {
	Decode(any) error
	Token() (json.Token, error)
	More() bool
	Buffered() io.Reader
	InputOffset() int64
	UseNumber()
	DisallowUnknownFields()
}

var (
	_ streamDecoder = (*json.Decoder)(nil)
	_ streamDecoder = (*jeson.Decoder)(nil)
)

// chunked hands out at most n bytes per Read and then fails with err (io.EOF
// when err is nil).
type chunked struct {
	data []byte
	n    int
	err  error
}

func (c *chunked) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		if c.err != nil {
			return 0, c.err
		}
		return 0, io.EOF
	}
	n := min(c.n, len(p), len(c.data))
	copy(p, c.data[:n])
	c.data = c.data[n:]
	return n, nil
}

var errBroken = errors.New("reader broke")

var readerKinds = []struct {
	name string
	make func(data []byte) io.Reader
}{
	{"whole", func(d []byte) io.Reader { return bytes.NewReader(d) }},
	{"byte", func(d []byte) io.Reader { return &chunked{data: bytes.Clone(d), n: 1} }},
	{"seven", func(d []byte) io.Reader { return &chunked{data: bytes.Clone(d), n: 7} }},
	{"broken", func(d []byte) io.Reader { return &chunked{data: bytes.Clone(d), n: 5, err: errBroken} }},
}

// show renders the value a target pointer holds, without pointer addresses.
func show(ptr any) string {
	b, err := json.Marshal(ptr)
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// shown is show for a successful decode. After an error the target's contents
// are unspecified in jeson, so they are left out of the comparison.
func shown(ptr any, err error) string {
	if err != nil {
		return "-"
	}
	return show(ptr)
}

// detail also shows dynamic types, to tell a Number from a float64.
func detail(ptr any) string {
	v := reflect.ValueOf(ptr).Elem()
	if v.Kind() == reflect.Struct {
		return show(ptr)
	}
	return fmt.Sprintf("%#v", v.Interface())
}

func describeErr(err error) string {
	if err == nil {
		return "ok"
	}
	out := fmt.Sprintf("%T %v", err, err)
	var se *json.SyntaxError
	if errors.As(err, &se) {
		// Since Go 1.25 or so, encoding/json names an unexpected non-ASCII
		// character by its first byte when the rest has not been read yet,
		// and by the whole character, one offset later, when it has: the
		// same stream gives either, depending on where reads end. jeson
		// reads ahead of where encoding/json would, so only the kind of
		// character is compared.
		if msg, ok := strings.CutPrefix(se.Error(), "invalid character '"); ok && msg != "" &&
			(msg[0] >= utf8.RuneSelf || len(msg) > 2 && strings.HasPrefix(msg, `\x`) && msg[2] >= '8') {
			_, rest, _ := strings.Cut(msg, "' ")
			return fmt.Sprintf("%T invalid character <non-ASCII> %s", err, rest)
		}
		out += fmt.Sprintf(" @%d", se.Offset)
	}
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		out += fmt.Sprintf(" @%d %s %s", te.Offset, te.Field, te.Value)
	}
	return out
}

// Each script drives a decoder and writes down everything observable.
var streamScripts = []struct {
	name string
	run  func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder)
}{
	{"decodeLoop", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		failures := 0
		for range 80 {
			v := newTarget()
			err := dec.Decode(v)
			fmt.Fprintf(log, "%s | %s | off=%d\n", shown(v, err), describeErr(err), dec.InputOffset())
			if err != nil {
				// Go round once more to see whether the error sticks.
				if failures++; failures == 3 {
					return
				}
			}
		}
	}},
	{"tokens", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		for range 200 {
			tok, err := dec.Token()
			fmt.Fprintf(log, "%T %v | %s | more=%v off=%d\n", tok, tok, describeErr(err), dec.More(), dec.InputOffset())
			if err != nil {
				return
			}
		}
	}},
	{"tokenThenDecode", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		tok, err := dec.Token()
		fmt.Fprintf(log, "open %v | %s\n", tok, describeErr(err))
		for n := 0; dec.More() && n < 50; n++ {
			v := newTarget()
			err := dec.Decode(v)
			fmt.Fprintf(log, "%s | %s | off=%d\n", shown(v, err), describeErr(err), dec.InputOffset())
			if err != nil {
				break
			}
		}
		tok, err = dec.Token()
		fmt.Fprintf(log, "close %v | %s | off=%d\n", tok, describeErr(err), dec.InputOffset())
		v := newTarget()
		fmt.Fprintf(log, "after %s\n", describeErr(dec.Decode(v)))
	}},
	{"decodeThenTokens", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		v := newTarget()
		err := dec.Decode(v)
		fmt.Fprintf(log, "%s | %s | off=%d\n", shown(v, err), describeErr(err), dec.InputOffset())
		for range 60 {
			tok, err := dec.Token()
			fmt.Fprintf(log, "%T %v | %s | off=%d\n", tok, tok, describeErr(err), dec.InputOffset())
			if err != nil {
				return
			}
		}
	}},
	{"buffered", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		v := newTarget()
		err := dec.Decode(v)
		rest, _ := io.ReadAll(dec.Buffered())
		// How much sits in the buffer is an implementation detail; what
		// must agree is the rest of the stream as a whole.
		tail, _ := io.ReadAll(src)
		fmt.Fprintf(log, "%s | %s | off=%d | rest=%q\n", shown(v, err), describeErr(err), dec.InputOffset(), string(rest)+string(tail))
	}},
	{"useNumber", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		dec.UseNumber()
		for range 20 {
			v := newTarget()
			err := dec.Decode(v)
			fmt.Fprintf(log, "%s | %s\n", detail(v), describeErr(err))
			if err != nil {
				return
			}
		}
	}},
	{"disallowUnknown", func(dec streamDecoder, src io.Reader, newTarget func() any, log *strings.Builder) {
		v := newTarget()
		fmt.Fprintf(log, "first %s\n", describeErr(dec.Decode(v)))
		dec.DisallowUnknownFields()
		for range 20 {
			v := newTarget()
			err := dec.Decode(v)
			fmt.Fprintf(log, "%s | %s\n", shown(v, err), describeErr(err))
			if err != nil {
				return
			}
		}
	}},
}

var streamTargets = []struct {
	name string
	new  func() any
}{
	{"any", func() any { return new(any) }},
	{"edge", func() any { return new(edge) }},
	{"ints", func() any { return new([]int) }},
}

func streamInputs() []string {
	long := `{"s":"` + strings.Repeat("panjang ", 300) + `","i":7}`
	many := strings.Repeat(`{"s":"a","i":1}`+"\n", 120)
	return []string{
		``, `  `, "\n\t ",
		`{"s":"a"} {"s":"b"}` + "\n" + `[1,2]` + "\n" + `"x" 12 true null`,
		`1 2 3`, `12`, `12 `, `-`, `-1`, `1.`, `1.5e`, `1e5`, `tru`, `true`, `truex`, `nul`, `nullnull`, `"str"`, `"str`, `"a\u00`, `"a\u00zz"`,
		`[1,2`, `[1,2]`, `[1,2]]`, `{"a":1}{"a":2}`, `{"a":1}x`, `{"a":1} x {"a":2}`, `{"a":}`, `{"a" 1}`, `{,}`, `[,]`, `x`,
		`{"s":"a"}` + "\n" + `{"s":1}` + "\n" + `{"s":"c","unknown":true}`,
		`[{"s":"a","i":1},{"s":"b","i":2},{"s":"c","zzz":[1,{"k":null}]}]`,
		`[[1,2],[3],[],[4,5,6]]`,
		`{"k":[1,2,{"x":null}],"s":"v","n":{"s":"in"}}`,
		`[1,"a",null,true,{"k":[]},1.5e3]  ` + `{"s":"tail"}`,
		long, long + long, many, many + `{"s":`,
		strings.Repeat(`[`, 600) + strings.Repeat(`]`, 600) + ` 1`,
		`{"s":"a"}` + strings.Repeat(" ", 700) + `{"s":"b"}`,
		"\xef\xbb\xbf{}", `{"s":"bad ` + "\xff" + `"}`,
	}
}

func runStream(t testing.TB, input string) {
	for _, target := range streamTargets {
		for _, kind := range readerKinds {
			for _, script := range streamScripts {
				var want, got strings.Builder
				stdSrc, ownSrc := kind.make([]byte(input)), kind.make([]byte(input))
				script.run(json.NewDecoder(stdSrc), stdSrc, target.new, &want)
				script.run(jeson.NewDecoder(ownSrc), ownSrc, target.new, &got)
				if want.String() != got.String() {
					t.Errorf("%s/%s/%s on %.80q:\n--- std\n%.1500s--- jeson\n%.1500s", script.name, kind.name, target.name, input, want.String(), got.String())
					return
				}
			}
		}
	}
}

func TestDecoderOracle(t *testing.T) {
	for _, in := range streamInputs() {
		runStream(t, in)
	}
	for _, in := range inputs {
		runStream(t, in)
	}
}

func TestDecoderStaysNative(t *testing.T) {
	stream := strings.Repeat(`{"s":"a","i":1,"l":["x","y"]}`+"\n", 50) + `12 "s" [1,2] true`
	before := jeson.Fallbacks()
	dec := jeson.NewDecoder(&chunked{data: []byte(stream), n: 13})
	n := 0
	for {
		var v any
		if err := dec.Decode(&v); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n != 54 {
		t.Fatalf("decoded %d values, want 54", n)
	}
	if d := jeson.Fallbacks() - before; d != 0 {
		t.Errorf("%d values fell back to encoding/json", d)
	}
}

type failingWriter struct{ after int }

func (w *failingWriter) Write(p []byte) (int, error) {
	if w.after--; w.after < 0 {
		return 0, errBroken
	}
	return len(p), nil
}

type streamEncoder interface {
	Encode(any) error
	SetIndent(prefix, indent string)
	SetEscapeHTML(bool)
}

func TestEncoderOracle(t *testing.T) {
	configs := []struct {
		name  string
		setup func(streamEncoder)
	}{
		{"default", func(streamEncoder) {}},
		{"noHTML", func(e streamEncoder) { e.SetEscapeHTML(false) }},
		{"indent", func(e streamEncoder) { e.SetIndent(">", "\t") }},
		{"indentNoHTML", func(e streamEncoder) { e.SetIndent("", "  "); e.SetEscapeHTML(false) }},
	}
	run := func(enc streamEncoder, log *strings.Builder) {
		for _, v := range marshalValues() {
			fmt.Fprintf(log, "%s\n", describeErr(enc.Encode(v)))
		}
	}
	for _, c := range configs {
		var wantOut, gotOut bytes.Buffer
		var wantLog, gotLog strings.Builder
		std, own := json.NewEncoder(&wantOut), jeson.NewEncoder(&gotOut)
		c.setup(std)
		c.setup(own)
		run(std, &wantLog)
		run(own, &gotLog)
		if wantLog.String() != gotLog.String() {
			t.Errorf("%s: error transcripts differ", c.name)
		}
		if !bytes.Equal(wantOut.Bytes(), gotOut.Bytes()) {
			w, g := strings.Split(wantOut.String(), "\n"), strings.Split(gotOut.String(), "\n")
			for i := range w {
				if i >= len(g) || w[i] != g[i] {
					t.Errorf("%s: output line %d:\nwant %.300s\ngot  %.300s", c.name, i, w[i], g[min(i, len(g)-1)])
					break
				}
			}
		}
	}

	// A write error is returned by every later call.
	var wantLog, gotLog strings.Builder
	std, own := json.NewEncoder(&failingWriter{after: 2}), jeson.NewEncoder(&failingWriter{after: 2})
	for range 5 {
		fmt.Fprintf(&wantLog, "%s\n", describeErr(std.Encode(map[string]int{"a": 1})))
		fmt.Fprintf(&gotLog, "%s\n", describeErr(own.Encode(map[string]int{"a": 1})))
	}
	if wantLog.String() != gotLog.String() {
		t.Errorf("write errors:\nwant %s\ngot  %s", wantLog.String(), gotLog.String())
	}
}

// TestDecoderLongSkippedMember covers values whose longest member has no
// field in the target and arrives over many reads: it is checked while it
// arrives. Every case runs several times, since what a Decoder does depends
// on what earlier values of the type were like.
func TestDecoderLongSkippedMember(t *testing.T) {
	type counted struct {
		Count int    `json:"count"`
		Name  string `json:"name"`
		Tail  []int  `json:"tail"`
	}
	item := `{"id":7919,"name":"user \"1\"","score":0.125,"ok":false,"tags":["a","b\\"],"at":{"x":-1.5e3,"y":null}}`
	items := "[" + strings.Repeat(item+", ", 300) + item + "]"
	deep := strings.Repeat("[", 80) + strings.Repeat("]", 80)
	deeper := strings.Repeat(`[{"a":`, 300) + "1" + strings.Repeat("}]", 300)
	// late puts a fault into the last item instead of the first.
	late := func(old, bad string) string {
		at := strings.LastIndex(items, old)
		return items[:at] + bad + items[at+len(old):]
	}
	docs := []string{
		`{"items":` + items + `,"count":20000}`,
		`{"count":1,"items":` + items + `}`,
		`{"name":"n","items":` + items + `,"tail":[1,2,3],"more":` + items + `,"count":7}`,
		` { "items" : ` + items + ` , "count" : 3 } {"count":4}`,
		`{"items":` + strings.Repeat(`1234567890,`, 2000) + `0,"count":1}`,
		`{"items":` + strings.Replace(items, "1234", "", 1) + `,"count":"wrong"}`,
		`{"items":"` + strings.Repeat(`long string \" `, 500) + `","count":2}`,
		`{"items":` + deep + `,"count":5}`,
		`{"items":[` + items + `,` + deep + `],"count":6}`,
		// Malformed inside the member, at its end, and after it.
		`{"items":` + strings.Replace(items, `"ok":false`, `"ok":fals`, 1) + `,"count":1}`,
		`{"items":` + late(`"ok":false`, `"ok":fals`) + `,"count":1}`,
		`{"items":` + late(`"score":0.125`, `"score":0.`) + `,"count":1}`,
		`{"items":` + late(`"tags":["a",`, `"tags":["a" `) + `,"count":1}`,
		`{"items":` + late(`"b\\"`, `"b\q"`) + `,"count":1}`,
		`{"items":` + late(`"y":null`, `"y" null`) + `,"count":1}`,
		`{"items":` + late(`"at":{`, `"at":[`) + `,"count":1}`,
		`{"items":` + deeper + `,"count":8}`,
		`{"items":[` + items + `,` + deeper + `],"count":9}`,
		`{"items":` + deeper[:len(deeper)-5] + `,"count":8}`,
		`{"items":` + strings.Replace(items, `"score":0.125`, `"score":0.`, 1) + `,"count":1}`,
		`{"items":` + items[:len(items)/2] + `,"count":1}`,
		`{"items":` + items[:len(items)-1] + `,"count":1}`,
		`{"items":` + items + `,"count":}`,
		`{"items":` + items + ` "count":1}`,
		`{"items":` + items[:len(items)/3],
		`{"count":tru,"items":` + items + `}`,
	}
	for round := range 3 {
		for _, doc := range docs {
			for _, n := range []int{1, 7, 64, 1000, 4096, 1 << 20} {
				std := json.NewDecoder(&chunked{data: []byte(doc), n: n})
				own := jeson.NewDecoder(&chunked{data: []byte(doc), n: n})
				for k := 0; k < 3; k++ {
					var want, got counted
					wantErr, gotErr := std.Decode(&want), own.Decode(&got)
					if errText(wantErr) != errText(gotErr) {
						t.Fatalf("round %d, %.40q in reads of %d, value %d:\nstd   %v\njeson %v", round, doc, n, k, wantErr, gotErr)
					}
					if wantErr == nil && !reflect.DeepEqual(want, got) {
						t.Fatalf("round %d, %.40q in reads of %d, value %d:\nstd   %+v\njeson %+v", round, doc, n, k, want, got)
					}
					if std.InputOffset() != own.InputOffset() {
						t.Fatalf("round %d, %.40q in reads of %d, value %d: offset %d, want %d", round, doc, n, k, own.InputOffset(), std.InputOffset())
					}
					if se, ok := wantErr.(*json.SyntaxError); ok {
						if ge, _ := gotErr.(*json.SyntaxError); ge == nil || ge.Offset != se.Offset {
							t.Fatalf("round %d, %.40q in reads of %d: syntax error %+v, want offset %d", round, doc, n, gotErr, se.Offset)
						}
					}
					if te, ok := wantErr.(*json.UnmarshalTypeError); ok {
						if ge, _ := gotErr.(*json.UnmarshalTypeError); ge == nil || ge.Offset != te.Offset {
							t.Fatalf("round %d, %.40q in reads of %d: type error %+v, want offset %d", round, doc, n, gotErr, te.Offset)
						}
					}
					if wantErr != nil {
						break
					}
				}
			}
		}
	}
}

// frameEnd is the plain form of the framing scan: brackets outside strings,
// one byte at a time.
func frameEnd(s string) int {
	depth, inStr, esc := 0, false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case esc:
			esc = false
		case inStr:
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			if depth--; depth <= 0 {
				return i + 1
			}
		}
	}
	return -1
}

func checkFrame(t *testing.T, s string) {
	t.Helper()
	want := frameEnd(s)
	for _, step := range []int{1, 3, 8, 13, 64, 1 << 20} {
		if got := jeson.FrameEnd(s, step); got != want {
			t.Fatalf("frame of %q in steps of %d: got %d, want %d", s, step, got, want)
		}
	}
}

func TestFrame(t *testing.T) {
	for _, in := range streamInputs() {
		checkFrame(t, in)
	}
	for _, in := range []string{
		`{"a":"#\"#","b":["]","}",{"c":"\\"}],"d":"\\\""}`,
		`["\"#\"#\"#\"#", "########", "\\\\\\\\\\\\\\\"]"]`,
		`{"k":"` + strings.Repeat(`"#`, 40) + `}`,
		`[[[[[[[[[[]]]]]]]]]] tail`,
		`{"é":"日本語]}","x":[1,2,{"y":"}"}]}{"next":1}`,
		`[` + strings.Repeat(`{"a":[1,2,3],"b":"x]y"},`, 50) + `0]`,
	} {
		checkFrame(t, in)
	}
}

func FuzzFrame(f *testing.F) {
	for _, in := range streamInputs() {
		if len(in) < 400 {
			f.Add([]byte(in))
		}
	}
	f.Add([]byte(`{"a":"#\"#","b":["]","}",{"c":"\\"}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkFrame(t, string(data))
	})
}

func FuzzDecoder(f *testing.F) {
	for _, in := range streamInputs() {
		if len(in) < 400 {
			f.Add([]byte(in))
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		runStream(t, string(data))
	})
}
