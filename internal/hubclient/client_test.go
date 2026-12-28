package hubclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeBaseURL(t *testing.T) {
	const (
		schemeHTTP  = "http://"
		schemeHTTPS = "https://"
	)
	cases := []struct {
		in   string
		want string
	}{
		{"", schemeHTTP + "127.0.0.1:3778"},
		{"127.0.0.1:3778", schemeHTTP + "127.0.0.1:3778"},
		{"127.0.0.1:3778/", schemeHTTP + "127.0.0.1:3778"},
		{schemeHTTP + "127.0.0.1:4000/", schemeHTTP + "127.0.0.1:4000"},
		{schemeHTTPS + "localhost:8443/", schemeHTTPS + "localhost:8443"},
	}
	for _, tc := range cases {
		if got := NormalizeBaseURL(tc.in); got != tc.want {
			t.Errorf("NormalizeBaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClientGetAndPostWithToken(t *testing.T) {
	const wantToken = "secret-hub-token-v1"

	var gotGetToken, gotPostToken, gotContentType string
	var gotPostBody map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/ping":
			gotGetToken = r.Header.Get(HeaderToken)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"pong":"ok"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/echo":
			gotPostToken = r.Header.Get(HeaderToken)
			gotContentType = r.Header.Get("Content-Type")
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &gotPostBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"echoed":"` + gotPostBody["msg"] + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := NewWithOptions(Options{
		BaseURL:     srv.URL,
		TokenLoader: func() string { return wantToken },
	})

	if err := cli.Health(context.Background()); err != nil {
		t.Fatalf("Health failed: %v", err)
	}

	raw, err := cli.GetRaw(context.Background(), "/api/ping")
	if err != nil {
		t.Fatalf("GetRaw failed: %v", err)
	}
	if string(raw) != `{"pong":"ok"}` {
		t.Fatalf("GetRaw body = %q", string(raw))
	}
	if gotGetToken != wantToken {
		t.Fatalf("GET %s = %q, want %q", HeaderToken, gotGetToken, wantToken)
	}

	var out struct {
		Echoed string `json:"echoed"`
	}
	if err := cli.PostJSON(context.Background(), "/api/echo", map[string]string{"msg": "hello"}, &out); err != nil {
		t.Fatalf("PostJSON failed: %v", err)
	}
	if gotPostToken != wantToken {
		t.Fatalf("POST %s = %q, want %q", HeaderToken, gotPostToken, wantToken)
	}
	if gotContentType != "application/json" {
		t.Fatalf("POST Content-Type = %q, want application/json", gotContentType)
	}
	if out.Echoed != "hello" {
		t.Fatalf("PostJSON echoed = %q, want hello", out.Echoed)
	}
}

func TestClientAutoRefreshOn401(t *testing.T) {
	var mu sync.Mutex
	diskToken := "old-token"
	serverToken := "rotated-token"

	var attempts atomic.Int32
	var loaderCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		tok := r.Header.Get(HeaderToken)
		mu.Lock()
		expected := serverToken
		mu.Unlock()

		if tok != expected {
			// Simulate Hub having rotated the token on disk before the client retried.
			mu.Lock()
			diskToken = serverToken
			mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}

		// Verify POST body is preserved on retry.
		raw, _ := io.ReadAll(r.Body)
		var req map[string]string
		_ = json.Unmarshal(raw, &req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"attempt": n,
			"msg":     req["msg"],
		})
	}))
	defer srv.Close()

	cli := NewWithOptions(Options{
		BaseURL: srv.URL,
		TokenLoader: func() string {
			loaderCalls.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return diskToken
		},
	})

	var out struct {
		Attempt int32  `json:"attempt"`
		Msg     string `json:"msg"`
	}
	if err := cli.PostJSON(context.Background(), "/api/config", map[string]string{"msg": "keep-body"}, &out); err != nil {
		t.Fatalf("PostJSON with 401 rotation failed: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2 (initial 401 + 1 retry)", attempts.Load())
	}
	if loaderCalls.Load() != 2 {
		t.Fatalf("loaderCalls = %d, want 2", loaderCalls.Load())
	}
	if out.Msg != "keep-body" {
		t.Fatalf("retry body lost: got %q, want keep-body", out.Msg)
	}

	// Subsequent call should use cached rotated token without hitting loader again.
	if err := cli.PostJSON(context.Background(), "/api/config", map[string]string{"msg": "cached"}, &out); err != nil {
		t.Fatalf("subsequent PostJSON failed: %v", err)
	}
	if loaderCalls.Load() != 2 {
		t.Fatalf("expected cached token reuse, loaderCalls = %d, want 2", loaderCalls.Load())
	}
}

func TestClient401WithoutNewTokenDoesNotLoop(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"still unauthorized"}`))
	}))
	defer srv.Close()

	cli := NewWithOptions(Options{
		BaseURL:     srv.URL,
		TokenLoader: func() string { return "unchanged-token" },
	})

	err := cli.GetJSON(context.Background(), "/api/overview", nil)
	if err == nil {
		t.Fatal("expected error for persistent 401")
	}
	se, ok := IsStatusError(err)
	if !ok || se.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected StatusError 401, got %T: %v", err, err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1 (should not retry when token unchanged)", attempts.Load())
	}
}

func TestClientContextTimeout(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-block:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer func() {
		close(block)
		srv.Close()
	}()

	cli := NewWithOptions(Options{
		BaseURL:     srv.URL,
		TokenLoader: func() string { return "tok" },
	})

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()

	_, err := cli.GetRaw(ctx, "/api/slow")
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestClientErrorStatusCodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/bad":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid pool"}`))
		case "/api/boom":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal failure"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cli := NewWithOptions(Options{
		BaseURL:     srv.URL,
		TokenLoader: func() string { return "tok" },
	})

	err := cli.DoJSON(context.Background(), http.MethodGet, "/api/bad", nil, nil)
	se, ok := IsStatusError(err)
	if !ok || se.StatusCode != http.StatusBadRequest || !strings.Contains(se.Body, "invalid pool") {
		t.Fatalf("expected 400 StatusError with body, got %v", err)
	}

	_, err = cli.GetRaw(context.Background(), "/api/boom")
	se, ok = IsStatusError(err)
	if !ok || se.StatusCode != http.StatusInternalServerError || se.Body != "internal failure" {
		t.Fatalf("expected 500 StatusError, got %v", err)
	}
}
