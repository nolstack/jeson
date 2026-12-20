package benchmark

import (
	"bytes"
	"fmt"
	"github.com/nolstack/jeson"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/goccy/go-json"
)

// Generated: every remaining *_GoJson benchmark of this suite with jeson in
// place of go-json.

func Benchmark_EncodeBigData_Jeson(b *testing.B) {
	b.ReportAllocs()
	if codeJSON == nil {
		b.StopTimer()
		codeInit()
		b.StartTimer()
	}
	b.RunParallel(func(pb *testing.PB) {
		enc := jeson.NewEncoder(io.Discard)
		for pb.Next() {
			if err := enc.Encode(&codeStruct); err != nil {
				b.Fatal("Encode:", err)
			}
		}
	})
	b.SetBytes(int64(len(codeJSON)))
}

func Benchmark_MarshalBigData_Jeson(b *testing.B) {
	b.ReportAllocs()
	if codeJSON == nil {
		b.StopTimer()
		codeInit()
		b.StartTimer()
	}

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := jeson.Marshal(&codeStruct); err != nil {
				b.Fatal("Marshal:", err)
			}
		}
	})
	b.SetBytes(int64(len(codeJSON)))
}

func Benchmark_MarshalBytes_Jeson(b *testing.B) {
	b.ReportAllocs()
	// 32 fits within encodeState.scratch.
	b.Run("32", benchMarshalBytes(32, jeson.Marshal))
	// 256 doesn't fit in encodeState.scratch, but is small enough to
	// allocate and avoid the slower base64.NewEncoder.
	b.Run("256", benchMarshalBytes(256, jeson.Marshal))
	// 4096 is large enough that we want to avoid allocating for it.
	b.Run("4096", benchMarshalBytes(4096, jeson.Marshal))
}

func Benchmark_EncodeRawMessageDocument_Jeson(b *testing.B) {
	b.ReportAllocs()
	b.SetBytes(int64(len(rawMessageDocument)))
	m := struct {
		A int
		B jeson.RawMessage
	}{B: rawMessageDocument}
	for i := 0; i < b.N; i++ {
		if _, err := jeson.Marshal(&m); err != nil {
			b.Fatal("Marshal:", err)
		}
	}
}

func Benchmark_EncodeRawMessage_Jeson(b *testing.B) {
	b.ReportAllocs()

	m := struct {
		A int
		B jeson.RawMessage
	}{}
	b.RunParallel(func(pb *testing.PB) {
		enc := jeson.NewEncoder(io.Discard)
		for pb.Next() {
			if err := enc.Encode(&m); err != nil {
				b.Fatal("Encode:", err)
			}
		}
	})
}

func Benchmark_MarshalString_Jeson(b *testing.B) {
	b.ReportAllocs()
	j := struct {
		Bar string `json:"bar,string"`
	}{
		Bar: `foobar`,
	}
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := jeson.Marshal(&j); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func Benchmark_Compact_Jeson(b *testing.B) {
	b.ReportAllocs()
	if codeJSON == nil {
		b.StopTimer()
		codeInit()
		b.StartTimer()
	}
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		if err := jeson.Compact(&buf, codeJSON); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark_Indent_Jeson(b *testing.B) {
	b.ReportAllocs()
	if codeJSON == nil {
		b.StopTimer()
		codeInit()
		b.StartTimer()
	}
	for i := 0; i < b.N; i++ {
		var buf bytes.Buffer
		if err := jeson.Indent(&buf, codeJSON, "-", " "); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark_EncodeLinkedList_Jeson(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jeson.Marshal(linkedList); err != nil {
			b.Fatal("Marshal:", err)
		}
	}
}

func Benchmark_EncodeLinkedListNextFirst_Jeson(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := jeson.Marshal(linkedListNextFirst); err != nil {
			b.Fatal("Marshal:", err)
		}
	}
}

func Benchmark_Decode_GitHubREST_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]*GitHubIssue](b, githubRESTIssues, jeson.Unmarshal)
}

func Benchmark_Decode_GitHubGraphQL_Unmarshal_Jeson(b *testing.B) {
	benchDecode[GitHubGraphQLIssues](b, githubGraphQLIssues, jeson.Unmarshal)
}

func Benchmark_Decode_InterfacePointer_Unmarshal_Jeson(b *testing.B) {
	data := ifaceDocument(`{"id":1,"name":"item"}`)
	v := newIfacePointerPayload()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := jeson.Unmarshal(data, v); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark_Decode_InterfaceUnmarshaler_Unmarshal_Jeson(b *testing.B) {
	data := ifaceDocument(`[1,2,3]`)
	v := newIfaceUnmarshalerPayload()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := jeson.Unmarshal(data, v); err != nil {
			b.Fatal(err)
		}
	}
}

func Benchmark_Decode_ShortKeys_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]ShortKeys](b, shortKeysFixture, jeson.Unmarshal)
}

func Benchmark_Decode_MediumKeys_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]MediumKeys](b, mediumKeysFixture, jeson.Unmarshal)
}

func Benchmark_Decode_LongKeys_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]LongKeys](b, longKeysFixture, jeson.Unmarshal)
}

func Benchmark_Decode_NonASCIIKeys_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]NonASCIIKeys](b, nonASCIIKeysFixture, jeson.Unmarshal)
}

func Benchmark_Decode_UnknownNonASCIIKeys_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]ShortKeys](b, nonASCIIKeysFixture, jeson.Unmarshal)
}

