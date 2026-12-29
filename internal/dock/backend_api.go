package dock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

const (
	apiProtocolGemini       = "gemini"
	apiProtocolOpenAI       = "openai"
	defaultGeminiRESTBase   = "https://generativelanguage.googleapis.com"
	defaultGeminiRESTModel  = "gemini-2.5-pro"
	defaultOpenAICompatBase = "https://api.openai.com/v1"
	defaultOpenAIModel      = "gpt-4o-mini"
	maxAPIToolLoopTurns     = 24
)

// APIBackend executes tasks via a zero-dependency pure-Go HTTP tool-calling loop
// supporting both Gemini REST API and OpenAI-compatible APIs (including local 127.0.0.1 endpoints).
type APIBackend struct {
	httpClient *http.Client
}

// NewAPIBackend constructs an APIBackend with standard library net/http.
func NewAPIBackend() *APIBackend {
	return &APIBackend{
		httpClient: &http.Client{},
	}
}

// Name returns BackendAPI.
func (b *APIBackend) Name() string {
	return BackendAPI
}

// Kind returns "api".
func (b *APIBackend) Kind() string {
	return "api"
}

type apiResolvedConfig struct {
	protocol string // gemini | openai
	baseURL  string
	apiKey   string
	model    string
	detail   string
}

func isLocalEndpointURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func resolveAPIConfig(requestedModel string) (apiResolvedConfig, bool, string) {
	explicitAgyBase := strings.TrimSpace(os.Getenv("AGYMATE_API_BASE_URL"))
	openaiBase := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	geminiKey := strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
	geminiBase := strings.TrimSpace(os.Getenv("AGYMATE_GEMINI_API_BASE"))
	apiKey := strings.TrimSpace(firstNonEmptyStr(os.Getenv("AGYMATE_API_KEY"), os.Getenv("OPENAI_API_KEY")))

	// Prefer Gemini REST API when GEMINI_API_KEY is set and AGYMATE_API_BASE_URL is not explicitly overriding it.
	if geminiKey != "" && explicitAgyBase == "" && openaiBase == "" {
		base := firstNonEmptyStr(geminiBase, defaultGeminiRESTBase)
		model := firstNonEmptyStr(sanitizeHeadlessModel(requestedModel), os.Getenv("AGYMATE_API_MODEL"), defaultGeminiRESTModel)
		return apiResolvedConfig{
			protocol: apiProtocolGemini,
			baseURL:  strings.TrimRight(base, "/"),
			apiKey:   geminiKey,
			model:    model,
			detail:   fmt.Sprintf("Gemini REST API (%s, model=%s)", strings.TrimRight(base, "/"), model),
		}, true, fmt.Sprintf("Gemini REST API 已配置（model=%s）", model)
	}

	compatBase := firstNonEmptyStr(explicitAgyBase, openaiBase)
	if compatBase != "" || apiKey != "" {
		if compatBase == "" {
			compatBase = defaultOpenAICompatBase
		}
		if apiKey == "" && !isLocalEndpointURL(compatBase) {
			// Still allow custom gateway if user explicitly configured AGYMATE_API_BASE_URL,
			// but note keyless mode.
			if explicitAgyBase == "" {
				return apiResolvedConfig{}, false, "已设置 OPENAI_BASE_URL 但缺少 OPENAI_API_KEY / AGYMATE_API_KEY（非本机 127.0.0.1 端点）"
			}
		}
		model := firstNonEmptyStr(sanitizeHeadlessModel(requestedModel), os.Getenv("AGYMATE_API_MODEL"), os.Getenv("OPENAI_MODEL"), defaultOpenAIModel)
		return apiResolvedConfig{
			protocol: apiProtocolOpenAI,
			baseURL:  strings.TrimRight(compatBase, "/"),
			apiKey:   apiKey,
			model:    model,
			detail:   fmt.Sprintf("OpenAI 兼容 API (%s, model=%s)", strings.TrimRight(compatBase, "/"), model),
		}, true, fmt.Sprintf("OpenAI 兼容 API 已配置（%s, model=%s）", strings.TrimRight(compatBase, "/"), model)
	}

	return apiResolvedConfig{}, false, "未配置 GEMINI_API_KEY、OPENAI_API_KEY / AGYMATE_API_KEY 或 AGYMATE_API_BASE_URL"
}

// Available reports whether either Gemini REST API or an OpenAI-compatible API endpoint is configured.
func (b *APIBackend) Available(_ *Engine) (bool, string) {
	_, ok, detail := resolveAPIConfig("")
	return ok, detail
}

