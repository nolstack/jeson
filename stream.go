package jeson

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"unsafe"
)

type (
	Token = json.Token
	Delim = json.Delim
)

// A Decoder reads and decodes JSON values from an input stream.
//
// Plain Decode calls are handled here. Token, More, the decoding options and
// every malformed input are handled by an encoding/json decoder that takes
// over at the current position, so their behavior is the standard library's.
type Decoder struct {
	r       io.Reader
	buf     []byte
	scanp   int   // start of unread data in buf
	scanned int64 // bytes consumed before buf[0]
	rerr    error // what the reader returned last, io.EOF included

	std  *json.Decoder
	base int64         // stream offset where std took over
	held *bytes.Reader // what was buffered here at that point

	useNumber, disallowUnknown bool
}

// NewDecoder returns a new decoder that reads from r.
func NewDecoder(r io.Reader) *Decoder { return &Decoder{r: r} }

// UseNumber causes the Decoder to unmarshal a number into an interface value
// as a Number instead of as a float64.
func (dec *Decoder) UseNumber() {
	dec.useNumber = true
	if dec.std != nil {
		dec.std.UseNumber()
	}
}

// DisallowUnknownFields causes the Decoder to return an error when the
// destination is a struct and the input contains object keys which do not
// match any non-ignored, exported fields in the destination.
func (dec *Decoder) DisallowUnknownFields() {
	dec.disallowUnknown = true
	if dec.std != nil {
		dec.std.DisallowUnknownFields()
	}
}

// replay yields a reader error again after the bytes read before it.
type replay struct{ err error }

func (r replay) Read([]byte) (int, error) { return 0, r.err }

// handover returns the encoding/json decoder for the rest of the stream,
// creating it at the current position on first use.
func (dec *Decoder) handover() *json.Decoder {
	if dec.std == nil {
		dec.base = dec.scanned + int64(dec.scanp)
		rest := io.Reader(dec.r)
		if dec.rerr != nil {
			rest = replay{dec.rerr}
		}
		dec.held = bytes.NewReader(dec.buf[dec.scanp:])
		dec.std = json.NewDecoder(io.MultiReader(dec.held, rest))
		if dec.useNumber {
			dec.std.UseNumber()
		}
		if dec.disallowUnknown {
			dec.std.DisallowUnknownFields()
		}
	}
	return dec.std
}

// rebase turns an offset counted from the handover point into one counted
// from the start of the stream.
func (dec *Decoder) rebase(err error) error {
	if dec.base == 0 {
		return err
	}
	switch e := err.(type) {
	case *json.SyntaxError:
		shifted := *e
		shifted.Offset += dec.base
		return &shifted
	}
	return err
}

// Decode reads the next JSON-encoded value from its input and stores it in the
// value pointed to by v.
func (dec *Decoder) Decode(v any) error {
	if dec.std != nil || dec.useNumber || dec.disallowUnknown {
		return dec.rebase(dec.handover().Decode(v))
	}
	for {
		d := decoder{s: unsafe.String(unsafe.SliceData(dec.buf), len(dec.buf))}
		start := d.ws(dec.scanp)

		// Decode straight from the buffer. If that works and the value is
		// known to be complete, it was read once. If it does not, the
		// scan below finds out whether the value is cut off, malformed,
		// or just not something the fast path handles.
		if start < len(dec.buf) {
			if end, ok := decodeAt(dec.buf, start, v); ok &&
				(end < len(dec.buf) || dec.rerr == io.EOF || !needsLookahead(dec.buf[start])) {
				dec.scanp = end
				return nil
			}
		}

		end, err := d.skip(start)
		switch {
		case err == nil && (end < len(dec.buf) || dec.rerr == io.EOF || !needsLookahead(dec.buf[start])):
			before := dec.scanp
			dec.scanp = end
			err := Unmarshal(dec.buf[start:end:end], v)
			if te, ok := err.(*json.UnmarshalTypeError); ok && stdStream.spaceInOffset && start > before {
				shifted := *te
				shifted.Offset += int64(start - before)
				return &shifted
			}
			return err
		case err == errBail, dec.rerr != nil:
			// Malformed input, or the stream ended inside or before a
			// value: encoding/json reports it and keeps that state.
			return dec.rebase(dec.handover().Decode(v))
		}
		dec.refill()
	}
}

