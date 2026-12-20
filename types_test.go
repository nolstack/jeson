package jeson_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"
)

type base struct {
	ID   int `json:"id"`
	Name string
}

type inner struct {
	Name  string
	Extra string `json:"extra"`
}

type hidden struct {
	Hidden string
	Shown  int `json:"shown"`
}

type myInt int

type myStr string

// embedAmbiguous: Name exists in both base and inner at one depth, so neither
// is visible; Extra sits behind an embedded pointer.
type embedAmbiguous struct {
	base
	*inner
	hidden
	Own string
}

type embedShadow struct {
	base
	Name string `json:"Name"`
}

type embedTagged struct {
	Base base `json:"base"`
	myInt
	MyStr myStr
}

type wrapA struct{ base }
type wrapB struct{ base }

type embedTwice struct {
	wrapA
	wrapB
	Tail string
}

type embedFixed struct {
	*hidden
	Free int
}

type maps struct {
	Any    map[string]any
	Str    map[string]string
	Int    map[string]int
	ByInt  map[int]string
	ByU8   map[uint8]bool
	ByText map[textKey]int
	Ptr    map[string]*edge
	Slices map[myStr][]int
}

type textKey struct{ a, b string }

func (k *textKey) UnmarshalText(b []byte) error {
	a, rest, ok := strings.Cut(string(b), ":")
	if !ok {
		return errors.New("textKey: missing colon")
	}
	k.a, k.b = a, rest
	return nil
}

type containers struct {
	B  []byte
	A  [3]int
	AA [2][]string
	Z  [0]int
	V  any
	L  []any
}

type upper struct{ v string }

func (u *upper) UnmarshalJSON(b []byte) error {
	if string(b) == `"fail"` {
		return errors.New("upper: fail")
	}
	u.v = strings.ToUpper(string(b))
	return nil
}

type counting map[string]int

func (c counting) UnmarshalJSON(b []byte) error {
	if c != nil {
		c["bytes"] += len(b)
	}
	return nil
}

type custom struct {
	U    upper
	PU   *upper
	C    counting
	T    time.Time
	PT   *time.Time
	IP   net.IP
	Big  big.Int
	Raw  json.RawMessage
	PRaw *json.RawMessage
	Num  json.Number
	Us   []upper
}

type quoted struct {
	Int int     `json:",string"`
	U8  uint8   `json:"u8,string"`
	F   float64 `json:",string"`
	B   bool    `json:",string"`
	S   string  `json:",string"`
	P   *int    `json:",string"`
	L   []int   `json:",string"` //nolint:staticcheck // ignored by encoding/json, tested on purpose
}

type odd struct {
	E error
	S fmt.Stringer
	C chan int
	F func()
	X complex128
}

type folds struct {
	Key   string
	S     string
	Naive string `json:"naïve"`
	Dup   string `json:"dup"`
	DUP   string `json:"DUP"`
}