func Benchmark_Decode_SmallStruct_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamSmallPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_MediumStruct_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamMediumPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_Twitter_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamTwitterPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_Code_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamCodePayload, newJesonStreamDecoder)
}

func Benchmark_Decode_CodeAny_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamCodeAnyPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_Records_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamRecordsPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_NDJSON_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamNDJSONPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_SkipRecords_ChunkedStream_Jeson(b *testing.B) {
	benchStream(b, streamSkipPayload, newJesonStreamDecoder)
}

func Benchmark_Decode_CodeAny_Unmarshal_Jeson(b *testing.B) {
	benchDecode[any](b, streamCodeJSON(), jeson.Unmarshal)
}

func Benchmark_Decode_Code_Unmarshal_Jeson(b *testing.B) {
	benchDecode[codeResponse](b, streamCodeJSON(), jeson.Unmarshal)
}

func Benchmark_Decode_Times_Unmarshal_Jeson(b *testing.B) {
	benchDecode[[]time.Time](b, timesDocument, jeson.Unmarshal)
}

func Benchmark_Encode_SortedMap_Jeson(b *testing.B) {
	benchMap(b, mapSorted, mapLibrary{sorted: true, htmlEscape: true, marshal: jeson.Marshal})
}

func Benchmark_Encode_SortedMapIndent_Jeson(b *testing.B) {
	benchMap(b, mapIndent, mapLibrary{sorted: true, indent: true, htmlEscape: true, marshal: func(v any) ([]byte, error) {
		return jeson.MarshalIndent(v, "", "  ")
	}})
}

func Benchmark_Decode_OpenAIChatCompletion_Unmarshal_Jeson(b *testing.B) {
	benchDecode[ChatCompletionResponse](b, openAIChatResponseJSON, jeson.Unmarshal)
}

func Benchmark_Decode_OpenAIChatCompletionStream_Unmarshal_Jeson(b *testing.B) {
	benchDecodeStream[ChatCompletionStreamResponse](b, openAIChatStream, jeson.Unmarshal)
}

func Benchmark_Encode_OpenAIChatCompletionRequest_Jeson(b *testing.B) {
	benchEncode(b, openAIChatRequest, jeson.Marshal)
}

func Benchmark_Decode_OpenAIResponse_Unmarshal_Jeson(b *testing.B) {
	benchDecode[Response](b, openAIResponsesResponseJSON, jeson.Unmarshal)
}

func Benchmark_Decode_OpenAIResponseStream_Unmarshal_Jeson(b *testing.B) {
	benchDecodeStream[ResponseStreamEvent](b, openAIResponsesStream, jeson.Unmarshal)
}

func Benchmark_Encode_OpenAIResponseRequest_Jeson(b *testing.B) {
	benchEncode(b, openAIResponsesRequest, jeson.Marshal)
}

func Benchmark_Decode_AnthropicMessage_Unmarshal_Jeson(b *testing.B) {
	benchDecode[MessagesResponse](b, anthropicResponseJSON, jeson.Unmarshal)
}

func Benchmark_Decode_AnthropicMessageStream_Unmarshal_Jeson(b *testing.B) {
	benchDecodeStream[MessageStreamEvent](b, anthropicStream, jeson.Unmarshal)
}

func Benchmark_Encode_AnthropicMessageRequest_Jeson(b *testing.B) {
	benchEncode(b, anthropicRequest, jeson.Marshal)
}

func Benchmark_Decode_SlowReader_Jeson(b *testing.B) {
	var expected LargePayload
	if err := json.Unmarshal(LargeFixture, &expected); err != nil {
		b.Fatal(err)
	}
	for _, chunkSize := range []int{16384, 4096, 1024, 256, 64} {
		b.Run(fmt.Sprintf("chunksize %v", chunkSize), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				index = 0
				var got LargePayload
				if err := jeson.NewDecoder(slowReader{chunkSize: chunkSize}).Decode(&got); err != nil {
					b.Fatal(err)
				}
				if !reflect.DeepEqual(expected, got) {
					b.Fatalf("failed to decode. expected:[%+v] but got:[%+v]", expected, got)
				}
			}
		})
	}
}

func Benchmark_Decode_TwitterBinding_Unmarshal_Jeson(b *testing.B) {
	benchDecode[TwitterStruct](b, []byte(TwitterJson), jeson.Unmarshal)
}

func Benchmark_Decode_TwitterGeneric_Unmarshal_Jeson(b *testing.B) {
	benchDecode[any](b, []byte(TwitterJson), jeson.Unmarshal)
}

func Benchmark_TwitterGeneric_Jeson(b *testing.B) {
	benchTwitter(b, func() ([]byte, error) { return jeson.Marshal(twitterGeneric) })
}

func Benchmark_TwitterBinding_Jeson(b *testing.B) {
	benchTwitter(b, func() ([]byte, error) { return jeson.Marshal(&twitterBinding) })
}

func Benchmark_TwitterParallelGeneric_Jeson(b *testing.B) {
	benchTwitterParallel(b, func() ([]byte, error) { return jeson.Marshal(twitterGeneric) })
}

func Benchmark_TwitterParallelBinding_Jeson(b *testing.B) {
	benchTwitterParallel(b, func() ([]byte, error) { return jeson.Marshal(&twitterBinding) })
}

func newJesonStreamDecoder(r io.Reader) streamDecoder { return jeson.NewDecoder(r) }
