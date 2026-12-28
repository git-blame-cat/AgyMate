package dock

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPIBackendGeminiKeyInHeaderNotURLAndErrorSanitized(t *testing.T) {
	isolateBackendEnv(t)

	const secretKey = "AIzaSySecretTestKeyForHeaderCheck12345"
	var gotHeaderKey string
	var gotRawQuery string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaderKey = r.Header.Get("x-goog-api-key")
		gotRawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{
					"content": map[string]any{
						"role":  "model",
						"parts": []map[string]any{{"text": "ok"}},
					},
				},
			},
		})
	}))
	defer srv.Close()

	t.Setenv("GEMINI_API_KEY", secretKey)
	t.Setenv("AGYMATE_GEMINI_API_BASE", srv.URL)

	eng := NewEngine(EngineConfig{StateDir: t.TempDir()})
	res := NewAPIBackend().Run(context.Background(), eng, RunOptions{
		Dir:       t.TempDir(),
		BriefText: "验证请求头传递 API Key",
	})
	if res.ExitCode != ExitOK || res.Status != "done" {
		t.Fatalf("expected done, got %+v", res)
	}
	if gotHeaderKey != secretKey {
		t.Fatalf("expected x-goog-api-key=%q, got %q", secretKey, gotHeaderKey)
	}
	if strings.Contains(gotRawQuery, "key=") || strings.Contains(gotRawQuery, secretKey) {
		t.Fatalf("URL query must not contain key= or secret key, got %q", gotRawQuery)
	}

	// Network failure test: closed server must never leak plaintext key into TaskState.Error or returned error.
	deadSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	t.Setenv("AGYMATE_GEMINI_API_BASE", deadURL)
	failRes := NewAPIBackend().Run(context.Background(), eng, RunOptions{
		Dir:       t.TempDir(),
		BriefText: "验证网络失败不泄露明文 key",
	})
	if failRes.ExitCode == ExitOK {
		t.Fatalf("expected failure against closed server, got %+v", failRes)
	}
	if strings.Contains(failRes.Error, secretKey) || strings.Contains(failRes.Error, "key=") {
		t.Fatalf("error message leaked secret key: %q", failRes.Error)
	}

	// Direct doJSONPost redaction test when endpoint or error contains sensitive query/header values.
	b := NewAPIBackend()
	_, postErr := b.doJSONPost(
		context.Background(),
		deadURL+"/v1beta/models/gemini-2.5-pro:generateContent?key="+secretKey+"&foo=bar",
		map[string]string{"x-goog-api-key": secretKey},
		map[string]any{"hello": "world"},
	)
	if postErr == nil {
		t.Fatalf("expected network error from doJSONPost against closed server")
	}
	if strings.Contains(postErr.Error(), secretKey) {
		t.Fatalf("doJSONPost error leaked secret key: %q", postErr.Error())
	}
	if !strings.Contains(postErr.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in sanitized error, got %q", postErr.Error())
	}
}
