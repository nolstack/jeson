package jeson

import (
	"bytes"
	"encoding/json"
	"io"
	"math/bits"
	"strings"
	"sync"
	"sync/atomic"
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
	scanp   int      // start of unread data in buf
	scanned int64    // bytes consumed before buf[0]
	rerr    error    // what the reader returned last, io.EOF included
	tail    [16]byte // holds the unread bytes once the buffer is given up
	box     *[]byte  // what the buffer came out of the pool in

	frame   frame // the value now arriving, when it spans reads
	crowded bool  // the first read filled the buffer
	hint    *atomic.Uint32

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
	slot := typeSlot((*eface)(unsafe.Pointer(&v)).typ)
	dec.hint = &streamHints[slot]
	skims := &streamSkims[slot]
	for {
		d := decoder{s: unsafe.String(unsafe.SliceData(dec.buf), len(dec.buf))}
		start := d.ws(dec.scanp)

		if start < len(dec.buf) {
			// A value is tracked across reads by where it starts in the
			// stream.
			f := &dec.frame
			if origin := dec.scanned + int64(start); f.origin != origin || !f.active {
				*f = frame{origin: origin, active: true}
				// Values of this type have been about this long before.
				// Until this one is, it is neither decoded early, which
				// would fail, nor checked over while it arrives.
				// The exception is a type whose values held a long member
				// to skip: one early attempt finds where it starts.
				if usual := int(dec.hint.Load()); len(dec.buf)-start < usual && dec.rerr == nil {
					if known := skims.Load(); known >= skimNo {
						// Not for this type; ask again after a while.
						f.tried = true
						if known--; known < skimNo {
							known = 0
						}
						skims.Store(known)
					}
					f.usual = usual + usual/8 + 64
				}
			}

			// A member being skipped is checked as it arrives, each byte
			// once, and remembered so that decoding steps over it.
			if f.skimming {
				end, state, err := d.scanNested(start+f.skimPos, f.skimState)
				switch {
				case err == nil:
					f.skimming, f.skimEnd = false, end-start
					f.off = f.skimEnd
					f.check = max(f.check, f.usual, 2*(len(dec.buf)-start))
				case err == errShort && state.phase == scanStuck:
					// Too deep to pick up again; the frame goes over it.
					f.skimming = false
				case err == errShort && dec.rerr == nil:
					f.skimPos, f.skimState = end-start, state
					dec.refill()
					continue
				default:
					return dec.rebase(dec.handover().Decode(v))
				}
			}

			// An object or array that already took one failed attempt is
			// arriving in pieces. Only the new bytes are scanned, for
			// brackets and strings alone, until it closes; decoding again
			// after every read would cost time quadratic in its size.
			if dec.crowded {
				f.tried, dec.crowded = true, false
			}
			if f.tried && (dec.buf[start] == '{' || dec.buf[start] == '[') && !f.advance(d.s, start) && dec.rerr == nil {
				// Now and then validate what has arrived, so that input
				// which never closes is reported instead of buffered
				// without end.
				if size := len(dec.buf) - start; size >= f.check {
					if _, err := d.skip(start); err == errBail {
						return dec.rebase(dec.handover().Decode(v))
					}
					// While the value is small that is cheap enough to do
					// on every read, which reports an error exactly when
					// encoding/json would; after that, each time it has
					// doubled, so a reader that hands out a few bytes at
					// a time does not make the checks quadratic.
					f.check = size + 1
					if size >= 256 {
						// Nor is it checked again before it is as long
						// as values of its type usually are.
						f.check = max(2*size, f.usual)
					}
				}
				dec.refill()
				continue
			}

			// Decode straight from the buffer. If that works and the value
			// is known to be complete, it was read once. If it does not,
			// the scan below finds out whether the value is cut off,
			// malformed, or just not something the fast path handles.
			early := !f.tried
			f.tried = true
			memoAt, memoEnd := 0, 0
			if f.skimEnd != 0 {
				memoAt, memoEnd = start+f.skimAt, start+f.skimEnd
			}
			end, ok, shortAt := decodeAt(dec.buf, start, v, memoAt, memoEnd)
			if !ok && early {
				// The input ended inside a member that is only skipped:
				// from here on that member is checked as it arrives.
				begun := false
				if shortAt > start && dec.rerr == nil && f.off <= shortAt-start && !f.advance(d.s[:shortAt], start) {
					at := shortAt - start
					f.skimming, f.skimAt, f.skimPos, f.skimState = true, at, at, scanState{}
					begun = true
				}
				// An attempt on only a few bytes says nothing either way.
				if known := skims.Load(); begun && known != skimYes {
					skims.Store(skimYes)
				} else if !begun && len(dec.buf)-start >= 256 {
					skims.Store(skimNo + skimPause)
				}
				if begun {
					continue
				}
			}
			if ok && (end < len(dec.buf) || dec.rerr == io.EOF || !needsLookahead(dec.buf[start])) {
				dec.scanp = end
				f.active = false
				// Remember the size: up at once, down gradually.
				if size, last := uint32(min(end-start, 1<<30)), dec.hint.Load(); size > last {
					dec.hint.Store(size)
				} else if size < last {
					dec.hint.Store(last - (last-size+7)/8)
				}
				// The early attempt is worth repeating only if the member
				// it found made up most of the value.
				if f.skimAt != 0 && 2*(f.skimEnd-f.skimAt) < end-start {
					skims.Store(skimNo + skimPause)
				}
				dec.drained()
				return nil
			}
		}

		end, err := d.skip(start)
		switch {
		case err == nil && (end < len(dec.buf) || dec.rerr == io.EOF || !needsLookahead(dec.buf[start])):
			before := dec.scanp
			dec.scanp = end
			dec.frame.active = false
			err := Unmarshal(dec.buf[start:end:end], v)
			dec.drained()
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

// streamHints remembers, per target type, how long the values decoded from
// streams have been.
var streamHints [256]atomic.Uint32

// streamSkims remembers, per target type, whether the last value that arrived
// in pieces had the input end inside a member the type has no field for:
// zero while that is not known yet.
var streamSkims [256]atomic.Uint32

const (
	skimYes = 1
	skimNo  = 2 // and above: counts down the values left until the next try

	skimPause = 255
)

// frame follows one object or array that arrives over several reads.
type frame struct {
	origin int64 // stream offset where the value starts
	active bool
	tried  bool // a direct decode was attempted
	off    int  // bytes of the value scanned so far
	depth  int
	inStr  bool
	esc    bool // the last byte scanned was a backslash inside a string
	check  int  // buffered size at which to validate next
	usual  int  // how long values of this type have been, if this one is still shorter

	// A member the target has no field for, checked as it arrives: skimAt
	// and skimEnd are its bounds, the latter set once it is complete, and
	// skimPos and skimState where the check stands. All are offsets from the
	// start of the value.
	skimming        bool
	skimAt, skimEnd int
	skimPos         int
	skimState       scanState
}

// advance scans the bytes of the value at s[start:] that it has not seen yet,
// tracking only brackets and strings, and reports whether the value has
// closed. It does not validate; the decoder does that once the value is whole.
//
// Eight bytes are taken at a time. Which of them lie inside a string follows
// from the parity of the quotes before each, which one multiplication gives
// for all eight; brackets outside strings are then counted. A word holding a
// backslash, or one in which the value could close, is walked byte by byte.
func (f *frame) advance(s string, start int) bool {
	i := start + f.off
	for i+8 <= len(s) {
		w := load64(s, i)
		b := w ^ (lsb * '\\')
		if f.esc || (b-lsb)&^b&msb != 0 {
			if f.walk(s, i, i+8, start) {
				return true
			}
			i += 8
			continue
		}
		q := exactZero(w ^ (lsb * '"'))
		// The low bit of byte k is the parity of the quotes in bytes 0..k.
		parity := (q >> 7) * lsb
		// All four brackets become 0x79 once bit 5 is set and bits 1 and 2
		// are cleared; this test may also fire on a few other bytes.
		if t := (w|lsb*0x20)&(lsb*0xF9) ^ (lsb * 0x79); (t-lsb)&^t&msb != 0 {
			folded := w | lsb*0x20
			opens := exactZero(folded ^ (lsb * '{'))
			closes := exactZero(folded ^ (lsb * '}'))
			inside := parity << 7 & msb
			if f.inStr {
				inside ^= msb
			}
			opens, closes = opens&^inside, closes&^inside
			if closes != 0 {
				n := bits.OnesCount64(closes)
				if f.depth <= n {
					// The value may close in this word.
					if f.walk(s, i, i+8, start) {
						return true
					}
					i += 8
					continue
				}
				f.depth -= n
			}
			f.depth += bits.OnesCount64(opens)
		}
		if parity>>56&1 != 0 {
			f.inStr = !f.inStr
		}
		i += 8
	}
	if f.walk(s, i, len(s), start) {
		return true
	}
	f.off = len(s) - start
	return false
}

// exactZero marks, in bit 7 of each byte, the bytes of w that are zero, with
// no false marks.
func exactZero(w uint64) uint64 {
	const low7 = lsb * 0x7F
	return ^((w&low7 + low7) | w) & msb
}

// walk follows s[i:end] a byte at a time and reports whether the value closes
// there, in which case f.off is set to just past its closing bracket.
func (f *frame) walk(s string, i, end, start int) bool {
	for ; i < end; i++ {
		c := s[i]
		switch {
		case f.esc:
			f.esc = false
		case f.inStr:
			if c == '\\' {
				f.esc = true
			} else if c == '"' {
				f.inStr = false
			}
		case c == '"':
			f.inStr = true
		case c == '{' || c == '[':
			f.depth++
		case c == '}' || c == ']':
			if f.depth--; f.depth <= 0 {
				f.off = i + 1 - start
				return true
			}
		}
	}
	return false
}

// quoteOrBackslash returns the index of the first '"' or '\' at or after i, or
// len(s).
func quoteOrBackslash(s string, i int) int {
	for i+8 <= len(s) {
		w := load64(s, i)
		q := w ^ (lsb * '"')
		b := w ^ (lsb * '\\')
		if m := ((q-lsb)&^q | (b-lsb)&^b) & msb; m != 0 {
			return i + bits.TrailingZeros64(m)>>3
		}
		i += 8
	}
	for i < len(s) && s[i] != '"' && s[i] != '\\' {
		i++
	}
	return i
}

// decodeAt decodes the value starting at data[start] into v and returns the
// index after it. It reports false for anything the decoder does not handle
// itself, in which case v may have been partly written.
//
// memoAt and memoEnd, if memoEnd is not zero, bound a member that was already
// found valid and is stepped over. shortAt, if not zero, is where a member to
// skip starts that the input ended in, and negative if decoding failed for a
// reason other than the input ending.
func decodeAt(data []byte, start int, v any, memoAt, memoEnd int) (end int, ok bool, shortAt int) {
	e := (*eface)(unsafe.Pointer(&v))
	root := lookup(e.typ, v)
	if root == nil || e.data == nil {
		return 0, false, 0
	}
	d := decoder{s: unsafe.String(unsafe.SliceData(data), len(data)), memoAt: memoAt, memoEnd: memoEnd}
	end, err := d.value(root, e.data, start)
	d.release()
	if err != nil && err != errShort {
		// Not a matter of more input.
		return end, false, -1
	}
	return end, err == nil, d.shortAt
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
	const minRead = 1024
	want, exact := minRead, false
	switch r := dec.r.(type) {
	case *bytes.Reader:
		want, exact = r.Len(), true
	case *strings.Reader:
		want, exact = r.Len(), true
	case *bytes.Buffer:
		want, exact = r.Len(), true
	}
	// expected is how long values of this type have been, with some slack.
	expected, usual := 0, 0
	if dec.hint != nil {
		if usual = int(dec.hint.Load()); usual > 0 {
			expected = usual + usual/8 + 64
		}
	}
	if exact {
		// An in-memory reader says how much is left: take exactly that, or
		// make a one-byte read to see its end of input.
		want = max(want, 1)
		dec.reserve(len(dec.buf) + want)
	} else if cap(dec.buf) <= len(dec.tail) {
		// The first buffer is sized from what values of this type took
		// before, so that a typical body arrives in one read and a small
		// one does not pay for a large buffer.
		size := minRead
		if expected > 0 {
			size = min(max(expected, 512), 1<<16)
		}
		dec.reserve(size)
	} else if cap(dec.buf)-len(dec.buf) < minRead {
		dec.reserve(2*cap(dec.buf) + 4*minRead)
	}
	room := cap(dec.buf) - len(dec.buf)
	if lacks := usual + 64 - len(dec.buf); !exact && usual >= 4*minRead && lacks > 0 {
		// Ask a long value's reader for what the value still lacks rather
		// than for all the room there is: a reader that prepares as much
		// as it is asked for then does not prepare too much.
		room = min(room, max(lacks, minRead))
	}
	n, err := dec.r.Read(dec.buf[len(dec.buf) : len(dec.buf)+room])
	// A first read that fills the buffer suggests the first value is longer
	// than that; Decode then waits for it to close before decoding it.
	dec.crowded = dec.scanned == 0 && len(dec.buf) == 0 && !exact && n == room
	dec.buf = dec.buf[:len(dec.buf)+n]
	dec.rerr = err
}

// inputs holds read buffers between decoders. A Decoder has no Close, so its
// buffer goes back whenever a Decode leaves nothing unread in it.
var inputs sync.Pool

// maxPooled is the largest buffer kept for reuse.
const maxPooled = 16 << 20

// reserve makes the buffer at least size bytes long in capacity, keeping its
// contents.
func (dec *Decoder) reserve(size int) {
	if cap(dec.buf) >= size {
		return
	}
	var grown []byte
	held, _ := inputs.Get().(*[]byte)
	if held != nil && cap(*held) >= size {
		grown = (*held)[:len(dec.buf)]
	} else {
		grown = make([]byte, len(dec.buf), size)
	}
	copy(grown, dec.buf)
	dec.recycle()
	dec.buf = grown
	if held != nil {
		// Kept to hand the buffer back in.
		dec.box = held
	}
}

// recycle gives the buffer up for reuse. Nothing decoded points into it:
// strings and byte slices are copied out as they are decoded.
func (dec *Decoder) recycle() {
	if c := cap(dec.buf); c > len(dec.tail) && c <= maxPooled {
		box := dec.box
		if box == nil {
			box = new([]byte)
		}
		*box, dec.box = dec.buf[:0], nil
		inputs.Put(box)
	}
	dec.buf = nil
}

// drained is called when a value has been decoded: a buffer with next to
// nothing left to read in it is given up. The few bytes that may remain,
// usually the newline after the value, move into the Decoder itself.
func (dec *Decoder) drained() {
	rest := len(dec.buf) - dec.scanp
	if dec.scanp == 0 || rest > len(dec.tail) || cap(dec.buf) <= len(dec.tail) {
		return
	}
	copy(dec.tail[:], dec.buf[dec.scanp:])
	dec.scanned += int64(dec.scanp)
	dec.scanp = 0
	dec.recycle()
	dec.buf = dec.tail[:rest]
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
	laidOut := enc.prefix != "" || enc.indent != ""
	e := encoder{html: enc.html}
	if laidOut {
		e.layout(enc.prefix, enc.indent)
	}
	b, ok := e.iface((*held)[:0], v)
	e.release(ok)
	defer func() {
		if cap(b) <= 16<<20 {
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
		if laidOut {
			std.SetIndent(enc.prefix, enc.indent)
		}
		if err := std.Encode(v); err != nil {
			return err
		}
		b = append(b[:0], out.Bytes()...)
	}
	if _, err := enc.w.Write(b); err != nil {
		enc.err = err
	}
	return enc.err
}
