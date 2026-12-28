package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BuiltinWindowsUIAHelper is the virtual helper path returned on Windows when using
// the in-process pure-Go UI Automation driver compiled directly into agymate.exe.
const BuiltinWindowsUIAHelper = "builtin:windows-uia"

// EnvWinUIASelectors points to an optional JSON file overriding WindowsUIASelectors.
const EnvWinUIASelectors = "AGYMATE_WIN_UIA_SELECTORS"

// builtinHelperRunner is registered by platform-specific init() (e.g. helper_windows.go)
// so callers can invoke the in-process UIA driver without spawning a separate compiled binary.
var builtinHelperRunner func(ctx context.Context, args []string, timeout time.Duration) (int, HelperResponse, bool)

// RunBuiltinHelper dispatches args to the registered in-process platform helper if available.
// The third return value is false when no builtin helper is registered on the current platform.
func RunBuiltinHelper(ctx context.Context, args []string, timeout time.Duration) (int, HelperResponse, bool) {
	if builtinHelperRunner == nil {
		return 0, HelperResponse{}, false
	}
	return builtinHelperRunner(ctx, args, timeout)
}

// WindowsUIASelectors defines hot-overridable UI Automation matching rules for the
// Windows 10/11 official Gemini desktop app.
type WindowsUIASelectors struct {
	ProcessNames        []string `json:"process_names"`
	WindowTitleKeywords []string `json:"window_title_keywords"`
	InputNames          []string `json:"input_names"`
	SendButtonNames     []string `json:"send_button_names"`
	StopButtonNames     []string `json:"stop_button_names"`
	NewChatNames        []string `json:"new_chat_names"`
	ApproveButtonNames  []string `json:"approve_button_names"`
	DenyButtonNames     []string `json:"deny_button_names"`
	SidebarNames        []string `json:"sidebar_names"`
	ModelPickerNames    []string `json:"model_picker_names"`
}

// DefaultWindowsUIASelectors returns the built-in default UIA selector keywords
// covering English and Simplified Chinese labels for Gemini on Windows.
func DefaultWindowsUIASelectors() WindowsUIASelectors {
	return WindowsUIASelectors{
		ProcessNames:        []string{"Gemini.exe", "GoogleGemini.exe", "gemini-desktop.exe"},
		WindowTitleKeywords: []string{"Gemini"},
		InputNames: []string{
			"Ask Gemini",
			"Enter a prompt",
			"Message Gemini",
			"Prompt",
			"输入提示",
			"向 Gemini 提问",
			"输入消息",
			"问问 Gemini",
		},
		SendButtonNames: []string{
			"Send",
			"Submit",
			"Send message",
			"发送",
			"提交",
		},
		StopButtonNames: []string{
			"Stop",
			"Stop generating",
			"Stop response",
			"停止",
			"停止生成",
			"停止回答",
		},
		NewChatNames: []string{
			"New chat",
			"New conversation",
			"New task",
			"新建对话",
			"新对话",
			"新建任务",
		},
		ApproveButtonNames: []string{
			"Allow",
			"Allow once",
			"Allow always",
			"Approve",
			"Accept",
			"Continue",
			"Confirm",
			"Run",
			"允许",
			"始终允许",
			"本次允许",
			"批准",
			"同意",
			"确认",
			"继续",
			"运行",
		},
		DenyButtonNames: []string{
			"Don't allow",
			"Do not allow",
			"Deny",
			"Reject",
			"Decline",
			"Cancel",
			"Block",
			"不允许",
			"拒绝",
			"驳回",
			"取消",
		},
		SidebarNames: []string{
			"Sidebar",
			"Navigation",
			"Recent",
			"Chats",
			"Conversations",
			"侧边栏",
			"最近",
			"对话列表",
			"历史记录",
		},
		ModelPickerNames: []string{
			"Model",
			"Choose model",
			"Switch model",
			"Gemini 2.5",
			"Gemini 3",
			"Pro",
			"Flash",
			"Thinking",
			"模型",
			"切换模型",
			"选择模型",
		},
	}
}