// decodeAt decodes the value starting at data[start] into v and returns the
// index after it. It reports false for anything the decoder does not handle
// itself, in which case v may have been partly written.
func decodeAt(data []byte, start int, v any) (int, bool) {
	e := (*eface)(unsafe.Pointer(&v))
	root := lookup(e.typ, v)
	if root == nil || e.data == nil {
		return 0, false
	}
	d := decoder{s: unsafe.String(unsafe.SliceData(data), len(data))}
	end, err := d.value(root, e.data, start)
	return end, err == nil
}

// needsLookahead reports whether a top-level value starting with c is only
// known to be complete once the byte after it, or a clean end of input, has
// been seen. That always holds for numbers. Objects and arrays end at their
// closing bracket. Strings and literals depend on the Go version.
func needsLookahead(c byte) bool {
	switch {
	case c == '{' || c == '[':
		return false
	case c == '-' || c-'0' <= 9:
		return true
	}
	return !stdStream.eagerScalars
}

// stdStream records two stream behaviors of this Go version's encoding/json
// that changed between releases, probed once at startup.
var stdStream = func() (t struct{ eagerScalars, spaceInOffset, tokenOffsetInStream bool }) {
	// Does a type error from Token carry a stream position? Then it moves
	// with the bytes in front of the value.
	tokenOffset := func(in string) int64 {
		dec := json.NewDecoder(bytes.NewReader([]byte(in)))
		for {
			_, err := dec.Token()
			if te, ok := err.(*json.UnmarshalTypeError); ok {
				return te.Offset
			}
			if err != nil {
				return 0
			}
		}
	}
	t.tokenOffsetInStream = tokenOffset(`[10,1e999]`) > tokenOffset(`[0,1e999]`)

	// Is a top-level string returned before the byte after it is read?
	var v any
	early := json.NewDecoder(io.MultiReader(bytes.NewReader([]byte(`"s"`)), replay{errShort}))
	t.eagerScalars = early.Decode(&v) == nil

	// Does a type error's offset count whitespace before the value?
	offset := func(in string) int64 {
		var n int
		te, _ := json.NewDecoder(bytes.NewReader([]byte(in))).Decode(&n).(*json.UnmarshalTypeError)
		if te == nil {
			return 0
		}
		return te.Offset
	}
	t.spaceInOffset = offset(` "x"`) > offset(`"x"`)
	return t
}()

// refill reads more input, first dropping the bytes already consumed.
func (dec *Decoder) refill() {
	if dec.scanp > 0 {
		dec.scanned += int64(dec.scanp)
		n := copy(dec.buf, dec.buf[dec.scanp:])
		dec.buf = dec.buf[:n]
		dec.scanp = 0
	}
	// Large enough that a typical request body arrives in one read.
	const minRead = 4096
	want, exact := minRead, false
	switch r := dec.r.(type) {
	case *bytes.Reader:
		want, exact = r.Len(), true
	case *strings.Reader:
		want, exact = r.Len(), true
	case *bytes.Buffer:
		want, exact = r.Len(), true
	}
	if exact {
		// An in-memory reader says how much is left: take exactly that, or
		// make a one-byte read to see its end of input.
		want = max(want, 1)
		if cap(dec.buf)-len(dec.buf) < want {
			grown := make([]byte, len(dec.buf), len(dec.buf)+want)
			copy(grown, dec.buf)
			dec.buf = grown
		}
	} else if cap(dec.buf)-len(dec.buf) < minRead {
		grown := make([]byte, len(dec.buf), 2*cap(dec.buf)+minRead)
		copy(grown, dec.buf)
		dec.buf = grown
	}
	n, err := dec.r.Read(dec.buf[len(dec.buf):cap(dec.buf)])
	dec.buf = dec.buf[:len(dec.buf)+n]
	dec.rerr = err
}