// Run executes the task via a multi-turn HTTP tool-calling loop reusing ShellMCPServer tools.
func (b *APIBackend) Run(ctx context.Context, eng *Engine, opts RunOptions) RunResult {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, ok, detail := resolveAPIConfig(opts.Model)
	if !ok {
		return RunResult{
			ExitCode: ExitAppUnavailable,
			Status:   "failed",
			AppState: "failed",
			Error:    fmt.Sprintf("API 后端不可用：%s", detail),
		}
	}

	setup, earlyErr := prepareHeadlessTask(eng, b.Name(), opts)
	if earlyErr != nil {
		return *earlyErr
	}
	setup.state.ActualModel = cfg.model
	if setup.state.Model == "" {
		setup.state.Model = cfg.model
	}

	prompt := buildHeadlessPrompt(setup.projectDir, setup.briefDst, setup.resultPath, setup.briefText)
	setup.state.Prompt = prompt
	saveTaskState(setup.stateFile, setup.state)

	timeoutDur := time.Duration(setup.timeoutMin * float64(time.Minute))
	rctx, cancel := context.WithTimeout(ctx, timeoutDur)
	defer cancel()

	mcpSrv := NewShellMCPServer()
	systemPrompt := fmt.Sprintf(
		"你是 AgyMate 无头执行代理。当前工作目录为 %s。你可以调用 host_exec、read_log、read_files、edit_file、rg_search 五大工具直接读写与验证本地文件。请严格按任务书完成改动与验证，并输出清晰的最终报告（若未直接写入 %s，系统会将你的最终答复落盘并附 DONE）。",
		setup.projectDir, setup.resultPath,
	)

	var finalText string
	var runErr error
	switch cfg.protocol {
	case apiProtocolGemini:
		finalText, runErr = b.runGeminiLoop(rctx, cfg, mcpSrv, systemPrompt, prompt)
	default:
		finalText, runErr = b.runOpenAILoop(rctx, cfg, mcpSrv, systemPrompt, prompt)
	}

	if errors.Is(rctx.Err(), context.DeadlineExceeded) {
		msg := fmt.Sprintf("API 后端执行超时（超过 %.2f 分钟）", setup.timeoutMin)
		return setup.finalize(ExitTimeout, "timeout", "failed", "", msg)
	}
	if ctx.Err() != nil {
		msg := fmt.Sprintf("API 后端任务被中断：%v", ctx.Err())
		return setup.finalize(ExitInterrupted, "cancelled", "failed", "", msg)
	}
	if runErr != nil {
		msg := fmt.Sprintf("API 后端执行失败：%v", runErr)
		return setup.finalize(ExitHelperError, "failed", "failed", "", msg)
	}

	resText, err := ensureResultFileWithDone(setup.resultPath, finalText)
	if err != nil {
		msg := fmt.Sprintf("API 后端完成但写入结果文件失败：%v", err)
		return setup.finalize(ExitHelperError, "failed", "failed", "", msg)
	}
	return setup.finalize(ExitOK, "done", "done", resText, "")
}

var sensitiveQueryParamRe = regexp.MustCompile(`(?i)([?&](?:key|api_key|apikey|token|access_token)=)[^&\s"'<>]+`)

func sanitizeAPIError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	orig := err.Error()
	sanitized := sensitiveQueryParamRe.ReplaceAllString(orig, `${1}[REDACTED]`)
	for _, sec := range secrets {
		s := strings.TrimSpace(sec)
		if s == "" {
			continue
		}
		sanitized = strings.ReplaceAll(sanitized, s, "[REDACTED]")
		if esc := url.QueryEscape(s); esc != "" && esc != s {
			sanitized = strings.ReplaceAll(sanitized, esc, "[REDACTED]")
		}
	}
	if sanitized == orig {
		return err
	}
	return errors.New(sanitized)
}

func extractHeaderSecrets(headers map[string]string) []string {
	var secrets []string
	for k, v := range headers {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk == "x-goog-api-key" || lk == "authorization" || strings.Contains(lk, "key") || strings.Contains(lk, "token") {
			secrets = append(secrets, v)
			if strings.HasPrefix(strings.ToLower(v), "bearer ") {
				if tok := strings.TrimSpace(v[7:]); tok != "" {
					secrets = append(secrets, tok)
				}
			}
		}
	}
	return secrets
}

