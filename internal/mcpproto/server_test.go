package mcpproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStreamServerMaxLineBytesProtection(t *testing.T) {
	srv := &StreamServer{
		Handler: HandlerFunc(func(ctx context.Context, req Request) (Response, bool) {
			if req.Method == "ping" {
				return SuccessResponse(req.ID, map[string]any{}), HasID(req.ID)
			}
			return ErrorResponse(req.ID, -32601, "method not found"), HasID(req.ID)
		}),
	}

	// Build a single line exceeding the 4 MiB default limit, followed by a valid ping.
	oversizedPayload := strings.Repeat("a", MaxLineBytes+1024)
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"blob":"` + oversizedPayload + `"}}` + "\n" +
		"Content-Length: 42\r\n" +
		"\n" +
		`{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n"

	var out bytes.Buffer
	if err := srv.ServeStream(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeStream failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses (oversized error + ping), got %d:\n%s", len(lines), out.String())
	}

	var errResp Response
	if err := json.Unmarshal([]byte(lines[0]), &errResp); err != nil {
		t.Fatalf("unmarshal error response: %v", err)
	}
	if errResp.Error == nil || errResp.Error.Code != -32700 {
		t.Fatalf("expected -32700 parse error for oversized line, got %+v", errResp)
	}

	var pingResp Response
	if err := json.Unmarshal([]byte(lines[1]), &pingResp); err != nil {
		t.Fatalf("unmarshal ping response: %v", err)
	}
	if pingResp.Error != nil || string(pingResp.ID) != "2" {
		t.Fatalf("expected valid ping response id=2 after oversized line, got %+v", pingResp)
	}
}

func TestStreamServerAsyncToolCallDoesNotBlockPingAndSupportsCancel(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{})

	srv := &StreamServer{
		Handler: HandlerFunc(func(ctx context.Context, req Request) (Response, bool) {
			switch req.Method {
			case "ping":
				return SuccessResponse(req.ID, map[string]any{"pong": true}), true
			case "tools/call":
				close(started)
				<-ctx.Done()
				close(cancelled)
				return SuccessResponse(req.ID, ToolErr("cancelled")), true
			default:
				return ErrorResponse(req.ID, -32601, "unknown"), HasID(req.ID)
			}
		}),
	}

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- srv.ServeStream(context.Background(), inR, outW)
		_ = outW.Close()
	}()

	reader := bufio.NewReader(outR)
	readResp := func() Response {
		t.Helper()
		line, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read response: %v", err)
		}
		var resp Response
		if err := json.Unmarshal(line, &resp); err != nil {
			t.Fatalf("unmarshal response %q: %v", string(line), err)
		}
		return resp
	}

	// 1. Start a blocking tools/call (id=10).
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"slow"}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow tools/call to start")
	}

	// 2. Send ping (id=11) while tools/call is blocked; ping must return immediately.
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","id":11,"method":"ping"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	pingCh := make(chan Response, 1)
	go func() {
		pingCh <- readResp()
	}()
	select {
	case resp := <-pingCh:
		if string(resp.ID) != "11" || resp.Error != nil {
			t.Fatalf("unexpected ping response: %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ping was blocked by in-flight tools/call")
	}

	// 3. Send notifications/cancelled for requestId=10; slow tool must cancel promptly.
	if _, err := io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":10}}`+"\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight tools/call was not cancelled by notifications/cancelled")
	}

	// 4. Read the cancelled tool response and close input stream cleanly.
	cancelResp := readResp()
	if string(cancelResp.ID) != "10" {
		t.Fatalf("expected cancelled tool response id=10, got %+v", cancelResp)
	}
	_ = inW.Close()

	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("ServeStream returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeStream did not exit after EOF")
	}
}

func TestStreamServerConcurrentWriteSafety(t *testing.T) {
	const totalCalls = 32
	var startGate sync.WaitGroup
	startGate.Add(1)

	srv := &StreamServer{
		Handler: HandlerFunc(func(ctx context.Context, req Request) (Response, bool) {
			if req.Method == "tools/call" {
				startGate.Wait()
				return SuccessResponse(req.ID, ToolOK("ok-"+string(req.ID))), true
			}
			return Response{}, false
		}),
	}

	var in bytes.Buffer
	for i := 1; i <= totalCalls; i++ {
		fmt.Fprintf(&in, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"concurrent"}}`+"\n", i)
	}

	var out bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- srv.ServeStream(context.Background(), &in, &out)
	}()

	// Release all goroutines together to stress writeMu concurrency under -race.
	time.Sleep(20 * time.Millisecond)
	startGate.Done()

	if err := <-done; err != nil {
		t.Fatalf("ServeStream failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != totalCalls {
		t.Fatalf("expected %d responses, got %d", totalCalls, len(lines))
	}
	seen := make(map[string]bool, totalCalls)
	for _, line := range lines {
		var resp Response
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("corrupted concurrent JSON line %q: %v", line, err)
		}
		seen[string(resp.ID)] = true
	}
	if len(seen) != totalCalls {
		t.Fatalf("expected %d distinct response IDs, got %d", totalCalls, len(seen))
	}
}
