package dock

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWindowsUIADefaultSelectors(t *testing.T) {
	sel := DefaultWindowsUIASelectors()
	if len(sel.ProcessNames) < 3 {
		t.Fatalf("expected at least 3 default ProcessNames, got %v", sel.ProcessNames)
	}
	if sel.ProcessNames[0] != "Gemini.exe" {
		t.Fatalf("expected first default process name Gemini.exe, got %q", sel.ProcessNames[0])
	}
	if len(sel.WindowTitleKeywords) == 0 || sel.WindowTitleKeywords[0] != "Gemini" {
		t.Fatalf("unexpected WindowTitleKeywords: %v", sel.WindowTitleKeywords)
	}
	for name, slice := range map[string][]string{
		"InputNames":         sel.InputNames,
		"SendButtonNames":    sel.SendButtonNames,
		"StopButtonNames":    sel.StopButtonNames,
		"NewChatNames":       sel.NewChatNames,
		"ApproveButtonNames": sel.ApproveButtonNames,
		"DenyButtonNames":    sel.DenyButtonNames,
		"SidebarNames":       sel.SidebarNames,
		"ModelPickerNames":   sel.ModelPickerNames,
	} {
		if len(slice) == 0 {
			t.Fatalf("default %s must not be empty", name)
		}
	}
}

func TestWindowsUIASelectorsOverrideFromJSON(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "win_uia_selectors.json")
	override := map[string]any{
		"process_names":        []string{"CustomGemini.exe", "  "},
		"input_names":          []string{"Custom Prompt Box"},
		"approve_button_names": []string{"放行执行"},
		"send_button_names":    []string{}, // empty should preserve default
	}
	raw, err := json.Marshal(override)
	if err != nil {
		t.Fatalf("marshal override: %v", err)
	}
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatalf("write override file: %v", err)
	}

	t.Setenv(EnvWinUIASelectors, cfgPath)
	loaded := LoadWindowsUIASelectors()

	if len(loaded.ProcessNames) != 1 || loaded.ProcessNames[0] != "CustomGemini.exe" {
		t.Fatalf("ProcessNames override failed: %v", loaded.ProcessNames)
	}
	if len(loaded.InputNames) != 1 || loaded.InputNames[0] != "Custom Prompt Box" {
		t.Fatalf("InputNames override failed: %v", loaded.InputNames)
	}
	if len(loaded.ApproveButtonNames) != 1 || loaded.ApproveButtonNames[0] != "放行执行" {
		t.Fatalf("ApproveButtonNames override failed: %v", loaded.ApproveButtonNames)
	}
	// Empty slice in override must keep default SendButtonNames
	if len(loaded.SendButtonNames) == 0 {
		t.Fatalf("expected default SendButtonNames to be preserved when override is empty")
	}
	if len(loaded.WindowTitleKeywords) == 0 || loaded.WindowTitleKeywords[0] != "Gemini" {
		t.Fatalf("expected default WindowTitleKeywords preserved, got %v", loaded.WindowTitleKeywords)
	}
}

