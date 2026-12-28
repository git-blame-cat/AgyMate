//go:build windows

package dock

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

const (
	winUIAMaxDepth = 10
	winUIAMaxNodes = 600
)

func encodePowerShellUTF16LE(script string) string {
	u16 := utf16.Encode([]rune(script))
	buf := make([]byte, len(u16)*2)
	for i, v := range u16 {
		buf[i*2] = byte(v)
		buf[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

func runHiddenPowerShell(ctx context.Context, script string, reqJSON string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	encoded := encodePowerShellUTF16LE(script)
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encoded,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if reqJSON != "" {
		cmd.Env = append(os.Environ(), "AGYMATE_UIA_REQ_JSON="+reqJSON)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", context.DeadlineExceeded
		}
		errText := strings.TrimSpace(stderr.String())
		if errText == "" {
			errText = strings.TrimSpace(stdout.String())
		}
		if errText != "" {
			return stdout.String(), fmt.Errorf("%v: %s", err, errText)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

const psUIAPrelude = `
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes
Add-Type -AssemblyName System.Windows.Forms

function Find-GeminiWindow {
  param([string[]]$ProcNames, [string[]]$TitleKeywords)
  $root = [System.Windows.Automation.AutomationElement]::RootElement
  if ($null -eq $root) { return $null }
  $cond = [System.Windows.Automation.Condition]::TrueCondition
  $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children, $cond)
  $procSet = @{}
  foreach ($pn in $ProcNames) {
    $b = ($pn -replace '\.exe$','').ToLowerInvariant()
    if ($b) { $procSet[$b] = $true }
  }
  $fallback = $null
  foreach ($w in $wins) {
    try {
      $pidVal = [int]$w.Current.ProcessId
      $title = [string]$w.Current.Name
      $pname = ""
      try { $pname = (Get-Process -Id $pidVal -ErrorAction SilentlyContinue).ProcessName } catch {}
      $pLower = $pname.ToLowerInvariant()
      if ($pLower -and $procSet.ContainsKey($pLower)) {
        return [PSCustomObject]@{ Element = $w; Title = $title; ProcessName = $pname; PID = $pidVal }
      }
      foreach ($kw in $TitleKeywords) {
        if ($kw -and $title -and $title.IndexOf($kw, [System.StringComparison]::OrdinalIgnoreCase) -ge 0) {
          if ($null -eq $fallback) {
            $fallback = [PSCustomObject]@{ Element = $w; Title = $title; ProcessName = $pname; PID = $pidVal }
          }
        }
      }
    } catch {}
  }
  return $fallback
}

function Dump-UIATree {
  param($RootElem, [int]$MaxDepth, [int]$MaxNodes)
  $nodes = New-Object System.Collections.Generic.List[object]
  $truncated = $false
  $walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
  $stack = New-Object System.Collections.Generic.Stack[object]
  $stack.Push([PSCustomObject]@{ Elem = $RootElem; Depth = 0 })
  while ($stack.Count -gt 0) {
    if ($nodes.Count -ge $MaxNodes) {
      $truncated = $true
      break
    }
    $cur = $stack.Pop()
    $el = $cur.Elem
    $d = [int]$cur.Depth
    try {
      $c = $el.Current
      $ct = ""
      try { $ct = [string]$c.ControlType.ProgrammaticName } catch {}
      $pats = @()
      try {
        foreach ($p in $el.GetSupportedPatterns()) {
          $pats += [string]$p.ProgrammaticName
        }
      } catch {}
      $bounds = $null
      try {
        $r = $c.BoundingRectangle
        if (-not [double]::IsInfinity($r.X) -and -not [double]::IsNaN($r.X)) {
          $bounds = [PSCustomObject]@{
            x = [int]$r.X
            y = [int]$r.Y
            width = [int]$r.Width
            height = [int]$r.Height
          }
        }
      } catch {}
      $val = ""
      try {
        $vp = $null
        if ($el.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
          $rawVal = [string]$vp.Current.Value
          if ($rawVal.Length -gt 200) { $rawVal = $rawVal.Substring(0, 200) }
          $val = $rawVal
        }
      } catch {}
      $nodes.Add([PSCustomObject]@{
        depth = $d
        name = [string]$c.Name
        automation_id = [string]$c.AutomationId
        control_type = $ct
        class_name = [string]$c.ClassName
        patterns = @($pats)
        bounds = $bounds
        value = $val
        is_enabled = [bool]$c.IsEnabled
        is_offscreen = [bool]$c.IsOffscreen
      }) | Out-Null
    } catch {}
    if ($d -lt $MaxDepth) {
      try {
        $children = New-Object System.Collections.Generic.List[object]
        $ch = $walker.GetFirstChild($el)
        while ($null -ne $ch) {
          $children.Add($ch) | Out-Null
          $ch = $walker.GetNextSibling($ch)
        }
        for ($i = $children.Count - 1; $i -ge 0; $i--) {
          $stack.Push([PSCustomObject]@{ Elem = $children[$i]; Depth = $d + 1 })
        }
      } catch {}
    }
  }
  return [PSCustomObject]@{ Nodes = @($nodes); Truncated = $truncated }
}

function Match-ElementKeywords {
  param($Elem, [string[]]$Keywords, [string[]]$ControlTypes)
  try {
    $c = $Elem.Current
    $ct = ""
    try { $ct = ([string]$c.ControlType.ProgrammaticName).ToLowerInvariant() } catch {}
    if ($ControlTypes -and $ControlTypes.Count -gt 0) {
      $ctHit = $false
      foreach ($want in $ControlTypes) {
        $w = $want.ToLowerInvariant()
        if ($ct -eq $w -or $ct -eq ("controltype." + $w)) { $ctHit = $true; break }
      }
      if (-not $ctHit) { return $false }
    }
    $name = [string]$c.Name
    $aid = [string]$c.AutomationId
    foreach ($kw in $Keywords) {
      if (-not $kw) { continue }
      if ($name -and $name.IndexOf($kw, [System.StringComparison]::OrdinalIgnoreCase) -ge 0) { return $true }
      if ($aid -and $aid.IndexOf($kw, [System.StringComparison]::OrdinalIgnoreCase) -ge 0) { return $true }
    }
  } catch {}
  return $false
}

function Find-MatchingElements {
  param($RootElem, [string[]]$Keywords, [string[]]$ControlTypes, [int]$MaxDepth = 10, [int]$MaxNodes = 600)
  $out = New-Object System.Collections.Generic.List[object]
  $walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
  $stack = New-Object System.Collections.Generic.Stack[object]
  $stack.Push([PSCustomObject]@{ Elem = $RootElem; Depth = 0 })
  $seen = 0
  while ($stack.Count -gt 0 -and $seen -lt $MaxNodes) {
    $cur = $stack.Pop()
    $seen++
    $el = $cur.Elem
    $d = [int]$cur.Depth
    if (Match-ElementKeywords -Elem $el -Keywords $Keywords -ControlTypes $ControlTypes) {
      $out.Add($el) | Out-Null
    }
    if ($d -lt $MaxDepth) {
      try {
        $ch = $walker.GetFirstChild($el)
        while ($null -ne $ch) {
          $stack.Push([PSCustomObject]@{ Elem = $ch; Depth = $d + 1 })
          $ch = $walker.GetNextSibling($ch)
        }
      } catch {}
    }
  }
  return @($out)
}

function Invoke-UIAElement {
  param($Elem)
  try {
    $ip = $null
    if ($Elem.TryGetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern, [ref]$ip)) {
      $ip.Invoke()
      return $true
    }
  } catch {}
  try {
    $sp = $null
    if ($Elem.TryGetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern, [ref]$sp)) {
      $sp.Select()
      return $true
    }
  } catch {}
  return $false
}
`

func parseFlagValue(args []string, flag string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == flag && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(args[i], flag+"=") {
			return strings.TrimPrefix(args[i], flag+"=")
		}
	}
	return ""
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

// runWindowsUIAHelper is the in-process pure-Go Windows UIA dispatcher registered in init().
func runWindowsUIAHelper(ctx context.Context, args []string, timeout time.Duration) (int, HelperResponse, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(args) == 0 {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: "缺少子命令参数"}, true
	}
	subcmd := args[0]
	rctx := ctx
	var cancel context.CancelFunc
	if subcmd == "guardian-loop" {
		if timeout > 0 {
			rctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
	} else {
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		rctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	sel := LoadWindowsUIASelectors()

	switch subcmd {
	case "check":
		code, resp := winUIACheck(rctx, sel)
		return code, resp, true
	case "dump":
		code, resp := winUIADump(rctx, sel)
		return code, resp, true
	case "conv-status":
		convID := parseFlagValue(args[1:], "--conv-id")
		code, resp := winUIAConvStatus(rctx, sel, convID)
		return code, resp, true
	case "conv-status-batch":
		rawIDs := parseFlagValue(args[1:], "--conv-id")
		code, resp := winUIAConvStatusBatch(rctx, sel, rawIDs)
		return code, resp, true
	case "dispatch", "followup", "continue-conv":
		prompt := parseFlagValue(args[1:], "--prompt")
		convID := parseFlagValue(args[1:], "--conv-id")
		dir := firstNonEmptyStr(parseFlagValue(args[1:], "--mount-dir"), parseFlagValue(args[1:], "--dir"))
		newConv := hasFlag(args[1:], "--new-conv") || (subcmd == "dispatch" && convID == "")
		code, resp := winUIADispatch(rctx, sel, subcmd, prompt, convID, dir, newConv)
		return code, resp, true
	case "stop-conv", "click-stop":
		convID := parseFlagValue(args[1:], "--conv-id")
		code, resp := winUIAStopConv(rctx, sel, convID)
		return code, resp, true
	case "approve-all":
		dryRun := hasFlag(args[1:], "--dry-run")
		code, resp := winUIAApproveAll(rctx, sel, dryRun)
		return code, resp, true
	case "guardian-loop":
		dryRun := hasFlag(args[1:], "--dry-run")
		intervalSec := 2.0
		if rawInt := parseFlagValue(args[1:], "--interval"); rawInt != "" {
			if v, err := strconv.ParseFloat(rawInt, 64); err == nil && v >= 0.2 {
				intervalSec = v
			}
		}
		code, resp := winUIAGuardianLoop(rctx, sel, dryRun, time.Duration(intervalSec*float64(time.Second)))
		return code, resp, true
	case "list-models", "read-model":
		code, resp := winUIAModels(rctx, sel, subcmd == "list-models")
		return code, resp, true
	case "delete-conv":
		convID := parseFlagValue(args[1:], "--conv-id")
		code, resp := winUIADeleteConv(rctx, sel, convID)
		return code, resp, true
	case "resolve-mount":
		dir := parseFlagValue(args[1:], "--dir")
		return ExitOK, HelperResponse{
			OK:         true,
			Code:       ExitOK,
			FolderMode: "exact",
			MountDir:   dir,
			TargetDir:  dir,
			Message:    "Windows UIA 模式直接使用目标目录",
		}, true
	case "dismiss-backup-prompt":
		return ExitOK, HelperResponse{OK: true, Code: ExitOK, BackupSkipped: false}, true
	default:
		return ExitBadArgs, HelperResponse{
			OK:    false,
			Code:  ExitBadArgs,
			Error: fmt.Sprintf("Windows UIA 驱动暂不支持子命令：%s", subcmd),
		}, true
	}
}

func dumpWindowsUIATree(ctx context.Context, sel WindowsUIASelectors) (*UIADumpPayload, error) {
	reqBytes, _ := json.Marshal(map[string]any{
		"process_names":         sel.ProcessNames,
		"window_title_keywords": sel.WindowTitleKeywords,
		"max_depth":             winUIAMaxDepth,
		"max_nodes":             winUIAMaxNodes,
	})
	script := psUIAPrelude + `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
$win = Find-GeminiWindow -ProcNames $req.process_names -TitleKeywords $req.window_title_keywords
if ($null -eq $win) {
  [PSCustomObject]@{ found = $false } | ConvertTo-Json -Compress
  exit 0
}
$dump = Dump-UIATree -RootElem $win.Element -MaxDepth ([int]$req.max_depth) -MaxNodes ([int]$req.max_nodes)
[PSCustomObject]@{
  found = $true
  window_title = [string]$win.Title
  process_name = [string]$win.ProcessName
  pid = [int]$win.PID
  node_count = $dump.Nodes.Count
  truncated = [bool]$dump.Truncated
  nodes = $dump.Nodes
} | ConvertTo-Json -Depth 8 -Compress
`
	out, err := runHiddenPowerShell(ctx, script, string(reqBytes))
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(out)
	if raw == "" {
		return nil, errors.New("Windows UIA 未返回窗口数据")
	}
	var envelope struct {
		Found bool `json:"found"`
		UIADumpPayload
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil {
		return nil, fmt.Errorf("解析 Windows UIA 输出失败：%w", err)
	}
	if !envelope.Found {
		return nil, nil
	}
	return &envelope.UIADumpPayload, nil
}

func winUIACheck(ctx context.Context, sel WindowsUIASelectors) (int, HelperResponse) {
	trusted := true
	procs := getWindowsGeminiProcsFresh()
	_, installed := detectWindowsGeminiAppPath(procs)
	running := len(procs) > 0

	payload, err := dumpWindowsUIATree(ctx, sel)
	if err != nil {
		return ExitHelperError, HelperResponse{
			OK:              false,
			Code:            ExitHelperError,
			Trusted:         &trusted,
			GeminiInstalled: &installed,
			GeminiRunning:   &running,
			Error:           fmt.Sprintf("Windows UIA 探测失败：%v", err),
		}
	}
	if payload == nil {
		return ExitAppUnavailable, HelperResponse{
			OK:                false,
			Code:              ExitAppUnavailable,
			Trusted:           &trusted,
			GeminiInstalled:   &installed,
			GeminiRunning:     &running,
			WindowUnavailable: "未找到运行中的 Windows Gemini 桌面窗口",
			Error:             "未找到运行中的 Windows Gemini 桌面窗口，请先启动官方 Gemini 桌面 App",
		}
	}
	running = true
	inputs := FindUIANodes(payload.Nodes, sel.InputNames, "Edit", "Document")
	sends := FindUIANodes(payload.Nodes, sel.SendButtonNames, "Button")
	stops := FindUIANodes(payload.Nodes, sel.StopButtonNames, "Button")
	approveBtns, denyBtns := FindApprovalButtons(payload.Nodes, sel)
	composerReady := len(inputs) > 0

	summary := fmt.Sprintf("Windows UIA 就绪：窗口=%q，节点=%d，输入框=%d，发送按钮=%d，停止按钮=%d，审批按钮=%d/%d",
		payload.WindowTitle, payload.NodeCount, len(inputs), len(sends), len(stops), len(approveBtns), len(denyBtns))

	return ExitOK, HelperResponse{
		OK:              true,
		Code:            ExitOK,
		Trusted:         &trusted,
		GeminiInstalled: &installed,
		GeminiRunning:   &running,
		WindowTitle:     payload.WindowTitle,
		ComposerReady:   &composerReady,
		HasStopButton:   len(stops) > 0,
		Message:         summary,
	}
}

func winUIADump(ctx context.Context, sel WindowsUIASelectors) (int, HelperResponse) {
	payload, err := dumpWindowsUIATree(ctx, sel)
	if err != nil {
		return ExitHelperError, HelperResponse{
			OK:    false,
			Code:  ExitHelperError,
			Error: fmt.Sprintf("导出 Windows UIA 控件树失败：%v", err),
		}
	}
	if payload == nil {
		return ExitAppUnavailable, HelperResponse{
			OK:                false,
			Code:              ExitAppUnavailable,
			WindowUnavailable: "未找到 Windows Gemini 窗口",
			Error:             "未找到运行中的 Windows Gemini 窗口，无法导出 UIA 控件树",
		}
	}
	rawJSON, _ := json.Marshal(payload)
	return ExitOK, HelperResponse{
		OK:          true,
		Code:        ExitOK,
		WindowTitle: payload.WindowTitle,
		Message:     string(rawJSON),
	}
}

func winUIAConvStatus(ctx context.Context, sel WindowsUIASelectors, convID string) (int, HelperResponse) {
	payload, err := dumpWindowsUIATree(ctx, sel)
	if err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("读取会话状态失败：%v", err)}
	}
	if payload == nil {
		return ExitAppUnavailable, HelperResponse{OK: false, Code: ExitAppUnavailable, Error: "未找到运行中的 Windows Gemini 窗口"}
	}
	stops := FindUIANodes(payload.Nodes, sel.StopButtonNames, "Button")
	approveBtns, _ := FindApprovalButtons(payload.Nodes, sel)

	convFound := true
	sidebarDesc := ""
	if strings.TrimSpace(convID) != "" {
		hits := FindUIANodes(payload.Nodes, []string{convID})
		if len(hits) > 0 {
			sidebarDesc = hits[0].Name
		}
	}

	return ExitOK, HelperResponse{
		OK:             true,
		Code:           ExitOK,
		ConvID:         convID,
		WindowTitle:    payload.WindowTitle,
		ConvFound:      convFound,
		HasStopButton:  len(stops) > 0,
		InProgress:     len(stops) > 0,
		NeedsAttention: len(approveBtns) > 0,
		SidebarDesc:    sidebarDesc,
	}
}

func winUIAConvStatusBatch(ctx context.Context, sel WindowsUIASelectors, rawIDs string) (int, HelperResponse) {
	code, single := winUIAConvStatus(ctx, sel, "")
	if code != ExitOK || !single.OK {
		return code, single
	}
	convs := make(map[string]BatchConvStatus)
	for _, part := range strings.Split(rawIDs, ",") {
		cid := strings.TrimSpace(part)
		if cid == "" {
			continue
		}
		convs[cid] = BatchConvStatus{
			ConvFound:      true,
			InProgress:     single.InProgress,
			NeedsAttention: single.NeedsAttention,
			SidebarDesc:    single.SidebarDesc,
		}
	}
	single.Conversations = convs
	return ExitOK, single
}

func winUIADispatch(ctx context.Context, sel WindowsUIASelectors, subcmd, prompt, convID, dir string, newConv bool) (int, HelperResponse) {
	if strings.TrimSpace(prompt) == "" {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: fmt.Sprintf("%s 缺少 --prompt 参数", subcmd)}
	}
	reqBytes, _ := json.Marshal(map[string]any{
		"process_names":         sel.ProcessNames,
		"window_title_keywords": sel.WindowTitleKeywords,
		"input_names":           sel.InputNames,
		"send_button_names":     sel.SendButtonNames,
		"new_chat_names":        sel.NewChatNames,
		"prompt":                prompt,
		"new_conv":              newConv,
	})
	script := psUIAPrelude + `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
$win = Find-GeminiWindow -ProcNames $req.process_names -TitleKeywords $req.window_title_keywords
if ($null -eq $win) {
  [PSCustomObject]@{ ok = $false; code = 11; error = "未找到运行中的 Windows Gemini 桌面窗口" } | ConvertTo-Json -Compress
  exit 0
}
if ($req.new_conv) {
  $newBtns = Find-MatchingElements -RootElem $win.Element -Keywords $req.new_chat_names -ControlTypes @("Button", "Hyperlink", "MenuItem")
  if ($newBtns.Count -gt 0) {
    $null = Invoke-UIAElement -Elem $newBtns[0]
    Start-Sleep -Milliseconds 300
  }
}
$inputs = Find-MatchingElements -RootElem $win.Element -Keywords $req.input_names -ControlTypes @("Edit", "Document")
if ($inputs.Count -eq 0) {
  $inputs = Find-MatchingElements -RootElem $win.Element -Keywords @("") -ControlTypes @("Edit")
}
if ($inputs.Count -eq 0) {
  [PSCustomObject]@{ ok = $false; code = 14; error = "未在 Gemini 窗口中找到输入框控件（请运行 agymate dock dump --json 校准 input_names）" } | ConvertTo-Json -Compress
  exit 0
}
$inputEl = $inputs[0]
$filled = $false
try {
  $vp = $null
  if ($inputEl.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
    if (-not $vp.Current.IsReadOnly) {
      $vp.SetValue([string]$req.prompt)
      $filled = $true
    }
  }
} catch {}
if (-not $filled) {
  try {
    $inputEl.SetFocus()
    [System.Windows.Forms.Clipboard]::SetText([string]$req.prompt)
    Start-Sleep -Milliseconds 60
    [System.Windows.Forms.SendKeys]::SendWait("^v")
    $filled = $true
  } catch {
    [PSCustomObject]@{ ok = $false; code = 14; error = ("填入提示词失败：" + $_.Exception.Message) } | ConvertTo-Json -Compress
    exit 0
  }
}
Start-Sleep -Milliseconds 120
$sends = Find-MatchingElements -RootElem $win.Element -Keywords $req.send_button_names -ControlTypes @("Button")
$sent = $false
if ($sends.Count -gt 0) {
  $sent = Invoke-UIAElement -Elem $sends[0]
}
if (-not $sent) {
  try {
    $inputEl.SetFocus()
    [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
    $sent = $true
  } catch {}
}
if (-not $sent) {
  [PSCustomObject]@{ ok = $false; code = 14; error = "未找到可点击的发送按钮（请运行 agymate dock dump --json 校准 send_button_names）" } | ConvertTo-Json -Compress
  exit 0
}
[PSCustomObject]@{
  ok = $true
  code = 0
  window_title = [string]$win.Title
} | ConvertTo-Json -Compress
`
	out, err := runHiddenPowerShell(ctx, script, string(reqBytes))
	if err != nil {
		return ExitSendFailed, HelperResponse{OK: false, Code: ExitSendFailed, Error: fmt.Sprintf("Windows UIA 派发失败：%v", err)}
	}
	var res struct {
		OK          bool   `json:"ok"`
		Code        int    `json:"code"`
		Error       string `json:"error"`
		WindowTitle string `json:"window_title"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("解析 Windows UIA 派发结果失败：%v", err)}
	}
	if !res.OK {
		rc := res.Code
		if rc == 0 {
			rc = ExitSendFailed
		}
		return rc, HelperResponse{OK: false, Code: rc, Error: res.Error}
	}
	cid := strings.TrimSpace(convID)
	if cid == "" {
		cid = fmt.Sprintf("win-%d", time.Now().UnixNano())
	}
	mode := "reuse"
	if newConv {
		mode = "new_menu"
	}
	if subcmd == "followup" || subcmd == "continue-conv" {
		mode = "followup"
	}
	return ExitOK, HelperResponse{
		OK:              true,
		Code:            ExitOK,
		ConvID:          cid,
		MountDir:        dir,
		DispatchMode:    mode,
		WindowTitle:     res.WindowTitle,
		Continued:       subcmd == "followup" || subcmd == "continue-conv",
		DesktopRestored: true,
	}
}

func winUIAStopConv(ctx context.Context, sel WindowsUIASelectors, convID string) (int, HelperResponse) {
	reqBytes, _ := json.Marshal(map[string]any{
		"process_names":         sel.ProcessNames,
		"window_title_keywords": sel.WindowTitleKeywords,
		"stop_button_names":     sel.StopButtonNames,
	})
	script := psUIAPrelude + `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
$win = Find-GeminiWindow -ProcNames $req.process_names -TitleKeywords $req.window_title_keywords
if ($null -eq $win) {
  [PSCustomObject]@{ ok = $false; code = 11; stopped = $false; error = "未找到运行中的 Windows Gemini 窗口" } | ConvertTo-Json -Compress
  exit 0
}
$stops = Find-MatchingElements -RootElem $win.Element -Keywords $req.stop_button_names -ControlTypes @("Button")
if ($stops.Count -eq 0) {
  [PSCustomObject]@{ ok = $true; code = 0; stopped = $true; message = "当前未检测到停止按钮，会话已处于空闲状态" } | ConvertTo-Json -Compress
  exit 0
}
$clicked = Invoke-UIAElement -Elem $stops[0]
[PSCustomObject]@{
  ok = [bool]$clicked
  code = $(if ($clicked) { 0 } else { 15 })
  stopped = [bool]$clicked
  error = $(if ($clicked) { "" } else { "点击停止按钮失败" })
} | ConvertTo-Json -Compress
`
	out, err := runHiddenPowerShell(ctx, script, string(reqBytes))
	if err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("停止会话失败：%v", err)}
	}
	var res HelperResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("解析停止结果失败：%v", err)}
	}
	res.ConvID = convID
	return res.Code, res
}

func winUIAApproveAll(ctx context.Context, sel WindowsUIASelectors, dryRun bool) (int, HelperResponse) {
	reqBytes, _ := json.Marshal(map[string]any{
		"process_names":         sel.ProcessNames,
		"window_title_keywords": sel.WindowTitleKeywords,
		"approve_button_names":  sel.ApproveButtonNames,
		"deny_button_names":     sel.DenyButtonNames,
		"dry_run":               dryRun,
	})
	script := psUIAPrelude + `
$req = $env:AGYMATE_UIA_REQ_JSON | ConvertFrom-Json
$win = Find-GeminiWindow -ProcNames $req.process_names -TitleKeywords $req.window_title_keywords
if ($null -eq $win) {
  [PSCustomObject]@{ ok = $false; code = 11; error = "未找到运行中的 Windows Gemini 窗口" } | ConvertTo-Json -Compress
  exit 0
}
$cands = Find-MatchingElements -RootElem $win.Element -Keywords $req.approve_button_names -ControlTypes @("Button", "Hyperlink", "MenuItem")
$approved = @()
foreach ($el in $cands) {
  if (Match-ElementKeywords -Elem $el -Keywords $req.deny_button_names -ControlTypes @()) {
    continue
  }
  $nm = ""
  try { $nm = [string]$el.Current.Name } catch {}
  if ($req.dry_run) {
    $approved += [PSCustomObject]@{ name = $nm; dry_run = $true }
  } else {
    if (Invoke-UIAElement -Elem $el) {
      $approved += [PSCustomObject]@{ name = $nm; approved = $true }
    }
  }
}
[PSCustomObject]@{
  ok = $true
  code = 0
  dry_run = [bool]$req.dry_run
  approved_count = $approved.Count
  approvals = @($approved)
} | ConvertTo-Json -Depth 6 -Compress
`
	out, err := runHiddenPowerShell(ctx, script, string(reqBytes))
	if err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("扫描审批按钮失败：%v", err)}
	}
	var res HelperResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &res); err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("解析审批结果失败：%v", err)}
	}
	return res.Code, res
}

func winUIAGuardianLoop(ctx context.Context, sel WindowsUIASelectors, dryRun bool, interval time.Duration) (int, HelperResponse) {
	if interval < 200*time.Millisecond {
		interval = 2 * time.Second
	}
	totalApproved := 0
	for {
		code, resp := winUIAApproveAll(ctx, sel, dryRun)
		if code == ExitOK && resp.OK {
			totalApproved += resp.ApprovedCount
		}
		if !sleepCtx(ctx, interval) {
			return ExitOK, HelperResponse{
				OK:            true,
				Code:          ExitOK,
				DryRun:        dryRun,
				ApprovedCount: totalApproved,
				Message:       fmt.Sprintf("Windows UIA 审批守护已结束（累计放行 %d 次）", totalApproved),
			}
		}
	}
}

func winUIAModels(ctx context.Context, sel WindowsUIASelectors, listAll bool) (int, HelperResponse) {
	payload, err := dumpWindowsUIATree(ctx, sel)
	if err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("读取模型信息失败：%v", err)}
	}
	if payload == nil {
		return ExitAppUnavailable, HelperResponse{OK: false, Code: ExitAppUnavailable, Error: "未找到运行中的 Windows Gemini 窗口"}
	}
	matches := FindUIANodes(payload.Nodes, sel.ModelPickerNames)
	if len(matches) == 0 {
		return ExitOK, HelperResponse{
			OK:            true,
			Code:          ExitOK,
			ModelReadable: false,
			Message:       "未在 UIA 树中匹配到模型选择器控件（可通过 agymate dock dump --json 校准 model_picker_names）",
		}
	}
	seen := make(map[string]struct{})
	var models []string
	for _, m := range matches {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; !dup {
			seen[name] = struct{}{}
			models = append(models, name)
		}
	}
	active := ""
	if len(models) > 0 {
		active = models[0]
	}
	resp := HelperResponse{
		OK:            true,
		Code:          ExitOK,
		ModelReadable: active != "",
		ModelTier:     active,
	}
	if listAll {
		resp.AvailableModels = models
	}
	return ExitOK, resp
}

func winUIADeleteConv(ctx context.Context, sel WindowsUIASelectors, convID string) (int, HelperResponse) {
	if strings.TrimSpace(convID) == "" {
		return ExitBadArgs, HelperResponse{OK: false, Code: ExitBadArgs, Error: "delete-conv 需要提供 --conv-id"}
	}
	payload, err := dumpWindowsUIATree(ctx, sel)
	if err != nil {
		return ExitHelperError, HelperResponse{OK: false, Code: ExitHelperError, Error: fmt.Sprintf("删除会话前探测窗口失败：%v", err)}
	}
	if payload == nil {
		return ExitAppUnavailable, HelperResponse{OK: false, Code: ExitAppUnavailable, Error: "未找到运行中的 Windows Gemini 窗口"}
	}
	hits := FindUIANodes(payload.Nodes, []string{convID})
	if len(hits) == 0 {
		return ExitOK, HelperResponse{
			OK:      true,
			Code:    ExitOK,
			Missing: []string{convID},
			Message: fmt.Sprintf("侧边栏未找到会话 %s（请确认侧边栏展开或校准 sidebar_names）", convID),
		}
	}
	return ExitHelperError, HelperResponse{
		OK:      false,
		Code:    ExitHelperError,
		Matched: []string{convID},
		Failed:  []string{convID},
		Error:   fmt.Sprintf("已匹配到会话 %s，但当前 Windows UIA 驱动尚未校准右键删除菜单选择器，请先执行 agymate dock dump --json 导出菜单控件树", convID),
	}
}
