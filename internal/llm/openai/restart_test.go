package openai

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SomnaiseResearch/terra/internal/llm"
)

// A connection that drops after part of the answer streamed is asked again,
// and the consumer is told to discard the partial text.
func TestStreamRestartsAfterDroppedConnection(t *testing.T) {
	var calls int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"content":"partial "}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		if n == 1 {
			// Drop the connection mid-stream.
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("no hijacker")
			}
			conn, _, _ := hj.Hijack()
			conn.Close()
			return
		}
		fmt.Fprint(w, `data: {"choices":[{"index":0,"delta":{"content":"answer"},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	})}
	go srv.Serve(ln)
	defer srv.Close()

	p := New(Options{ID: "test", BaseURL: "http://" + ln.Addr().String(), APIKey: "k"})
	var restarts int
	var text strings.Builder
	resp, err := p.Stream(context.Background(), &llm.Request{Model: "m", Messages: []llm.Message{llm.UserText("hi")}}, func(ev llm.Event) {
		switch ev.Kind {
		case llm.EventRetry:
			if ev.Restart {
				restarts++
				text.Reset()
			}
		case llm.EventTextDelta:
			text.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatalf("stream failed instead of restarting: %v", err)
	}
	if restarts != 1 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("restarts=%d calls=%d", restarts, calls)
	}
	if got := resp.Message.Text(); got != "partial answer" {
		t.Fatalf("final message %q", got)
	}
	if text.String() != "partial answer" {
		t.Fatalf("streamed after restart %q", text.String())
	}
}
