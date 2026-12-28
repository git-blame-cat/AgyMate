package mcpproto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
)

var errLineTooLong = errors.New("JSON-RPC message exceeds maximum line size")

// Handler processes a parsed JSON-RPC 2.0 request and returns (response, hasResponse).
type Handler interface {
	HandleRequest(ctx context.Context, req Request) (Response, bool)
}

// HandlerFunc adapts a function to the Handler interface.
type HandlerFunc func(ctx context.Context, req Request) (Response, bool)

// HandleRequest calls f(ctx, req).
func (f HandlerFunc) HandleRequest(ctx context.Context, req Request) (Response, bool) {
	return f(ctx, req)
}

// DefaultAsyncPolicy runs all tools/call requests with an ID asynchronously so
// long-running tool invocations never block ping or notifications/cancelled.
func DefaultAsyncPolicy(req Request) bool {
	return req.Method == "tools/call" && HasID(req.ID)
}

// SyncOnly disables asynchronous request dispatch when strict sequential ordering is required.
func SyncOnly(Request) bool {
	return false
}

// StreamServer serves bounded NDJSON JSON-RPC 2.0 traffic over arbitrary streams.
type StreamServer struct {
	Handler        Handler
	MaxLineBytes   int
	ShouldRunAsync func(req Request) bool
}

// ServeStdio serves JSON-RPC 2.0 over os.Stdin and os.Stdout.
func (s *StreamServer) ServeStdio(ctx context.Context) error {
	return s.ServeStream(ctx, os.Stdin, os.Stdout)
}

// ServeStream reads newline-delimited JSON-RPC 2.0 requests from r and writes responses to w.
func (s *StreamServer) ServeStream(ctx context.Context, r io.Reader, w io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	maxBytes := s.MaxLineBytes
	if maxBytes <= 0 {
		maxBytes = MaxLineBytes
	}
	asyncFn := s.ShouldRunAsync
	if asyncFn == nil {
		asyncFn = DefaultAsyncPolicy
	}

	reader := bufio.NewReaderSize(r, 64*1024)
	var writeMu sync.Mutex
	var inflightMu sync.Mutex
	inflight := make(map[string]context.CancelFunc)
	var wg sync.WaitGroup
	defer wg.Wait()

	writeResp := func(resp Response) error {
		raw, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := w.Write(raw); err != nil {
			return err
		}
		_, err = w.Write([]byte("\n"))
		return err
	}

	readBoundedLine := func() ([]byte, error) {
		var buf []byte
		for {
			frag, isPrefix, err := reader.ReadLine()
			if len(buf)+len(frag) > maxBytes {
				for isPrefix && err == nil {
					_, isPrefix, err = reader.ReadLine()
				}
				return nil, errLineTooLong
			}
			buf = append(buf, frag...)
			if !isPrefix || err != nil {
				return buf, err
			}
		}
	}

	for {
		if ctx.Err() != nil {
			return nil
		}
		line, err := readBoundedLine()
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 && bytes.HasPrefix(trimmed, []byte("{")) {
			var req Request
			if jerr := json.Unmarshal(trimmed, &req); jerr != nil {
				_ = writeResp(ErrorResponse(nil, -32700, "parse error: "+jerr.Error()))
			} else if req.Method == "notifications/cancelled" {
				var p struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				if json.Unmarshal(req.Params, &p) == nil {
					if key := normalizeIDKey(p.RequestID); key != "" {
						inflightMu.Lock()
						cancel := inflight[key]
						inflightMu.Unlock()
						if cancel != nil {
							cancel()
						}
					}
				}
			} else if asyncFn(req) {
				reqCopy := req
				idKey := normalizeIDKey(reqCopy.ID)
				callCtx, callCancel := context.WithCancel(ctx)
				if idKey != "" {
					inflightMu.Lock()
					inflight[idKey] = callCancel
					inflightMu.Unlock()
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() {
						callCancel()
						if idKey != "" {
							inflightMu.Lock()
							delete(inflight, idKey)
							inflightMu.Unlock()
						}
					}()
					if s.Handler == nil {
						return
					}
					if resp, ok := s.Handler.HandleRequest(callCtx, reqCopy); ok {
						_ = writeResp(resp)
					}
				}()
			} else if s.Handler != nil {
				if resp, ok := s.Handler.HandleRequest(ctx, req); ok {
					if werr := writeResp(resp); werr != nil {
						return werr
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			if errors.Is(err, errLineTooLong) {
				_ = writeResp(ErrorResponse(nil, -32700, "parse error: "+err.Error()))
				continue
			}
			return err
		}
	}
}

func normalizeIDKey(id json.RawMessage) string {
	trimmed := bytes.TrimSpace(id)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	return string(trimmed)
}
