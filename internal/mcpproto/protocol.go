package mcpproto

import (
	"bytes"
	"encoding/json"
)

const (
	// MaxLineBytes caps a single NDJSON JSON-RPC frame to prevent unbounded memory allocation.
	MaxLineBytes = 4 << 20 // 4 MiB

	// DefaultProtocolVersion is the default MCP protocol version echoed when a client omits one.
	DefaultProtocolVersion = "2024-11-05"
)

// Request represents a JSON-RPC 2.0 request or notification.
type Request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response represents a JSON-RPC 2.0 response.
type Response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError represents a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ContentItem represents a single content entry in an MCP tool result.
type ContentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ToolResult represents the standard MCP tools/call result payload.
type ToolResult struct {
	Content           []ContentItem  `json:"content"`
	StructuredContent map[string]any `json:"structuredContent,omitempty"`
	IsError           bool           `json:"isError,omitempty"`
}

// HasID reports whether id is a non-empty, non-null JSON-RPC request identifier.
func HasID(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// SuccessResponse constructs a JSON-RPC 2.0 success response.
func SuccessResponse(id json.RawMessage, result any) Response {
	return Response{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

// ErrorResponse constructs a JSON-RPC 2.0 error response, normalizing missing IDs to null.
func ErrorResponse(id json.RawMessage, code int, msg string) Response {
	if !HasID(id) {
		id = json.RawMessage("null")
	}
	return Response{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &RPCError{Code: code, Message: msg},
	}
}

// ToolOK constructs a successful text ToolResult with optional structuredContent.
func ToolOK(text string, structured ...map[string]any) ToolResult {
	res := ToolResult{
		Content: []ContentItem{
			{Type: "text", Text: text},
		},
	}
	if len(structured) > 0 && structured[0] != nil {
		res.StructuredContent = structured[0]
	}
	return res
}

// ToolErr constructs an error text ToolResult.
func ToolErr(msg string) ToolResult {
	return ToolResult{
		IsError: true,
		Content: []ContentItem{
			{Type: "text", Text: msg},
		},
	}
}
