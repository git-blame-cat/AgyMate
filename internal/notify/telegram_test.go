package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestFormatNotificationsChineseAndUTF8SafeTruncation(t *testing.T) {
	longErr := strings.Repeat("模型返回异常中文提示信息", 30)
	stopMsg := FormatSessionStop("main", "构建并测试后端", "AgyMate", "Gemini 4 Carbon", "EXCEEDED_MAX_STEPS", longErr, 125, true)
	if !utf8.ValidString(stopMsg) {
		t.Fatal("FormatSessionStop produced invalid UTF-8 after truncation")
	}
	for _, want := range []string{"任务异常中断", "2 分 05 秒", "达到最大执行步数上限"} {
		if !strings.Contains(stopMsg, want) {
			t.Fatalf("expected stopMsg to contain %q, got:\n%s", want, stopMsg)
		}
	}

	waitMsg := FormatWaitingAlert("p1", "", "demo", 75)
	if !strings.Contains(waitMsg, "未命名会话") || !strings.Contains(waitMsg, "1 分 15 秒") {
		t.Fatalf("unexpected waitMsg:\n%s", waitMsg)
	}

	quotaMsg := FormatLowQuotaAlert("dev@example.com", "Gemini · 5小时限额", "5h", 9.5, "2030-01-01T00:00:00Z")
	if !strings.Contains(quotaMsg, "配额低水位预警") || !strings.Contains(quotaMsg, "Gemini · 5小时限额") {
		t.Fatalf("unexpected quotaMsg:\n%s", quotaMsg)
	}

	refillEN := FormatQuotaRefillAlert("dev@example.com", "Claude / GPT", "weekly", 100, "2030-01-08T00:00:00Z", "en")
	if !strings.Contains(refillEN, "Quota Refilled") || !strings.Contains(refillEN, "100%") || !strings.Contains(refillEN, "Weekly") {
		t.Fatalf("unexpected refillEN:\n%s", refillEN)
	}
	refillZH := FormatQuotaRefillAlert("dev@example.com", "Claude / GPT", "weekly", 100, "2030-01-08T00:00:00Z", "zh")
	if !strings.Contains(refillZH, "配额已恢复可用") || !strings.Contains(refillZH, "100%") || !strings.Contains(refillZH, "周配额") {
		t.Fatalf("unexpected refillZH:\n%s", refillZH)
	}
}

func TestSendHTMLRedactsBotTokenInErrors(t *testing.T) {
	cli := NewClient()
	cli.baseURL = "http://127.0.0.1:1"
	cli.retryBackoff = 5 * time.Millisecond
	secret := "123456789:ABCDEFGH_super_secret_token"
	err := cli.SendHTML(context.Background(), secret, "42", "<b>test</b>")
	if err == nil {
		t.Fatal("expected transport error against unreachable port")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("SendHTML leaked botToken in error: %s", err.Error())
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("expected [REDACTED] placeholder in error: %s", err.Error())
	}
}

func TestSendHTMLRetriesOn5xxAndRespectsContext(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporary unavailable"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer ts.Close()

	cli := NewClient()
	cli.baseURL = ts.URL
	cli.retryBackoff = 10 * time.Millisecond
	if err := cli.SendHTML(context.Background(), "tok", "42", "<b>retry</b>"); err != nil {
		t.Fatalf("expected retry to succeed on 2nd attempt, got %v", err)
	}
	if got := attempts.Load(); got != 2 {
		t.Fatalf("expected 2 attempts, got %d", got)
	}

	// 4xx must not be retried.
	var badReqAttempts atomic.Int32
	ts400 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		badReqAttempts.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("bad request"))
	}))
	defer ts400.Close()
	cli.baseURL = ts400.URL
	if err := cli.SendHTML(context.Background(), "tok", "42", "<b>bad</b>"); err == nil {
		t.Fatal("expected 400 error")
	}
	if got := badReqAttempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt on 400, got %d", got)
	}

	// Canceled context during backoff aborts retry immediately.
	var cancelAttempts atomic.Int32
	ts503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		cancelAttempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer ts503.Close()
	cli.baseURL = ts503.URL
	cli.retryBackoff = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := cli.SendHTML(ctx, "tok", "42", "<b>cancel</b>"); err == nil {
		t.Fatal("expected error when context cancels during retry backoff")
	}
	if got := cancelAttempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt when ctx canceled during backoff, got %d", got)
	}
}