func TestWindowsUIANodeMatchingAndApprovalButtons(t *testing.T) {
	sel := DefaultWindowsUIASelectors()
	nodes := []UIANodeInfo{
		{
			Depth:        1,
			Name:         "Ask Gemini anything...",
			AutomationID: "prompt-editor",
			ControlType:  "ControlType.Edit",
			Patterns:     []string{"ValuePattern"},
			IsEnabled:    true,
		},
		{
			Depth:        2,
			Name:         "Send message",
			AutomationID: "btn-send",
			ControlType:  "ControlType.Button",
			Patterns:     []string{"InvokePattern"},
			IsEnabled:    true,
		},
		{
			Depth:        2,
			Name:         "Allow once",
			AutomationID: "approve-btn",
			ControlType:  "ControlType.Button",
			Patterns:     []string{"InvokePattern"},
			IsEnabled:    true,
		},
		{
			Depth:        2,
			Name:         "Don't allow",
			AutomationID: "deny-btn",
			ControlType:  "ControlType.Button",
			Patterns:     []string{"InvokePattern"},
			IsEnabled:    true,
		},
		{
			Depth:        2,
			Name:         "不允许",
			AutomationID: "deny-zh",
			ControlType:  "ControlType.Button",
			Patterns:     []string{"InvokePattern"},
			IsEnabled:    true,
		},
		{
			Depth:        2,
			Name:         "允许",
			AutomationID: "approve-zh",
			ControlType:  "ControlType.Button",
			Patterns:     []string{"InvokePattern"},
			IsEnabled:    true,
		},
		{
			Depth:       2,
			Name:        "Allow",
			ControlType: "ControlType.Text", // non-button text should not be matched as approval button
			IsEnabled:   true,
		},
	}

	inputs := FindUIANodes(nodes, sel.InputNames, "Edit", "Document")
	if len(inputs) != 1 || inputs[0].AutomationID != "prompt-editor" {
		t.Fatalf("expected 1 matched input, got %+v", inputs)
	}

	sends := FindUIANodes(nodes, sel.SendButtonNames, "Button")
	if len(sends) != 1 || sends[0].AutomationID != "btn-send" {
		t.Fatalf("expected 1 matched send button, got %+v", sends)
	}

	approve, deny := FindApprovalButtons(nodes, sel)
	if len(approve) != 2 {
		t.Fatalf("expected 2 approve buttons (Allow once, 允许), got %d: %+v", len(approve), approve)
	}
	if len(deny) != 2 {
		t.Fatalf("expected 2 deny buttons (Don't allow, 不允许), got %d: %+v", len(deny), deny)
	}
}

func TestWindowsUIAParseDumpJSON(t *testing.T) {
	rawObj := `{
		"window_title": "Gemini",
		"process_name": "Gemini",
		"pid": 4321,
		"node_count": 2,
		"truncated": false,
		"nodes": [
			{"depth": 0, "name": "Gemini", "control_type": "ControlType.Window", "bounds": {"x": 0, "y": 0, "width": 1280, "height": 800}},
			{"depth": 1, "name": "Stop generating", "control_type": "ControlType.Button", "patterns": ["InvokePattern"]}
		]
	}`
	parsed, err := ParseUIADumpJSON(rawObj)
	if err != nil {
		t.Fatalf("ParseUIADumpJSON object failed: %v", err)
	}
	if parsed.WindowTitle != "Gemini" || parsed.PID != 4321 || len(parsed.Nodes) != 2 {
		t.Fatalf("unexpected parsed dump: %+v", parsed)
	}
	stops := FindUIANodes(parsed.Nodes, DefaultWindowsUIASelectors().StopButtonNames, "Button")
	if len(stops) != 1 {
		t.Fatalf("expected 1 stop button in dump, got %d", len(stops))
	}

	// Also verify plain array input
	rawArr := `[{"depth": 1, "name": "Gemini 2.5 Pro", "control_type": "ControlType.Button"}]`
	arrParsed, err := ParseUIADumpJSON(rawArr)
	if err != nil {
		t.Fatalf("ParseUIADumpJSON array failed: %v", err)
	}
	if arrParsed.NodeCount != 1 || len(arrParsed.Nodes) != 1 {
		t.Fatalf("unexpected array dump: %+v", arrParsed)
	}
}

func TestBuiltinHelperHook(t *testing.T) {
	orig := builtinHelperRunner
	t.Cleanup(func() { builtinHelperRunner = orig })

	builtinHelperRunner = nil
	if _, _, ok := RunBuiltinHelper(context.Background(), []string{"check"}, time.Second); ok {
		t.Fatalf("expected ok=false when builtinHelperRunner is nil")
	}

	builtinHelperRunner = func(_ context.Context, args []string, _ time.Duration) (int, HelperResponse, bool) {
		trusted := true
		return ExitOK, HelperResponse{
			OK:      true,
			Code:    ExitOK,
			Trusted: &trusted,
			Message: "mock:" + args[0],
		}, true
	}

	code, resp, ok := RunBuiltinHelper(context.Background(), []string{"check"}, 2*time.Second)
	if !ok || code != ExitOK || !resp.OK || resp.Message != "mock:check" {
		t.Fatalf("unexpected RunBuiltinHelper result: ok=%v code=%d resp=%+v", ok, code, resp)
	}
	if BuiltinWindowsUIAHelper != "builtin:windows-uia" {
		t.Fatalf("unexpected BuiltinWindowsUIAHelper constant: %q", BuiltinWindowsUIAHelper)
	}
}