func (b *APIBackend) doJSONPost(ctx context.Context, endpoint string, headers map[string]string, payload any) ([]byte, error) {
	secrets := extractHeaderSecrets(headers)
	rawReq, err := json.Marshal(payload)
	if err != nil {
		return nil, sanitizeAPIError(fmt.Errorf("序列化请求失败：%w", err), secrets...)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq))
	if err != nil {
		return nil, sanitizeAPIError(fmt.Errorf("构造 HTTP 请求失败：%w", err), secrets...)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		if strings.TrimSpace(v) != "" {
			req.Header.Set(k, v)
		}
	}
	client := b.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, sanitizeAPIError(err, secrets...)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, sanitizeAPIError(fmt.Errorf("读取响应体失败：%w", err), secrets...)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 600 {
			snippet = snippet[:600] + "..."
		}
		return nil, sanitizeAPIError(fmt.Errorf("HTTP %d: %s", resp.StatusCode, snippet), secrets...)
	}
	return body, nil
}

func openAICompatTools() []map[string]any {
	mcpTools := shellMCPToolsList()
	out := make([]map[string]any, 0, len(mcpTools))
	for _, t := range mcpTools {
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t["name"],
				"description": t["description"],
				"parameters":  t["inputSchema"],
			},
		})
	}
	return out
}

func geminiRESTTools() []map[string]any {
	mcpTools := shellMCPToolsList()
	decls := make([]map[string]any, 0, len(mcpTools))
	for _, t := range mcpTools {
		decls = append(decls, map[string]any{
			"name":        t["name"],
			"description": t["description"],
			"parameters":  t["inputSchema"],
		})
	}
	return []map[string]any{
		{"function_declarations": decls},
	}
}

func openAIChatCompletionsEndpoint(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(b, "/chat/completions") {
		return b
	}
	if strings.HasSuffix(b, "/v1") {
		return b + "/chat/completions"
	}
	return b + "/v1/chat/completions"
}

type openAIToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openAIChatResponse struct {
	Choices []struct {
		Message struct {
			Role      string           `json:"role"`
			Content   string           `json:"content"`
			ToolCalls []openAIToolCall `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (b *APIBackend) runOpenAILoop(ctx context.Context, cfg apiResolvedConfig, mcpSrv *ShellMCPServer, systemPrompt, userPrompt string) (string, error) {
	endpoint := openAIChatCompletionsEndpoint(cfg.baseURL)
	headers := map[string]string{}
	if cfg.apiKey != "" {
		headers["Authorization"] = "Bearer " + cfg.apiKey
	}

	messages := []map[string]any{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": userPrompt},
	}
	tools := openAICompatTools()

	for turn := 0; turn < maxAPIToolLoopTurns; turn++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		reqBody := map[string]any{
			"model":    cfg.model,
			"messages": messages,
			"tools":    tools,
		}
		rawResp, err := b.doJSONPost(ctx, endpoint, headers, reqBody)
		if err != nil {
			return "", fmt.Errorf("第 %d 轮调用 OpenAI 兼容接口失败：%w", turn+1, err)
		}
		var parsed openAIChatResponse
		if err := json.Unmarshal(rawResp, &parsed); err != nil {
			return "", fmt.Errorf("解析 OpenAI 兼容响应失败：%w", err)
		}
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			return "", errors.New(parsed.Error.Message)
		}
		if len(parsed.Choices) == 0 {
			return "", errors.New("OpenAI 兼容接口返回空 choices")
		}
		msg := parsed.Choices[0].Message
		if len(msg.ToolCalls) == 0 {
			return strings.TrimSpace(msg.Content), nil
		}

		// Append assistant message with tool_calls.
		assistantMsg := map[string]any{
			"role":       "assistant",
			"content":    msg.Content,
			"tool_calls": msg.ToolCalls,
		}
		messages = append(messages, assistantMsg)

		for idx, tc := range msg.ToolCalls {
			toolName := strings.TrimSpace(tc.Function.Name)
			callID := strings.TrimSpace(tc.ID)
			if callID == "" {
				callID = fmt.Sprintf("call_%d_%d", turn+1, idx+1)
			}
			argsMap := map[string]any{}
			var toolOutput string
			if rawArgs := strings.TrimSpace(tc.Function.Arguments); rawArgs != "" {
				if err := json.Unmarshal([]byte(rawArgs), &argsMap); err != nil {
					toolOutput = fmt.Sprintf("ERROR: 解析工具 %s 参数 JSON 失败：%v", toolName, err)
				}
			}
			if toolOutput == "" {
				_, outcome, unknown := mcpSrv.dispatchTool(ctx, toolName, argsMap)
				if unknown {
					toolOutput = fmt.Sprintf("ERROR: 未知工具 %s（可用：host_exec, read_log, read_files, edit_file, rg_search）", toolName)
				} else {
					toolOutput = outcome.Text
				}
			}
			messages = append(messages, map[string]any{
				"role":         "tool",
				"tool_call_id": callID,
				"name":         toolName,
				"content":      toolOutput,
			})
		}
	}
	return "", fmt.Errorf("超过最大工具调用轮次上限（%d 轮）仍未结束", maxAPIToolLoopTurns)
}

type geminiPart struct {
	Text             string                  `json:"text,omitempty"`
	FunctionCall     *geminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *geminiFunctionResponse `json:"functionResponse,omitempty"`
}

type geminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitempty"`
}

type geminiFunctionResponse struct {
	Name     string         `json:"name"`
	Response map[string]any `json:"response"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerateResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (b *APIBackend) runGeminiLoop(ctx context.Context, cfg apiResolvedConfig, mcpSrv *ShellMCPServer, systemPrompt, userPrompt string) (string, error) {
	endpoint := fmt.Sprintf(
		"%s/v1beta/models/%s:generateContent",
		strings.TrimRight(cfg.baseURL, "/"),
		url.PathEscape(cfg.model),
	)
	headers := map[string]string{}
	if strings.TrimSpace(cfg.apiKey) != "" {
		headers["x-goog-api-key"] = cfg.apiKey
	}

	contents := []geminiContent{
		{
			Role:  "user",
			Parts: []geminiPart{{Text: userPrompt}},
		},
	}
	tools := geminiRESTTools()

	for turn := 0; turn < maxAPIToolLoopTurns; turn++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		reqBody := map[string]any{
			"system_instruction": map[string]any{
				"parts": []map[string]any{{"text": systemPrompt}},
			},
			"contents": contents,
			"tools":    tools,
		}
		rawResp, err := b.doJSONPost(ctx, endpoint, headers, reqBody)
		if err != nil {
			return "", fmt.Errorf("第 %d 轮调用 Gemini REST API 失败：%w", turn+1, err)
		}
		var parsed geminiGenerateResponse
		if err := json.Unmarshal(rawResp, &parsed); err != nil {
			return "", fmt.Errorf("解析 Gemini REST API 响应失败：%w", err)
		}
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			return "", errors.New(parsed.Error.Message)
		}
		if len(parsed.Candidates) == 0 {
			return "", errors.New("Gemini REST API 返回空 candidates")
		}

		modelContent := parsed.Candidates[0].Content
		if modelContent.Role == "" {
			modelContent.Role = "model"
		}

		var calls []*geminiFunctionCall
		var texts []string
		for i := range modelContent.Parts {
			p := &modelContent.Parts[i]
			if p.FunctionCall != nil && strings.TrimSpace(p.FunctionCall.Name) != "" {
				calls = append(calls, p.FunctionCall)
			}
			if strings.TrimSpace(p.Text) != "" {
				texts = append(texts, p.Text)
			}
		}

		if len(calls) == 0 {
			return strings.TrimSpace(strings.Join(texts, "\n")), nil
		}

		contents = append(contents, modelContent)
		respParts := make([]geminiPart, 0, len(calls))
		for _, fc := range calls {
			toolName := strings.TrimSpace(fc.Name)
			argsMap := fc.Args
			if argsMap == nil {
				argsMap = map[string]any{}
			}
			_, outcome, unknown := mcpSrv.dispatchTool(ctx, toolName, argsMap)
			respObj := map[string]any{
				"output":   outcome.Text,
				"is_error": outcome.IsError,
			}
			if unknown {
				respObj = map[string]any{
					"output":   fmt.Sprintf("ERROR: 未知工具 %s（可用：host_exec, read_log, read_files, edit_file, rg_search）", toolName),
					"is_error": true,
				}
			}
			respParts = append(respParts, geminiPart{
				FunctionResponse: &geminiFunctionResponse{
					Name:     toolName,
					Response: respObj,
				},
			})
		}
		contents = append(contents, geminiContent{
			Role:  "user",
			Parts: respParts,
		})
	}
	return "", fmt.Errorf("超过最大工具调用轮次上限（%d 轮）仍未结束", maxAPIToolLoopTurns)
}
