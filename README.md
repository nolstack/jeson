<div align="center">

<img src="assets/banner.svg" alt="jeson" width="440">

**The fastest `encoding/json`-compatible JSON library for Go.**

Swap one import. ~3× faster, half the allocations,<br>
byte-identical output, zero dependencies.

[![Go Reference](https://pkg.go.dev/badge/github.com/nolstack/jeson.svg)](https://pkg.go.dev/github.com/nolstack/jeson)
[![test](https://github.com/nolstack/jeson/actions/workflows/test.yml/badge.svg)](https://github.com/nolstack/jeson/actions/workflows/test.yml)
[![coverage](https://img.shields.io/endpoint?url=https://raw.githubusercontent.com/nolstack/jeson/badges/coverage.json)](https://github.com/nolstack/jeson/actions/workflows/test.yml)
[![Go](https://img.shields.io/badge/go-1.23%2B-00ADD8?logo=go&logoColor=white)](go.mod)
[![dependencies](https://img.shields.io/badge/dependencies-0-brightgreen)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

</div>

```diff
- import "encoding/json"
+ import json "github.com/nolstack/jeson"
```

That is the whole migration.

<div align="center">
<table>
<tr>
<td align="center" width="180"><h3>2.9×</h3><sub>faster than<br>encoding/json</sub></td>
<td align="center" width="180"><h3>2.2×</h3><sub>faster than<br>encoding/json/v2</sub></td>
<td align="center" width="180"><h3>2.3×</h3><sub>faster than<br>sonic (std mode)</sub></td>
</tr>
<tr>
<td align="center" width="180"><h3>1.24×</h3><sub>faster than<br>goccy/go-json</sub></td>
<td align="center" width="180"><h3>2×</h3><sub>fewer allocations<br>than encoding/json</sub></td>
<td align="center" width="180"><h3>0</h3><sub>dependencies,<br>assembly or cgo</sub></td>
</tr>
</table>
</div>

<sub>Geometric means over the 36 cases of <a href="https://github.com/go-json-experiment/jsonbench">jsonbench</a>, the benchmark of the <code>encoding/json/v2</code> effort. Apple M1 Max, Go 1.27.1. <a href="#benchmarks">All numbers and every loss below.</a></sub>

---

## Why jeson

- 🚀 **Faster than the field.** In 731 head-to-head cases across two independent suites, jeson wins every jsonbench case against `encoding/json/v2`, segmentio, sonnet and sonic in std mode, does not lose one to `encoding/json` or goccy/go-json there, and wins every case of goccy/go-json's own suite against `encoding/json`, jsoniter and sonic in std mode.
- 🪶 **Fewer allocations.** About half the allocations of `encoding/json`, a third fewer than goccy/go-json, a seventh of sonic's in std mode. Decoding a large struct takes 18 allocations where goccy needs 134 and `encoding/json` 99.
- 🎯 **Same output, byte for byte.** Same escaping, float formatting, map key order, struct tag rules and errors (`*json.SyntaxError`, `*json.UnmarshalTypeError`, ...). Every test compares jeson with `encoding/json`, on Go 1.23 and the current release.
- 🧩 **The real `encoding/json` types.** `Marshaler`, `Unmarshaler`, `RawMessage`, `Number` and the error types *are* the standard library's types, not copies. Your `MarshalJSON` methods and `errors.As` checks keep working.
- 🛡️ **Pure, boring Go.** No `require` lines in `go.mod`, no assembly, no `go:linkname`, no code generation, no cgo. It builds wherever Go builds and survives Go upgrades. Race detector, pointer checks and fuzzing against the standard library run in CI.

## Install

```sh
go get github.com/nolstack/jeson
```

Requires Go 1.23 or later.

## Usage

The API is `encoding/json`'s:

```go
import json "github.com/nolstack/jeson"

type User struct {
    ID    int64     `json:"id"`
    Name  string    `json:"name"`
    Tags  []string  `json:"tags,omitempty"`
    Since time.Time `json:"since"`
}

data, err := json.Marshal(User{ID: 1, Name: "Ada"})

var u User
err = json.Unmarshal(data, &u)

err = json.NewDecoder(r.Body).Decode(&u)
err = json.NewEncoder(w).Encode(u)
```

Available: `Marshal`, `MarshalIndent`, `Unmarshal`, `Valid`, `Compact`, `Indent`, `HTMLEscape`, `NewDecoder`, `NewEncoder`, and every method of `Decoder` and `Encoder`.

## Benchmarks

Two suites, neither written by jeson. jeson was added as one more participant, using each suite's own benchmark bodies and payloads.

In every table, a number is how many times better jeson is than that library: **above 1.0×, jeson wins**. A case within ±3% is a tie.

### jsonbench

[go-json-experiment/jsonbench](https://github.com/go-json-experiment/jsonbench) is the benchmark of the `encoding/json/v2` effort: six real-world datasets (GeoJSON, a ticket catalog, medical records, Twitter, a Go source tree, multilingual text), each encoded and decoded as Go structs, as `any` and as raw values.

**Speed**

| vs | wins | ties | losses | geomean |
|---|:-:|:-:|:-:|:-:|
| `encoding/json` | **35** | 1 | 0 | **2.88×** |
| `encoding/json/v2` | **36** | 0 | 0 | **2.21×** |
| segmentio/encoding | **36** | 0 | 0 | **2.86×** |
| sugawarayuuta/sonnet | **36** | 0 | 0 | **1.95×** |
| bytedance/sonic (`ConfigStd`) | **36** | 0 | 0 | **2.26×** |
| goccy/go-json | **35** | 1 | 0 | **1.24×** |
| json-iterator/go | 30 | 0 | 6 | 1.48× |
| bytedance/sonic (default) | 24 | 0 | 12 | 1.40× |

**Memory**: allocations per operation, and bytes allocated per operation.

| vs | fewer allocs | same | more | allocs | bytes |
|---|:-:|:-:|:-:|:-:|:-:|
| `encoding/json` | **21** | 15 | 0 | **2.05×** | 1.02× |
| `encoding/json/v2` | **27** | 9 | 0 | **2.57×** | 1.00× |
| segmentio/encoding | **15** | 21 | 0 | **1.93×** | **1.37×** |
| sugawarayuuta/sonnet | **36** | 0 | 0 | **2.89×** | 0.96× |
| bytedance/sonic (`ConfigStd`) | **36** | 0 | 0 | **6.97×** | **2.32×** |
| goccy/go-json | **19** | 16 | 1 | **1.47×** | **1.10×** |
| json-iterator/go | **36** | 0 | 0 | **28.26×** | **1.53×** |
| bytedance/sonic (default) | **29** | 0 | 7 | **3.24×** | **1.96×** |

```mermaid
xychart-beta
    title "jsonbench: how many times faster jeson is (geometric mean)"
    x-axis ["encoding/json", "segmentio", "sonic std", "json/v2", "sonnet", "jsoniter", "sonic", "goccy"]
    y-axis "× faster" 0 --> 3
    bar [2.88, 2.86, 2.26, 2.21, 1.95, 1.48, 1.40, 1.24]
```

<details>
<summary><b>All 36 cases (speed)</b></summary>

| data / target / op | jeson | std | v2 | jsoniter | segmentio | goccy | sonic | sonic std | sonnet |
|---|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| CanadaGeometry / struct / Marshal | 515 µs | 1.60× | 1.59× | 1.41× | 1.35× | 1.05× | 1.99× | 2.19× | 1.44× |
| CanadaGeometry / struct / Unmarshal | 390 µs | 4.67× | 4.05× | 4.91× | 2.87× | 1.05× | 1.25× | 1.46× | 1.61× |
| CanadaGeometry / any / Marshal | 559 µs | 1.59× | 1.59× | 1.72× | 1.54× | 1.27× | 2.71× | 2.92× | 1.26× |
| CanadaGeometry / any / Unmarshal | 627 µs | 5.83× | 3.14× | 4.66× | 6.72× | 1.15× | 0.81× | 1.35× | 1.63× |
| CanadaGeometry / raw / Marshal | 237 µs | 1.49× | 1.55× | 0.07× | 3.00× | 1.08× | 1.13× | 1.99× | 2.19× |
| CanadaGeometry / raw / Unmarshal | 231 µs | 2.83× | 1.51× | 2.10× | 1.31× | 1.22× | 1.87× | 2.23× | 1.83× |
| CITMCatalog / struct / Marshal | 292 µs | 3.62× | 3.45× | 3.05× | 1.61× | 1.15× | 3.99× | 4.91× | 1.62× |
| CITMCatalog / struct / Unmarshal | 718 µs | 5.18× | 3.85× | 3.77× | 2.64× | 1.74× | 1.94× | 2.76× | 3.14× |
| CITMCatalog / any / Marshal | 1.19 ms | 2.02× | 1.65× | 2.54× | 3.48× | 1.47× | 3.79× | 4.03× | 1.43× |
| CITMCatalog / any / Unmarshal | 2.52 ms | 3.57× | 1.88× | 1.93× | 7.06× | 1.11× | 0.90× | 1.36× | 1.28× |
| CITMCatalog / raw / Marshal | 1.04 ms | 1.08× | 1.32× | 0.09× | 5.10× | 1.53× | 1.19× | 1.40× | 2.00× |
| CITMCatalog / raw / Unmarshal | 745 µs | 2.87× | 1.79× | 3.20× | 2.01× | 1.38× | 1.70× | 2.50× | 2.35× |
| SyntheaFHIR / struct / Marshal | 1.81 ms | 3.89× | 3.86× | 3.87× | 1.41× | 1.08× | 4.34× | 5.19× | 2.20× |
| SyntheaFHIR / struct / Unmarshal | 2.10 ms | 3.01× | 2.34× | 1.90× | 2.16× | 1.17× | 1.44× | 1.87× | 1.86× |
| SyntheaFHIR / any / Marshal | 2.18 ms | 1.76× | 1.40× | 2.37× | 3.15× | 1.20× | 3.30× | 3.72× | 1.24× |
| SyntheaFHIR / any / Unmarshal | 4.07 ms | 3.32× | 1.63× | 1.82× | 6.12× | 1.07× | 0.88× | 1.35× | 1.32× |
| SyntheaFHIR / raw / Marshal | 1.65 ms | 1.03× | 1.23× | 0.09× | 4.08× | 1.66× | 0.80× | 1.46× | 1.80× |
| SyntheaFHIR / raw / Unmarshal | 1.02 ms | 3.07× | 1.92× | 2.89× | 1.85× | 1.17× | 1.84× | 2.52× | 2.47× |
| TwitterStatus / struct / Marshal | 213 µs | 3.69× | 3.65× | 5.04× | 1.90× | 1.11× | 2.84× | 3.90× | 2.06× |
| TwitterStatus / struct / Unmarshal | 370 µs | 5.62× | 4.25× | 3.69× | 3.55× | 1.55× | 1.81× | 2.64× | 3.07× |
| TwitterStatus / any / Marshal | 835 µs | 1.95× | 1.21× | 1.60× | 2.11× | 1.17× | 1.99× | 2.73× | 1.55× |
| TwitterStatus / any / Unmarshal | 991 µs | 4.31× | 2.46× | 2.37× | 5.54× | 1.13× | 0.79× | 1.42× | 1.84× |
| TwitterStatus / raw / Marshal | 589 µs | 1.34× | 1.44× | 0.07× | 3.62× | 1.61× | 0.64× | 1.47× | 1.84× |
| TwitterStatus / raw / Unmarshal | 337 µs | 3.48× | 2.47× | 3.32× | 1.78× | 1.03× | 1.58× | 2.28× | 2.70× |
| GolangSource / struct / Marshal | 1.17 ms | 3.09× | 3.10× | 3.00× | 1.54× | 1.10× | 3.89× | 4.53× | 1.77× |
| GolangSource / struct / Unmarshal | 2.10 ms | 4.41× | 3.50× | 2.53× | 1.66× | 1.13× | 1.75× | 2.19× | 1.80× |
| GolangSource / any / Marshal | 3.30 ms | 2.27× | 1.76× | 2.30× | 3.71× | 1.33× | 4.13× | 4.52× | 1.78× |
| GolangSource / any / Unmarshal | 5.14 ms | 4.42× | 2.26× | 2.13× | 10.13× | 1.12× | 0.82× | 1.47× | 1.25× |
| GolangSource / raw / Marshal | 1.12 ms | 2.17× | 2.84× | 0.15× | 5.89× | 1.14× | 1.95× | 3.22× | 3.38× |
| GolangSource / raw / Unmarshal | 1.19 ms | 3.55× | 2.46× | 4.60× | 1.58× | 1.17× | 2.00× | 2.54× | 2.17× |
| StringUnicode / struct / Marshal | 14.1 µs | 1.91× | 1.96× | 1.95× | 1.99× | 1.36× | 0.40× | 1.81× | 2.17× |
| StringUnicode / struct / Unmarshal | 13.2 µs | 4.33× | 2.39× | 1.61× | 4.29× | 1.34× | 0.45× | 1.16× | 2.65× |
| StringUnicode / any / Marshal | 16.1 µs | 1.91× | 1.80× | 1.79× | 2.04× | 1.32× | 0.63× | 2.01× | 2.11× |
| StringUnicode / any / Unmarshal | 16.5 µs | 4.13× | 2.28× | 1.67× | 5.40× | 1.22× | 0.42× | 1.08× | 2.40× |
| StringUnicode / raw / Marshal | 22.4 µs | 2.23× | 1.36× | 0.07× | 2.47× | 1.44× | 0.18× | 2.15× | 1.50× |
| StringUnicode / raw / Unmarshal | 5.3 µs | 10.12× | 5.69× | 4.14× | 3.54× | 1.23× | 1.85× | 3.15× | 5.58× |

</details>

### goccy/go-json's own suite

The benchmark suite of [goccy/go-json](https://github.com/goccy/go-json/tree/master/benchmarks), its home turf: small, medium and large structs, maps, interfaces, streams, slow readers and LLM API payloads.

**Speed**

| vs | cases | wins | ties | losses | geomean |
|---|:-:|:-:|:-:|:-:|:-:|
| `encoding/json` | 96 | **96** | 0 | 0 | **3.72×** |
| bytedance/sonic (`ConfigStd`) | 87 | **87** | 0 | 0 | **3.76×** |
| bytedance/sonic (default) | 61 | **60** | 0 | 1 | **3.44×** |
| json-iterator/go | 24 | **24** | 0 | 0 | **2.96×** |
| segmentio/encoding | 20 | **19** | 0 | 1 | **2.01×** |
| goccy/go-json (v2 API) | 47 | **42** | 2 | 3 | **1.56×** |
| goccy/go-json | 108 | **92** | 9 | 7 | **1.22×** |

**Memory** (cases that report allocations)

| vs | cases | fewer allocs | same | more | allocs | bytes |
|---|:-:|:-:|:-:|:-:|:-:|:-:|
| `encoding/json` | 43 | **22** | 11 | 10 | **1.59×** | **1.35×** |
| bytedance/sonic (`ConfigStd`) | 37 | **37** | 0 | 0 | **2.95×** | **3.22×** |
| bytedance/sonic (default) | 42 | **36** | 0 | 6 | **1.83×** | **2.62×** |
| json-iterator/go | 21 | **18** | 3 | 0 | **2.96×** | **2.99×** |
| segmentio/encoding | 20 | **6** | 14 | 0 | **1.30×** | **1.51×** |
| goccy/go-json (v2 API) | 12 | **11** | 1 | 0 | **4.57×** | **1.11×** |
| goccy/go-json | 55 | **29** | 26 | 0 | **1.98×** | **1.26×** |

A sample, with time and allocations per operation:

| benchmark | jeson | `encoding/json` | goccy | sonic std | sonic | jsoniter |
|---|--:|--:|--:|--:|--:|--:|
| Decode SmallStruct | **180 ns**, 2 allocs | 5.65×, 1 | 1.11×, 5 | 3.85×, 8 | 3.27×, 4 | 3.22×, 13 |
| Decode MediumStruct | **1.24 µs**, 8 allocs | 5.28×, 7 | 0.96×, 9 | 3.26×, 15 | 2.62×, 13 | 3.60×, 82 |
| Decode LargeStruct | **13.9 µs**, 18 allocs | 8.41×, 99 | 1.19×, 134 | 4.65×, 133 | 3.82×, 71 | 5.66×, 1268 |
| Decode LargeStruct, stream | **14.6 µs**, 19 allocs | 10.42×, 112 | 2.07×, 139 | 4.66×, 134 | 3.90×, 72 | 5.64×, 1299 |
| Decode OpenAI chat completion | **1.64 µs**, 10 allocs | 5.00×, 8 | 1.04×, 16 | 1.95×, 21 | 1.22×, 12 | - |
| Encode SmallStruct | **118 ns**, 2 allocs | 3.67×, 2 | 1.01×, 2 | 5.46×, 3 | 4.28×, 3 | 3.27×, 3 |
| Encode LargeStruct | **7.61 µs**, 319 allocs | 2.78×, 319 | 1.05×, 319 | 4.32×, 320 | 4.09×, 320 | 2.18×, 320 |
| Encode `map[string]any` | **193 ns**, 1 alloc | 5.52×, 16 | 1.21×, 1 | 4.17×, 3 | 3.80×, 3 | 3.71×, 10 |

<sub>Encode allocations are mostly the benchmark's own: each iteration builds the value it encodes.</sub>

### A note on sonic

[sonic](https://github.com/bytedance/sonic) is fast partly because its **default** configuration does less work than `encoding/json`. It does not:

- check that strings are valid UTF-8,
- escape `<`, `>` and `&` for HTML,
- sort map keys,
- validate and compact the output of `MarshalJSON` and raw values,
- copy decoded strings (they point into your input buffer, so reusing that buffer changes them).

jeson does all of this, because it promises `encoding/json`'s output. To compare like with like, both suites also run sonic's `ConfigStd`, which turns that work back on. Against `ConfigStd`, jeson wins **all 123 cases**, by 2.26× and 3.76× on average, with a third to a seventh of the allocations.

Against sonic's default settings jeson still wins most cases, and loses where skipping the work matters most: multilingual text (sonic 1.6–5.6× faster), decoding into `any` (1.1–1.3×) and encoding raw values (1.25–1.6×).

### Where jeson does not win

Every case, not a selection:

- **goccy/go-json, own suite (7 of 108):** re-encoding an indented `json.RawMessage` document (0.89×; goccy uses NEON assembly there, jeson is pure Go), a stream of OpenAI Responses events (0.88×), the Twitter binding benchmark (0.94×), Anthropic message decoding (0.95–0.96×), MediumStruct decoding (0.96×) and a linked list (0.97×).
- **goccy/go-json v2 API (3 of 47):** decoding `time.Time` and types with their own `UnmarshalJSON`, and sorting maps of escaped strings (0.94–0.97×).
- **segmentio/encoding (1 of 20):** encoding a lone `int` (0.87×).
- **json-iterator (6 of 36):** encoding raw values (0.07–0.15×). jsoniter writes `json.RawMessage` as it is; `encoding/json` and jeson validate and compact it.
- **sonic default:** see above.
- **Memory.** jeson makes the fewest allocations, but not always the fewest bytes. Decoding GeoJSON, the Go source tree and multilingual text allocates 1.2–1.8× the bytes `encoding/json` or goccy/go-json do, since jeson sizes arrays for what it has seen and copies short strings into shared blocks (sonnet, which does neither, uses the fewest bytes overall). On goccy's suite, `encoding/json` makes fewer allocations in 10 decode cases. Since Go 1.27 it caches short strings across calls, which pays off when a benchmark decodes the same document over and over.
- **amd64:** every number here is from arm64. amd64 has not been measured yet, and sonic uses AVX2 assembly there.

<sub>Measured on 20 December 2026: Apple M1 Max, macOS, Go 1.27.1. goccy/go-json v0.12.0 (jsonbench) and master <code>476d0bb</code> (its own suite); sonic v1.16.0 and v1.15.4; jsoniter v1.1.12; segmentio v0.4.1 and v0.3.4. Medians of 3 runs (jsonbench) and 2 runs (goccy suite).</sub>

## How it is fast

No single trick. Many small ones, each checked against the standard library's output:

- **A compiled plan per type.** Each Go type is turned once into a tree of nodes that the encoder and decoder walk with a `switch`. No reflection on the hot path.
- **Shape replay.** For each struct type, the decoder remembers the exact bytes between values in the objects it has seen: comma, key, colon, whitespace. The next object with that layout matches each key with one or two word compares instead of a hash lookup. Objects that leave out optional keys still match.
- **Eight bytes at a time.** Strings are scanned, validated, escaped and copied a 64-bit word at a time (SWAR). Indentation is skipped a word at a time, chosen per document so that compact input pays nothing for it.
- **UTF-8 by automaton.** Validation runs a table-driven automaton with one load and one shift per byte and no branches: 1.5× faster than `unicode/utf8` on multilingual text.
- **Floats without `strconv`.** Parsing uses the Eisel–Lemire algorithm: one 128-bit multiply by a power of five, with an exact fallback for the rare undecided case. Formatting finds the shortest round-tripping decimal with exact 128-bit arithmetic. Both are checked against `strconv` on millions of values.
- **Integers eight digits at a time**, converted inside one register.
- **Allocation discipline.** Slices start at the length seen lately, maps at the size seen last time, output buffers at the size of the last output, without zeroing. Short values that repeat (states, codes, units) come from a small table with no allocation. Numbers decoded into `any` and short strings from large documents share backing arrays. `time.Time` is written straight into the output.

Learned sizes and shapes are only hints. They are bounded per type, and the output never depends on them.

## Compatibility

The goal is the same bytes and the same errors as `encoding/json`.

- **Checked against the standard library.** Every test runs the same input through jeson and `encoding/json` and compares. Fuzzers do the same for `Unmarshal`, `Marshal`, the stream decoder, `Compact`, `Indent` and `Valid`.
- **On every supported Go.** CI runs Go 1.23 and the current release on Linux and macOS. `encoding/json` changed small behaviors between those versions (invalid UTF-8, error offsets); jeson probes them once at startup and follows the standard library it was built with.
- **Errors come from the standard library.** When input is malformed or a value cannot be encoded, jeson hands the call to `encoding/json`, so you get exactly the error you would have got.

### Differences you may notice

1. **After an error, the destination is unspecified.** `encoding/json` validates all input before writing anything, so a syntax error leaves `v` untouched. jeson decodes in one pass, so `v` may be partly filled when `Unmarshal` or `Decode` returns an error. Don't use `v` after an error.
2. **Decoded strings can share memory.** In a large document, strings under 512 bytes (after the first 32) are copied into shared blocks of up to 8 KiB, and numbers decoded into `any` share blocks of up to 2 KiB. Keeping one such value alive keeps its block alive. If you keep a few strings from a huge document for a long time, `strings.Clone` them.
3. **`Marshal` may return spare capacity.** The bytes are identical; `cap` of the result can be larger than `len`.
4. **Some paths are correct but not accelerated.** `Decoder.Token`, `Decoder.More`, `UseNumber` and `DisallowUnknownFields` are served by `encoding/json`.

## Run the benchmarks yourself

jeson's own benchmarks against `encoding/json`, goccy/go-json and sonic live in a separate module, so the library itself stays dependency-free:

```sh
cd bench && go test -bench . -benchmem
```

For the suites above, clone [jsonbench](https://github.com/go-json-experiment/jsonbench) or [goccy/go-json](https://github.com/goccy/go-json/tree/master/benchmarks) and add jeson as a participant next to the existing ones.

## Tests

```sh
go test -race ./...
go test -gcflags=all=-d=checkptr ./...
go test -run '^$' -fuzz FuzzUnmarshal -fuzztime 60s .
```

## Origin of the code

jeson was written from scratch. No code was taken from other JSON libraries. Published algorithms (Eisel–Lemire for float parsing, shift-based automata for UTF-8) were implemented from their descriptions. Other libraries appear only as benchmark opponents in the separate `bench` module.

## License

[MIT](LICENSE) © nolstack
