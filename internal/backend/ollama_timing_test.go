package backend

import (
	"fmt"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/rscottlundgren/hybrid-model-gateway/internal/wide"
)

// The answer in ollamaAnswer took 2.9 s: 5 ms loading, 1.4 s reading 31
// prompt tokens, 1.4 s writing 9.
var wantTimings = map[string]string{
	"hmg.ollama.load_ms":                 "5",
	"hmg.ollama.prompt_ms":               "1400",
	"hmg.ollama.generation_ms":           "1400",
	"hmg.ollama.prompt_tokens_per_s":     "22.1",
	"hmg.ollama.generation_tokens_per_s": "6.4",
}

func TestOllamaTimingsOnEventAndSpan(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint("stream=", stream), func(t *testing.T) {
			body := ollamaAnswer
			if stream {
				body = streamLines([]string{"for i := range 10 {}"}, compact(ollamaAnswer))
			}
			o, _ := fakeOllama(t, 200, body)

			sr := tracetest.NewSpanRecorder()
			ctx, ev := wide.Start(t.Context())
			ctx, span := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr)).Tracer("t").Start(ctx, "chat")
			req := request(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
			var err error
			if stream {
				_, err = o.ChatStream(ctx, req, func(string) error { return nil })
			} else {
				_, err = o.Chat(ctx, req)
			}
			span.End()
			if err != nil {
				t.Fatal(err)
			}

			got := map[string]string{}
			for _, a := range ev.Attrs() {
				got[a.Key] = a.Value.String()
			}
			spanGot := map[string]string{}
			for _, a := range sr.Ended()[0].Attributes() {
				spanGot[string(a.Key)] = a.Value.String()
			}
			for k, v := range wantTimings {
				if got[k] != v || spanGot[k] != v {
					t.Errorf("%s: event %q, span %q; want %q", k, got[k], spanGot[k], v)
				}
			}
		})
	}
}