func init() {
	seven := 7
	targets = append(targets, []struct {
		name string
		new  func() any
	}{
		{"embedAmbiguous", func() any { return new(embedAmbiguous) }},
		{"embedShadow", func() any { return new(embedShadow) }},
		{"embedTagged", func() any { return new(embedTagged) }},
		{"embedTwice", func() any { return new(embedTwice) }},
		{"embedFixed", func() any { return new(embedFixed) }},
		{"maps", func() any { return new(maps) }},
		{"mapAny", func() any { return new(map[string]any) }},
		{"mapStr", func() any { return new(map[string]string) }},
		{"mapInt", func() any { return new(map[int]int) }},
		{"containers", func() any { return new(containers) }},
		{"any", func() any { return new(any) }},
		{"anys", func() any { return new([]any) }},
		{"bytes", func() any { return new([]byte) }},
		{"custom", func() any { return new(custom) }},
		{"time", func() any { return new(time.Time) }},
		{"raw", func() any { return new(json.RawMessage) }},
		{"number", func() any { return new(json.Number) }},
		{"quoted", func() any { return new(quoted) }},
		{"odd", func() any { return new(odd) }},
		{"folds", func() any { return new(folds) }},

		// Targets that already hold data.
		{"edgeFilled", func() any {
			p := seven
			return &edge{S: "old", I: 5, P: &p, L: []string{"x", "y", "z"}, N: &edge{S: "inner", L: []string{"keep"}}}
		}},
		{"edgesFilled", func() any {
			s := make([]edge, 4, 8)
			s[0], s[1] = edge{S: "stale", I: 9}, edge{S: "stale2", L: []string{"q"}}
			s[2], s[3] = edge{S: "beyond", F: 2}, edge{S: "beyond2", N: &edge{S: "n"}}
			s = s[:2]
			return &s
		}},
		{"mapsFilled", func() any {
			return &maps{
				Any: map[string]any{"a": "old", "keep": 1.0},
				Str: map[string]string{"a": "old", "keep": "k"},
				Ptr: map[string]*edge{"k": {S: "old", I: 3}},
			}
		}},
		{"containersFilled", func() any {
			return &containers{B: []byte("old"), A: [3]int{9, 9, 9}, AA: [2][]string{{"o"}, {"p"}}, V: "old", L: []any{1.0}}
		}},
		{"anyHoldingPtr", func() any {
			var v any = &edge{S: "held", I: 1}
			return &v
		}},
		{"anyHoldingValue", func() any {
			var v any = edge{S: "held"}
			return &v
		}},
		{"customFilled", func() any {
			raw := json.RawMessage(`"old"`)
			return &custom{C: counting{}, PU: &upper{v: "OLD"}, Raw: raw, PRaw: &raw, Num: "1"}
		}},
		{"embedFilled", func() any {
			return &embedAmbiguous{inner: &inner{Extra: "old"}, Own: "old"}
		}},
	}...)

	inputs = append(inputs,
		`{"id":1,"Name":"n","extra":"e","shown":2,"Hidden":"h","Own":"o","Tail":"t","Free":3}`,
		`{"ID":5,"NAME":"x","EXTRA":"y","SHOWN":1,"own":"z"}`,
		`{"extra":null,"id":2}`,
		`{"Hidden":"needs alloc"}`,
		`{"base":{"id":3,"Name":"b"},"myInt":5,"MyStr":"s"}`,
		`{"base":null,"myInt":null}`,

		`{"Any":{"a":1,"b":"two","c":[1,2,{"d":null}],"e":{"f":true},"g":1.5e3,"h":null},"Str":{"a":"x","b":"y","a":"z","n":null}}`,
		`{"Int":{"a":1,"b":-2},"ByInt":{"1":"one","-2":"neg","300":"big","+4":"plus"},"ByU8":{"0":true,"255":false}}`,
		`{"ByU8":{"256":true}}`,
		`{"ByInt":{"x":"bad"}}`,
		`{"ByInt":{"1.0":"bad"}}`,
		`{"ByText":{"a:b":1,"c:d:e":2}}`,
		`{"ByText":{"nocolon":1}}`,
		`{"Ptr":{"k":{"s":"v"},"k2":null,"k":{"i":4}},"Slices":{"a":[1,2],"b":[],"c":null}}`,
		`{"Any":null,"Str":null,"Int":null,"Ptr":null}`,
		`{"Any":{},"Str":{},"Int":{}}`,
		`{"Any":[1]}`,
		`{"Str":{"a":1}}`,
		`{"a":1,"b":"two","c":[1,2,{"d":null}],"e":{"f":true},"g":1.5e3,"h":null,"":0,"\u0061\n":"esc","a":"again"}`,
		`{"a":"x","b":"y"}`,
		`{"1":2,"-3":4}`,
		`{"k":`+"\"bad \xff key\""+`,"`+"bad \xff"+`":1}`,

		`[1,"a",null,true,false,{"k":[]},-0,1e2,123456789012345678901234567890,0.1,[[[]]]]`,
		`[1e400]`,
		`{"a":{"b":{"c":{"d":[{"e":1}]}}}}`,
		`"str"`,
		`"aGVsbG8="`,
		`"aGk"`,
		`"a\/Gk="`,

		`{"B":"aGVsbG8=","A":[1,2,3,4],"AA":[["x"],null,["drop"]],"Z":[1],"V":{"n":1},"L":[1,"x"]}`,
		`{"B":"!!!"}`,
		`{"B":[104,105],"A":[1]}`,
		`{"B":[256]}`,
		`{"B":"","A":[],"AA":[],"L":[]}`,
		`{"B":null,"A":null,"AA":null,"V":null,"L":null}`,
		`{"A":[1,"x",3]}`,
		`{"A":{"0":1}}`,
		`{"V":"s","L":null}`,
		`{"V":{"s":"into held","i":2}}`,

		`{"U":"x","PU":{"k":1},"C":[1,2,3],"T":"2026-12-17T10:00:00Z","PT":"2026-12-17T10:00:00+07:00","IP":"10.0.0.1","Big":12345678901234567890123,"Raw":{"a": [1, 2]},"PRaw":[1],"Num":12.50,"Us":[1,"a",null]}`,
		`{"U":null,"PU":null,"C":null,"T":null,"PT":null,"IP":null,"Big":null,"Raw":null,"PRaw":null,"Num":null,"Us":null}`,
		`{"U":"fail"}`,
		`{"Us":["ok","fail"]}`,
		`{"T":"not a time"}`,
		`{"T":5}`,
		`{"IP":"2001:db8::1"}`,
		`{"IP":5}`,
		`{"IP":"not an ip"}`,
		`{"Big":"12"}`,
		`{"Big":1.5}`,
		`{"Num":"12"}`,
		`{"Num":"-1.5e+3"}`,
		`{"Num":"abc"}`,
		`{"Num":""}`,
		`{"Num":true}`,
		`{"Num":01}`,
		`{"Raw": "spaced"  ,"PRaw":  null }`,
		`"2026-01-02T03:04:05.123456789Z"`,
		`12.50`,
		`-0.0e0`,

		`{"Int":"12","u8":"255","F":"1.5","B":"true","S":"\"q\"","P":"7","L":[1,2]}`,
		`{"Int":12}`,
		`{"Int":"abc"}`,
		`{"Int":" 12"}`,
		`{"Int":"12 "}`,
		`{"Int":""}`,
		`{"Int":"null"}`,
		`{"Int":"1.0"}`,
		`{"u8":"256"}`,
		`{"F":"1e2","B":"false"}`,
		`{"F":"\"1\""}`,
		`{"B":"null"}`,
		`{"B":"TRUE"}`,
		`{"S":"plain"}`,
		`{"S":"\"esc \\n \\u00e9\""}`,
		`{"S":"\"\""}`,
		`{"S":"null"}`,
		`{"P":"null"}`,
		`{"P":null,"S":null,"Int":null,"B":null}`,
		`{"P":"x"}`,

		`{"E":null,"S":null,"C":null,"F":null,"X":null}`,
		`{"E":"x"}`,
		`{"C":1}`,
		`{"X":1}`,

		`{"\u212aey":"kelvin","ſ":"long s","NAÏVE":"upper","dup":"lower","DUP":"upper","Dup":"mixed"}`,
		`{"KEY":"k","s":"s","naïve":"exact","dUP":"fold"}`,
		`{"k\u0065y":"escaped key","\u004bEY":"again"}`,
		`{"u":18446744073709551616}`,
		`{"u":18446744073709551615,"i":-9223372036854775808}`,
		`{"u":00}`,
	)
}
