// Command hmg-ask sends one prompt to the gateway and traces it from the
// moment it's sent until the last byte of the answer arrives (issue #8):
//
//	HMG_API_KEY=hmg_... hmg-ask "What does a circuit breaker do?"
//
// It starts the trace on this machine, times each step of the request
// (DNS, connecting, TLS, sending, waiting for the first byte, receiving)
// as spans, and passes the trace on to the gateway in a traceparent
// header, so the gateway's own spans (key check, routing, the model call,
// streaming) join the same trace. Its spans go over OTLP to a collector on
// this machine (scripts/ask-collector), which sends them to X-Ray; the
// gateway's collector always keeps traces from hmg-ask.
//
// The answer streams to stdout; timings, the route and the trace ID go to
// stderr, with a link to the request in Grafana's request explorer.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const userAgent = "hmg-ask/1"

func main() {
	model := flag.String("model", "hmg-auto", "gateway model: hmg-auto, hmg-home or hmg-bedrock")
	maxTokens := flag.Int("max-tokens", 200, "longest answer, in tokens")
	flag.Parse()
	prompt := strings.Join(flag.Args(), " ")
	key := os.Getenv("HMG_API_KEY")
	base := os.Getenv("HMG_BASE_URL")
	if base == "" {
		base = "https://api.hmg.studioelif.dev/v1"
	}
	if prompt == "" || key == "" {
		fmt.Fprintln(os.Stderr, `usage: HMG_API_KEY=hmg_... hmg-ask [-model hmg-auto] "prompt"`)
		os.Exit(2)
	}
	if err := run(context.Background(), base, key, *model, *maxTokens, prompt); err != nil {
		fmt.Fprintln(os.Stderr, "hmg-ask:", err)
		os.Exit(1)
	}
}

// times are the moments httptrace reports for one request.
type times struct {
	dnsStart, dnsDone, connStart, connDone, tlsStart, tlsDone, wrote, firstByte, firstToken, last time.Time
}

func run(ctx context.Context, base, key, model string, maxTokens int, prompt string) error {
	// Exports to OTEL_EXPORTER_OTLP_ENDPOINT, or http://localhost:4318.
	exp, err := otlptracehttp.New(ctx, otlptracehttp.WithInsecure())
	if err != nil {
		return err
	}
	res, _ := resource.New(ctx, resource.WithAttributes(attribute.String("service.name", "hmg-ask")))
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tp.Shutdown(sctx); err != nil {
			fmt.Fprintln(os.Stderr, "hmg-ask: could not send the trace (is scripts/ask-collector running?):", err)
		}
	}()
	tracer := tp.Tracer("hmg-ask")

	sent := time.Now()
	ctx, root := tracer.Start(ctx, "ask "+model, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithTimestamp(sent), trace.WithAttributes(
			attribute.String("gen_ai.request.model", model),
			attribute.Int("hmg.ask.prompt_chars", len(prompt))))

	var t times
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSStart:             func(httptrace.DNSStartInfo) { t.dnsStart = time.Now() },
		DNSDone:              func(httptrace.DNSDoneInfo) { t.dnsDone = time.Now() },
		ConnectStart:         func(string, string) { t.connStart = time.Now() },
		ConnectDone:          func(string, string, error) { t.connDone = time.Now() },
		TLSHandshakeStart:    func() { t.tlsStart = time.Now() },
		TLSHandshakeDone:     func(tls.ConnectionState, error) { t.tlsDone = time.Now() },
		WroteRequest:         func(httptrace.WroteRequestInfo) { t.wrote = time.Now() },
		GotFirstResponseByte: func() { t.firstByte = time.Now() },
	})

	body, _ := json.Marshal(map[string]any{
		"model": model, "stream": true, "max_tokens": maxTokens,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(req.Header))

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		root.End()
		return err
	}
	defer resp.Body.Close()

	// Server-sent events: print each piece of text as it arrives.
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line, ok := strings.CutPrefix(sc.Text(), "data: ")
		if !ok || line == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct{ Content string } `json:"delta"`
			} `json:"choices"`
			Error *struct{ Message string } `json:"error"`
		}
		if json.Unmarshal([]byte(line), &chunk) != nil {
			continue
		}
		if chunk.Error != nil {
			fmt.Fprintln(os.Stderr, "\n[error]", chunk.Error.Message)
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				if t.firstToken.IsZero() {
					t.firstToken = time.Now()
				}
				fmt.Print(c.Delta.Content)
			}
		}
	}
	t.last = time.Now()
	fmt.Println()
	if err := sc.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "[the answer stopped early]", err)
		root.SetAttributes(attribute.String("error.message", err.Error()))
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error struct{ Message string } }
		_ = json.Unmarshal([]byte(sc.Text()), &e)
		fmt.Fprintf(os.Stderr, "[%s] %s\n", resp.Status, e.Error.Message)
	}

	// The steps, as spans with the times they really had.
	child := func(name string, start, end time.Time) {
		if start.IsZero() || end.IsZero() {
			return
		}
		_, s := tracer.Start(ctx, name, trace.WithTimestamp(start))
		s.End(trace.WithTimestamp(end))
	}
	child("dns lookup", t.dnsStart, t.dnsDone)
	child("connect", t.connStart, t.connDone)
	child("tls handshake", t.tlsStart, t.tlsDone)
	// Sending starts once the connection is ready (after TLS, or at once
	// on a reused connection), so the steps don't overlap.
	sendStart := sent
	for _, ready := range []time.Time{t.dnsDone, t.connDone, t.tlsDone} {
		if ready.After(sendStart) {
			sendStart = ready
		}
	}
	child("send request", sendStart, t.wrote)
	child("wait for first byte", t.wrote, t.firstByte)
	child("receive answer", t.firstByte, t.last)
	root.SetAttributes(
		attribute.Int("http.response.status_code", resp.StatusCode),
		attribute.String("hmg.route.reason", resp.Header.Get("X-HMG-Route")),
		attribute.String("hmg.backend", resp.Header.Get("X-HMG-Backend")))
	root.End(trace.WithTimestamp(t.last))

	tid := root.SpanContext().TraceID().String()
	ms := func(a, b time.Time) string {
		if a.IsZero() || b.IsZero() {
			return "-"
		}
		return fmt.Sprintf("%d ms", b.Sub(a).Milliseconds())
	}
	fmt.Fprintf(os.Stderr, "\n%s  %s  backend=%s route=%s\n", resp.Status, model,
		resp.Header.Get("X-HMG-Backend"), resp.Header.Get("X-HMG-Route"))
	fmt.Fprintf(os.Stderr, "dns %s · connect %s · tls %s · first byte %s · first word %s · total %s\n",
		ms(t.dnsStart, t.dnsDone), ms(t.connStart, t.connDone), ms(t.tlsStart, t.tlsDone),
		ms(sent, t.firstByte), ms(sent, t.firstToken), ms(sent, t.last))
	fmt.Fprintf(os.Stderr, "trace %s\nhttps://grafana.hmg.studioelif.dev/d/hmg-explorer?var-trace=%s&var-xray=1-%s-%s\n",
		tid, tid, tid[:8], tid[8:])
	return nil
}