// DefaultWindowsUIASelectorsPath returns ~/.config/agymate/win_uia_selectors.json.
func DefaultWindowsUIASelectorsPath() string {
	home := hostHome()
	if strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "agymate", "win_uia_selectors.json")
}

// LoadWindowsUIASelectors returns DefaultWindowsUIASelectors merged with any non-empty
// override fields from AGYMATE_WIN_UIA_SELECTORS or ~/.config/agymate/win_uia_selectors.json.
func LoadWindowsUIASelectors() WindowsUIASelectors {
	base := DefaultWindowsUIASelectors()
	path := strings.TrimSpace(os.Getenv(EnvWinUIASelectors))
	if path == "" {
		path = DefaultWindowsUIASelectorsPath()
	}
	if path == "" {
		return base
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return base
	}
	var override WindowsUIASelectors
	if err := json.Unmarshal(raw, &override); err != nil {
		return base
	}
	return mergeWindowsUIASelectors(base, override)
}

func mergeWindowsUIASelectors(base, override WindowsUIASelectors) WindowsUIASelectors {
	if cleaned := cleanStringSlice(override.ProcessNames); len(cleaned) > 0 {
		base.ProcessNames = cleaned
	}
	if cleaned := cleanStringSlice(override.WindowTitleKeywords); len(cleaned) > 0 {
		base.WindowTitleKeywords = cleaned
	}
	if cleaned := cleanStringSlice(override.InputNames); len(cleaned) > 0 {
		base.InputNames = cleaned
	}
	if cleaned := cleanStringSlice(override.SendButtonNames); len(cleaned) > 0 {
		base.SendButtonNames = cleaned
	}
	if cleaned := cleanStringSlice(override.StopButtonNames); len(cleaned) > 0 {
		base.StopButtonNames = cleaned
	}
	if cleaned := cleanStringSlice(override.NewChatNames); len(cleaned) > 0 {
		base.NewChatNames = cleaned
	}
	if cleaned := cleanStringSlice(override.ApproveButtonNames); len(cleaned) > 0 {
		base.ApproveButtonNames = cleaned
	}
	if cleaned := cleanStringSlice(override.DenyButtonNames); len(cleaned) > 0 {
		base.DenyButtonNames = cleaned
	}
	if cleaned := cleanStringSlice(override.SidebarNames); len(cleaned) > 0 {
		base.SidebarNames = cleaned
	}
	if cleaned := cleanStringSlice(override.ModelPickerNames); len(cleaned) > 0 {
		base.ModelPickerNames = cleaned
	}
	return base
}

func cleanStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// UIABounds represents the bounding rectangle of a Windows UIA element in screen pixels.
type UIABounds struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// UIANodeInfo represents a single flattened UI Automation control node dumped from Windows.
type UIANodeInfo struct {
	Depth        int        `json:"depth"`
	Name         string     `json:"name,omitempty"`
	AutomationID string     `json:"automation_id,omitempty"`
	ControlType  string     `json:"control_type,omitempty"`
	ClassName    string     `json:"class_name,omitempty"`
	Patterns     []string   `json:"patterns,omitempty"`
	Bounds       *UIABounds `json:"bounds,omitempty"`
	Value        string     `json:"value,omitempty"`
	IsEnabled    bool       `json:"is_enabled,omitempty"`
	IsOffscreen  bool       `json:"is_offscreen,omitempty"`
}

// UIADumpPayload is the structured JSON emitted by the Windows UIA `dump` subcommand.
type UIADumpPayload struct {
	WindowTitle string        `json:"window_title,omitempty"`
	ProcessName string        `json:"process_name,omitempty"`
	PID         int           `json:"pid,omitempty"`
	NodeCount   int           `json:"node_count"`
	Truncated   bool          `json:"truncated,omitempty"`
	Nodes       []UIANodeInfo `json:"nodes"`
}

