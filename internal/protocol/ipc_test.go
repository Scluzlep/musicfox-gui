package protocol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamEventsLargeSnapshotOver5MiB(t *testing.T) {
	tracks := make([]Track, 0, 20000)
	for i := 0; i < 20000; i++ {
		tracks = append(tracks, Track{
			ID:     int64(i + 1),
			Name:   fmt.Sprintf("Track Name Number %05d With Extra Padding For Large Queue Payload", i+1),
			Artist: "Artist Name Example",
			Album:  "Album Title Example",
			PicURL: "https://p1.music.126.net/example/cover.jpg?param=300y300",
		})
	}
	snap := PlayerSnapshot{
		Playing:  true,
		QueueVer: 42,
		Queue:    tracks,
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 4*1024*1024 {
		t.Fatalf("expected >4MiB test payload, got %d bytes", len(raw))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(TokenHeader) != "test-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	client := NewClient(addr, "test-token")

	var got PlayerSnapshot
	err = client.StreamEvents(context.Background(), func(s PlayerSnapshot) {
		got = s
	})
	if !errors.Is(err, io.EOF) {
		t.Fatalf("StreamEvents err = %v, want io.EOF after server closed cleanly", err)
	}
	if !got.Playing || got.QueueVer != 42 || len(got.Queue) != len(tracks) {
		t.Fatalf("decoded snapshot mismatch: playing=%v ver=%d len=%d", got.Playing, got.QueueVer, len(got.Queue))
	}
}

func TestStreamEventsWatchdogIdleTimeout(t *testing.T) {
	releaseHandler := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": ping\n\n")
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-releaseHandler:
		}
	}))
	defer srv.Close()
	defer close(releaseHandler)

	addr := strings.TrimPrefix(srv.URL, "http://")
	client := NewClient(addr, "test-token")
	client.streamIdleTimeout = 80 * time.Millisecond

	err := client.StreamEvents(context.Background(), func(PlayerSnapshot) {})
	if err == nil || !strings.Contains(err.Error(), "idle timeout") {
		t.Fatalf("expected idle timeout error, got %v", err)
	}
}

func TestClientRejectsNonLoopbackAddr(t *testing.T) {
	c := NewClient("192.168.1.25:9999", "tok")
	if err := c.Ping(context.Background()); err == nil {
		t.Fatal("expected non-loopback Client.Ping to fail")
	}
}
