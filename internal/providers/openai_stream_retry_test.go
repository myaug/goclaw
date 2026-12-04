package providers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// TestChatStream_RetriesWhenConnectionDropsBeforeOutput verifies a mid-stream
// connection failure that produced no output is retried transparently.
func TestChatStream_RetriesWhenConnectionDropsBeforeOutput(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if calls.Add(1) == 1 {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close() // abrupt close mid-stream, no output sent
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(server.Close)

	p := newTestOpenAIProvider(server.URL)
	p.retryConfig = RetryConfig{Attempts: 2, MinDelay: time.Millisecond, MaxDelay: time.Millisecond}

	resp, err := p.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "x"}}}, func(StreamChunk) {})
	if err != nil {
		t.Fatalf("ChatStream() error: %v", err)
	}
	if resp.Content != "hi" || calls.Load() != 2 {
		t.Fatalf("content=%q calls=%d, want hi/2", resp.Content, calls.Load())
	}
}

// TestChatStream_NoRetryAfterOutputEmitted verifies a stream that already
// emitted content is not replayed (would duplicate streamed text).
func TestChatStream_NoRetryAfterOutputEmitted(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
		w.(http.Flusher).Flush()
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
	t.Cleanup(server.Close)

	p := newTestOpenAIProvider(server.URL)
	p.retryConfig = RetryConfig{Attempts: 3, MinDelay: time.Millisecond, MaxDelay: time.Millisecond}

	_, err := p.ChatStream(context.Background(), ChatRequest{Messages: []Message{{Role: "user", Content: "x"}}}, func(StreamChunk) {})
	if err == nil {
		t.Fatal("expected error")
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1 (no replay after output)", calls.Load())
	}
}
