package jeson_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nolstack/jeson"
)

func byteInputs() []string {
	out := append([]string{}, inputs...)
	out = append(out, streamInputs()...)
	return append(out,
		" { \"a\" : [ 1 , 2 , { \"b\" : \"x y\\tz\" } ] , \"c\" : null } ",
		"[\n\t1,\n\t\"<&>\",\n\t\"\xe2\x80\xa8 \xe2\x80\xa9\"\n]",
		`"<script>&amp;</script>"`,
		`<&> outside any string`,
		"\xe2\x80\xa8", "\xe2\x80", "\xe2",
		strings.Repeat("[", 520)+strings.Repeat("]", 520),
		strings.Repeat("[", 10001)+strings.Repeat("]", 10001),
		"  \n", `{"a":1}  `, `{"a":1} x`,
	)
}

func checkBytes(t testing.TB, in []byte) {
	t.Helper()
	if want, got := json.Valid(in), jeson.Valid(in); want != got {
		t.Errorf("Valid(%.120q): want %v, got %v", in, want, got)
	}

	want, got := bytes.NewBufferString("pre:"), bytes.NewBufferString("pre:")
	wantErr, gotErr := json.Compact(want, in), jeson.Compact(got, in)
	if errText(wantErr) != errText(gotErr) || want.String() != got.String() {
		t.Errorf("Compact(%.120q):\nwant %.200q (%v)\ngot  %.200q (%v)", in, want.String(), wantErr, got.String(), gotErr)
	}

	want, got = bytes.NewBufferString("pre:"), bytes.NewBufferString("pre:")
	json.HTMLEscape(want, in)
	jeson.HTMLEscape(got, in)
	if want.String() != got.String() {
		t.Errorf("HTMLEscape(%.120q):\nwant %.200q\ngot  %.200q", in, want.String(), got.String())
	}

	want, got = bytes.NewBufferString("pre:"), bytes.NewBufferString("pre:")
	wantErr, gotErr = json.Indent(want, in, ">", "\t"), jeson.Indent(got, in, ">", "\t")
	if errText(wantErr) != errText(gotErr) || want.String() != got.String() {
		t.Errorf("Indent(%.120q) differs", in)
	}
}

func TestByteHelpers(t *testing.T) {
	for _, in := range byteInputs() {
		checkBytes(t, []byte(in))
	}
}

func FuzzByteHelpers(f *testing.F) {
	for _, in := range byteInputs() {
		if len(in) < 600 {
			f.Add([]byte(in))
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) { checkBytes(t, data) })
}

// checkWalk holds the compact-input check to what it promises: whenever it
// says yes, the input is valid, already compact, and has nothing the chosen
// escaping would change.
func checkWalk(t testing.TB, in string) {
	t.Helper()
	for _, f := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		if !jeson.WalkCompact(in, f[0], f[1]) {
			continue
		}
		if !json.Valid([]byte(in)) {
			t.Fatalf("html=%v seps=%v accepted invalid %q", f[0], f[1], in)
		}
		var out bytes.Buffer
		if err := json.Compact(&out, []byte(in)); err != nil || out.String() != in {
			t.Fatalf("html=%v seps=%v accepted %q, which compacts to %q", f[0], f[1], in, out.String())
		}
		if f[0] && strings.ContainsAny(in, "<>&") || f[1] && (strings.Contains(in, " ") || strings.Contains(in, " ")) {
			t.Fatalf("html=%v seps=%v accepted %q, which needs escaping", f[0], f[1], in)
		}
	}
}

func TestWalkCompact(t *testing.T) {
	for _, in := range inputs {
		checkWalk(t, in)
	}
	long := strings.Repeat(`{"id":123456,"name":"alice \"x\" é","t":["a","b"],"s":-12.5e3,"ok":true,"n":{"x":1,"y":null}},`, 9)
	for _, in := range []string{
		"[" + long + "0]", `{"a":"<"}`, `{"a":" "}`, "{\"a\":\"\xe2\x80\xa8\"}", "{\"a\":\"\xe2\x80\xa9x\"}",
		`{"a":1}x`, `{"a":1}}`, `[1,]`, `{"a":1,}`, `{"a"1}`, `[01]`, `[1.]`, `["\q"]`, `["\u12g4"]`, `{"a":tru}`,
		strings.Repeat("[", 64) + strings.Repeat("]", 64), strings.Repeat("[", 65) + strings.Repeat("]", 65),
		`[{"a":[{"b":[]}],"c":{}}]`, `{"":""}`, "[\"\x01\"]", "[\"\xff\"]",
	} {
		checkWalk(t, in)
	}
	if !jeson.WalkCompact("["+long+"0]", true, true) {
		t.Error("compact input with escapes in strings was not accepted")
	}
}

func FuzzWalkCompact(f *testing.F) {
	for _, in := range inputs {
		if len(in) < 300 {
			f.Add(in)
		}
	}
	f.Fuzz(func(t *testing.T, in string) {
		checkWalk(t, in)
	})
}