// Buffered returns a reader of the data remaining in the Decoder's buffer. The
// reader is valid until the next call to Decode.
func (dec *Decoder) Buffered() io.Reader {
	if dec.std != nil {
		// Whatever std has not yet pulled out of the bytes held here is
		// buffered data too.
		unread := dec.buf[len(dec.buf)-dec.held.Len():]
		return io.MultiReader(dec.std.Buffered(), bytes.NewReader(unread))
	}
	return bytes.NewReader(dec.buf[dec.scanp:])
}

// InputOffset returns the input stream byte offset of the current decoder
// position.
func (dec *Decoder) InputOffset() int64 {
	if dec.std != nil {
		return dec.base + dec.std.InputOffset()
	}
	return dec.scanned + int64(dec.scanp)
}

// More reports whether there is another element in the current array or
// object being parsed.
func (dec *Decoder) More() bool { return dec.handover().More() }

// Token returns the next JSON token in the input stream. At the end of the
// input stream, Token returns nil, io.EOF.
func (dec *Decoder) Token() (Token, error) {
	tok, err := dec.handover().Token()
	// Where Token reports type errors by stream position, shift those too.
	if te, ok := err.(*json.UnmarshalTypeError); ok && dec.base != 0 && stdStream.tokenOffsetInStream {
		shifted := *te
		shifted.Offset += dec.base
		return tok, &shifted
	}
	return tok, dec.rebase(err)
}

// An Encoder writes JSON values to an output stream.
type Encoder struct {
	w              io.Writer
	err            error
	html           bool
	prefix, indent string
	indented       bytes.Buffer
}

var outputs = sync.Pool{New: func() any {
	b := make([]byte, 0, 1024)
	return &b
}}

// NewEncoder returns a new encoder that writes to w.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{w: w, html: true} }

// SetIndent instructs the encoder to format each subsequent encoded value as
// if indented by the package-level function Indent(dst, src, prefix, indent).
// Calling SetIndent("", "") disables indentation.
func (enc *Encoder) SetIndent(prefix, indent string) { enc.prefix, enc.indent = prefix, indent }

// SetEscapeHTML specifies whether problematic HTML characters should be
// escaped inside JSON quoted strings. The default is to escape them.
func (enc *Encoder) SetEscapeHTML(on bool) { enc.html = on }

// Encode writes the JSON encoding of v to the stream, followed by a newline.
func (enc *Encoder) Encode(v any) error {
	if enc.err != nil {
		return enc.err
	}
	// The buffer comes from a pool rather than the Encoder, so an Encoder
	// made for a single response costs no buffer growth either.
	held := outputs.Get().(*[]byte)
	e := encoder{html: enc.html}
	b, ok := e.iface((*held)[:0], v)
	e.release(ok)
	defer func() {
		if cap(b) <= 1<<20 {
			*held = b
			outputs.Put(held)
		}
	}()
	if ok {
		b = append(b, '\n')
	} else {
		// Let encoding/json produce the error, or the output for the few
		// values only it handles.
		var out bytes.Buffer
		std := json.NewEncoder(&out)
		std.SetEscapeHTML(enc.html)
		if err := std.Encode(v); err != nil {
			return err
		}
		b = append(b[:0], out.Bytes()...)
	}
	out := b
	if enc.prefix != "" || enc.indent != "" {
		enc.indented.Reset()
		if err := json.Indent(&enc.indented, b, enc.prefix, enc.indent); err != nil {
			return err
		}
		out = enc.indented.Bytes()
	}
	if _, err := enc.w.Write(out); err != nil {
		enc.err = err
	}
	return enc.err
}
