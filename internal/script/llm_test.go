package script_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/narratoai/narrato-go/internal/script"
)

func TestChatCompletionsParsesContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"[{\"_id\":1,\"OST\":0,\"narration\":\"hi\",\"timestamp\":\"00:00:00,000-00:00:02,000\"}]"}}]}`))
	}))
	defer srv.Close()
	client := script.NewLLM(srv.URL, "key", "model")
	items, err := client.GenerateScript(context.Background(), script.GenerateInput{
		SubtitleText:  "测试字幕",
		WordCount:     100,
		OriginalRatio: 30,
	})
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %#v", err, items)
	}
}

func TestChatCompletionsParsesMarkdownJSONFence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		payload, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]string{
					"content": "```json\n[{\"_id\":2,\"OST\":1,\"narration\":\"原片\",\"timestamp\":\"00:00:05,000-00:00:08,000\"}]\n```",
				}},
			},
		})
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	client := script.NewLLM(srv.URL, "key", "model")
	items, err := client.GenerateScript(context.Background(), script.GenerateInput{
		SubtitleText:  "字幕",
		WordCount:     50,
		OriginalRatio: 20,
	})
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %#v", err, items)
	}
	if items[0].ID != 2 || items[0].OST != 1 {
		t.Fatalf("%#v", items[0])
	}
}

func TestOnRequestSentBeforeStreamText(t *testing.T) {
	releaseBody := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(releaseBody) }) }
	t.Cleanup(release)

	var mu sync.Mutex
	var events []string
	record := func(name string) {
		mu.Lock()
		events = append(events, name)
		mu.Unlock()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-releaseBody:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"[{\\\"_id\\\":1,\\\"OST\\\":0,\\\"narration\\\":\\\"hi\\\",\\\"timestamp\\\":\\\"00:00:00,000-00:00:02,000\\\"}]\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	go func() {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			sent := len(events) > 0 && events[0] == "sent"
			mu.Unlock()
			if sent {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		release()
	}()

	client := script.NewLLM(srv.URL, "key", "model")
	items, err := client.GenerateScript(context.Background(), script.GenerateInput{
		SubtitleText:  "字幕",
		WordCount:     10,
		OriginalRatio: 0,
		OnRequestSent: func() { record("sent") },
		OnDelta: func(s string) {
			if s != "" {
				record("delta")
			}
		},
	})
	if err != nil || len(items) != 1 || items[0].Narration != "hi" {
		t.Fatalf("%v %#v", err, items)
	}
	mu.Lock()
	defer mu.Unlock()
	sentAt, deltaAt := -1, -1
	for i, ev := range events {
		if ev == "sent" && sentAt < 0 {
			sentAt = i
		}
		if ev == "delta" && deltaAt < 0 {
			deltaAt = i
		}
	}
	if sentAt < 0 || deltaAt < 0 || sentAt > deltaAt {
		t.Fatalf("events = %v", events)
	}
}

func TestOnRequestSentNotCalledWhenDialFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	called := false
	client := script.NewLLM("http://"+addr, "key", "model")
	client.FirstWait = 200 * time.Millisecond
	_, err = client.GenerateScript(context.Background(), script.GenerateInput{
		SubtitleText:  "字幕",
		WordCount:     10,
		OriginalRatio: 0,
		OnRequestSent: func() { called = true },
	})
	if err == nil {
		t.Fatal("expected dial error")
	}
	if called {
		t.Fatal("OnRequestSent ran although the request was not written")
	}
}