// ParseUIADumpJSON parses a Windows UIA dump JSON string (either a UIADumpPayload object
// or a plain JSON array of UIANodeInfo).
func ParseUIADumpJSON(raw string) (*UIADumpPayload, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("UIA dump JSON 内容为空")
	}
	if strings.HasPrefix(trimmed, "[") {
		var nodes []UIANodeInfo
		if err := json.Unmarshal([]byte(trimmed), &nodes); err != nil {
			return nil, fmt.Errorf("解析 UIA 节点数组失败：%w", err)
		}
		return &UIADumpPayload{
			NodeCount: len(nodes),
			Nodes:     nodes,
		}, nil
	}
	var payload UIADumpPayload
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return nil, fmt.Errorf("解析 UIA dump JSON 失败：%w", err)
	}
	if payload.NodeCount == 0 && len(payload.Nodes) > 0 {
		payload.NodeCount = len(payload.Nodes)
	}
	return &payload, nil
}

func normalizeUIAControlType(ct string) string {
	s := strings.TrimSpace(strings.ToLower(ct))
	s = strings.TrimPrefix(s, "controltype.")
	s = strings.TrimPrefix(s, "uia_")
	s = strings.TrimSuffix(s, "controltype")
	return s
}

func matchControlType(nodeCT string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	normNode := normalizeUIAControlType(nodeCT)
	if normNode == "" {
		return false
	}
	for _, want := range allowed {
		if normNode == normalizeUIAControlType(want) {
			return true
		}
	}
	return false
}

// MatchUIANode reports whether node matches any of the keywords (case-insensitive substring
// against Name or AutomationID) and, if controlTypes is non-empty, one of the control types.
func MatchUIANode(node UIANodeInfo, keywords []string, controlTypes ...string) bool {
	if !matchControlType(node.ControlType, controlTypes) {
		return false
	}
	if len(keywords) == 0 {
		return true
	}
	nameLower := strings.ToLower(strings.TrimSpace(node.Name))
	autoIDLower := strings.ToLower(strings.TrimSpace(node.AutomationID))
	if nameLower == "" && autoIDLower == "" {
		return false
	}
	for _, kw := range keywords {
		k := strings.ToLower(strings.TrimSpace(kw))
		if k == "" {
			continue
		}
		if (nameLower != "" && strings.Contains(nameLower, k)) ||
			(autoIDLower != "" && strings.Contains(autoIDLower, k)) {
			return true
		}
	}
	return false
}

// FindUIANodes returns all nodes in the slice matching keywords and optional controlTypes.
func FindUIANodes(nodes []UIANodeInfo, keywords []string, controlTypes ...string) []UIANodeInfo {
	var matched []UIANodeInfo
	for _, n := range nodes {
		if MatchUIANode(n, keywords, controlTypes...) {
			matched = append(matched, n)
		}
	}
	return matched
}

func isButtonLikeUIANode(node UIANodeInfo) bool {
	ct := normalizeUIAControlType(node.ControlType)
	if ct == "" || ct == "button" || ct == "hyperlink" || ct == "menuitem" || ct == "splitbutton" {
		return true
	}
	for _, pat := range node.Patterns {
		if strings.Contains(strings.ToLower(pat), "invoke") {
			return true
		}
	}
	return false
}

// FindApprovalButtons identifies approve and deny action buttons in a UIA tree.
// Deny keywords are evaluated before approve keywords so phrases like "Don't allow" or
// "不允许" are classified strictly as deny rather than accidentally auto-approved.
func FindApprovalButtons(nodes []UIANodeInfo, sel WindowsUIASelectors) (approve []UIANodeInfo, deny []UIANodeInfo) {
	for _, n := range nodes {
		if !isButtonLikeUIANode(n) {
			continue
		}
		if MatchUIANode(n, sel.DenyButtonNames) {
			deny = append(deny, n)
			continue
		}
		if MatchUIANode(n, sel.ApproveButtonNames) {
			approve = append(approve, n)
		}
	}
	return approve, deny
}
