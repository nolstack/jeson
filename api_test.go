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
