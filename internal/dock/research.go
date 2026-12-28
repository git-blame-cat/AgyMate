package dock

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const (
	maxResearchTopicsFileBytes = 2 << 20 // 2 MiB
	maxResearchBriefReadBytes  = 1 << 20 // 1 MiB
	maxResearchTopicsCount     = 200
)

// ResearchOptions configures a native multi-topic research batch.
type ResearchOptions struct {
	Topics      []string
	OutDir      string
	Dir         string
	Concurrency int
	Model       string
	Tool        string
	Notebook    string
	Gem         string
	TimeoutMin  float64
	AllowLegacy bool
}

// ResearchItem tracks one topic's task and report.
type ResearchItem struct {
	Topic      string `json:"topic"`
	Slug       string `json:"slug"`
	ReportPath string `json:"reportPath"`
	TaskID     string `json:"taskId,omitempty"`
	Status     string `json:"status"`
	Dir        string `json:"dir,omitempty"`
	Error      string `json:"error,omitempty"`
	ReportDone bool   `json:"reportDone"`
}

// ResearchResult is the outcome of a research batch.
type ResearchResult struct {
	BatchID   string         `json:"batchId"`
	OutDir    string         `json:"outDir"`
	IndexPath string         `json:"indexPath,omitempty"`
	Items     []ResearchItem `json:"items"`
	Status    string         `json:"status"`
}

// LoadResearchTopicsFile safely loads non-empty, non-comment topic lines from a regular file.
// It rejects NUL bytes, non-regular files (directories/devices/FIFOs), oversized files,
// and unbounded topic counts.
func LoadResearchTopicsFile(path string) ([]string, error) {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return nil, fmt.Errorf("topics-file 路径无效")
	}
	resolved := configExpandPath(trimmed)
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, fmt.Errorf("无法读取 topics-file：%w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("topics-file 必须是普通文件：%s", resolved)
	}
	if info.Size() > maxResearchTopicsFileBytes {
		return nil, fmt.Errorf("topics-file 体积过大（上限 %d MiB）：%s", maxResearchTopicsFileBytes>>20, resolved)
	}
	f, err := os.Open(resolved)
	if err != nil {
		return nil, fmt.Errorf("打开 topics-file 失败：%w", err)
	}
	defer f.Close()

	sc := bufio.NewScanner(io.LimitReader(f, maxResearchTopicsFileBytes+1))
	sc.Buffer(make([]byte, 0, 16*1024), 256*1024)
	var topics []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.ContainsRune(line, '\x00') {
			return nil, fmt.Errorf("topics-file 包含非法空字节")
		}
		topics = append(topics, line)
		if len(topics) > maxResearchTopicsCount {
			return nil, fmt.Errorf("research 主题数量超出上限（最多 %d 条）", maxResearchTopicsCount)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("读取 topics-file 失败：%w", err)
	}
	return topics, nil
}

// BuildResearchBatch validates topics and builds a native batch spec plus the
// matching topic/report list. It is exported so the CLI can hand the spec to the
// Hub and still post-process reports locally.
func BuildResearchBatch(opts ResearchOptions) (BatchSpec, []ResearchItem, error) {
	topics := make([]string, 0, len(opts.Topics))
	for _, t := range opts.Topics {
		if strings.ContainsRune(t, '\x00') {
			return BatchSpec{}, nil, fmt.Errorf("research 主题包含非法空字节")
		}
		if v := strings.TrimSpace(t); v != "" {
			topics = append(topics, v)
		}
	}
	if len(topics) == 0 {
		return BatchSpec{}, nil, fmt.Errorf("research 至少需要一个 --topic 或 --topics-file")
	}
	if len(topics) > maxResearchTopicsCount {
		return BatchSpec{}, nil, fmt.Errorf("research 主题数量超出上限（最多 %d 条）", maxResearchTopicsCount)
	}
	rawOutDir := strings.TrimSpace(opts.OutDir)
	if rawOutDir == "" {
		rawOutDir = filepath.Join(mustGetwd(), "research-output")
	}
	outDir, err := ValidateWritableOutputDir(rawOutDir)
	if err != nil {
		return BatchSpec{}, nil, fmt.Errorf("research 输出目录不安全：%w", err)
	}
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		return BatchSpec{}, nil, fmt.Errorf("创建 research 输出目录失败：%w", err)
	}
	outDir = CanonicalPath(outDir)

	workDir := strings.TrimSpace(opts.Dir)
	if strings.ContainsRune(workDir, '\x00') {
		return BatchSpec{}, nil, fmt.Errorf("research 工作目录路径无效")
	}
	if workDir == "" {
		workDir = outDir
	}
	workDir = CanonicalPath(workDir)
	if st, err := os.Stat(workDir); err != nil || !st.IsDir() {
		return BatchSpec{}, nil, fmt.Errorf("research 工作目录不存在：%s", workDir)
	}
	concurrency := ClampMaxConcurrent(opts.Concurrency, DefaultBatchMaxConcurrent)
	timeoutMin := opts.TimeoutMin
	if timeoutMin <= 0 {
		timeoutMin = 20
	}
	today := time.Now().Format("2006-01-02")
	used := map[string]bool{}
	spec := BatchSpec{
		BatchID:       "research-" + time.Now().Format("20060102-150405"),
		OutDir:        outDir,
		MaxConcurrent: concurrency,
		AllowLegacy:   opts.AllowLegacy,
	}
	items := make([]ResearchItem, 0, len(topics))
	for i, topic := range topics {
		slug := researchSlug(topic, i+1, used)
		reportPath, rerr := ResolveContainedPath(outDir, slug+".md")
		if rerr != nil {
			return BatchSpec{}, nil, fmt.Errorf("生成报告路径越界：%w", rerr)
		}
		brief := researchBrief(topic, reportPath, today)
		spec.Tasks = append(spec.Tasks, BatchTaskSpec{
			Dir:        workDir,
			BriefText:  brief,
			Name:       slug,
			Topic:      topic,
			ReportPath: reportPath,
			Timeout:    timeoutMin,
			Mode:       "research",
			Profile:    "research",
			Model:      opts.Model,
			Tool:       opts.Tool,
			Notebook:   opts.Notebook,
			Gem:        opts.Gem,
		})
		items = append(items, ResearchItem{Topic: topic, Slug: slug, ReportPath: reportPath, Status: "pending"})
	}
	return spec, items, nil
}

// StartResearch builds a research batch and starts it in the native scheduler.
func (m *Manager) StartResearch(ctx context.Context, opts ResearchOptions) (ResearchResult, error) {
	spec, items, err := BuildResearchBatch(opts)
	if err != nil {
		return ResearchResult{}, err
	}
	manifest, err := m.StartBatch(ctx, spec)
	if err != nil {
		return ResearchResult{}, err
	}
	return ResearchResult{BatchID: manifest.BatchID, OutDir: filepath.Dir(items[0].ReportPath), Items: items, Status: "running"}, nil
}

// WatchResearch waits for a research batch and writes missing reports + INDEX.md
// strictly inside the validated output directory boundary.
func (m *Manager) WatchResearch(ctx context.Context, batchID string, timeout time.Duration) (ResearchResult, error) {
	batchID = strings.TrimSpace(batchID)
	if err := ValidateBatchID(batchID); err != nil {
		return ResearchResult{}, err
	}
	status, err := m.WatchBatch(ctx, batchID, timeout)
	if err != nil {
		return ResearchResult{}, err
	}
	// Reconstruct topic/report mapping from the batch manifest order.
	manifest, merr := readBatchManifest(m.batchesDir(), batchID)
	if merr != nil {
		return ResearchResult{}, merr
	}

	trustedOutDir := ""
	if strings.TrimSpace(manifest.OutDir) != "" {
		if validDir, verr := ValidateWritableOutputDir(manifest.OutDir); verr == nil {
			trustedOutDir = CanonicalPath(validDir)
		}
	}

	states := m.indexTasksByID()
	result := ResearchResult{BatchID: batchID, Status: status.Status}
	for i, rec := range manifest.Tasks {
		item := ResearchItem{
			TaskID: rec.TaskID,
			Slug:   rec.Name,
			Topic:  rec.Topic,
			Status: "unknown",
		}
		if i < len(status.Tasks) {
			item.Status = status.Tasks[i].Status
			item.Error = status.Tasks[i].Error
		}

		st, hasState := states[rec.TaskID]
		if hasState {
			item.Dir = st.Dir
		}

		// Prefer manifest-recorded report path; fall back to brief.md only for legacy manifests,
		// and always enforce strict containment within the allowed output directory.
		candReport := strings.TrimSpace(rec.ReportPath)
		if hasState && (item.Topic == "" || candReport == "") {
			if safeBrief, ok := resolveSafeResearchBriefPath(st.Dir, st.BriefCopy); ok {
				if item.Topic == "" {
					item.Topic = extractResearchTopic(safeBrief)
				}
				if candReport == "" {
					candReport = extractResearchReportPath(safeBrief)
				}
			}
		}

		allowedRoot := trustedOutDir
		if allowedRoot == "" && hasState && strings.TrimSpace(st.Dir) != "" {
			if validDir, verr := ValidateWritableOutputDir(st.Dir); verr == nil {
				allowedRoot = CanonicalPath(validDir)
			}
		}

		if safeReport, ok := validateResearchReportPath(allowedRoot, candReport); ok {
			item.ReportPath = safeReport
			if trustedOutDir == "" {
				trustedOutDir = filepath.Dir(safeReport)
			}
			if fi, statErr := os.Lstat(item.ReportPath); statErr == nil && fi.Mode().IsRegular() {
				item.ReportDone = true
			} else if statErr != nil && os.IsNotExist(statErr) && hasState && st.ResultPath != "" {
				if safeRes, rok := resolveSafeResearchResultPath(st.Dir, st.ResultPath); rok {
					if raw, rerr := readLimitedRegularFile(safeRes, maxResearchBriefReadBytes); rerr == nil {
						header := fmt.Sprintf("---\ntopic: %q\ndate: %s\nstatus: %s\n---\n\n", item.Topic, time.Now().Format("2006-01-02"), item.Status)
						if werr := AtomicWriteFile(item.ReportPath, []byte(header+strings.TrimSpace(string(raw))+"\n"), 0o600); werr == nil {
							item.ReportDone = true
						}
					}
				}
			}
		}
		result.Items = append(result.Items, item)
	}
	result.OutDir = trustedOutDir
	if trustedOutDir != "" {
		if indexPath, ierr := ResolveContainedPath(trustedOutDir, "INDEX.md"); ierr == nil {
			if werr := writeResearchIndex(indexPath, result.Items); werr == nil {
				result.IndexPath = indexPath
			}
		}
	}
	return result, nil
}

func validateResearchReportPath(allowedOutDir, candidate string) (string, bool) {
	if strings.TrimSpace(allowedOutDir) == "" || strings.TrimSpace(candidate) == "" {
		return "", false
	}
	if strings.ContainsRune(candidate, '\x00') {
		return "", false
	}
	if !strings.EqualFold(filepath.Ext(candidate), ".md") {
		return "", false
	}
	safePath, err := EnsurePathWithin(allowedOutDir, candidate)
	if err != nil {
		return "", false
	}
	if linfo, lerr := os.Lstat(safePath); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	return safePath, true
}

func resolveSafeResearchBriefPath(taskDir, briefPath string) (string, bool) {
	return resolveSafeTaskArtifactPath(taskDir, briefPath)
}

func resolveSafeResearchResultPath(taskDir, resultPath string) (string, bool) {
	return resolveSafeTaskArtifactPath(taskDir, resultPath)
}

func resolveSafeTaskArtifactPath(taskDir, artifactPath string) (string, bool) {
	if strings.TrimSpace(taskDir) == "" || strings.TrimSpace(artifactPath) == "" {
		return "", false
	}
	base := filepath.Join(CanonicalPath(taskDir), ".gemini-task")
	safePath, err := EnsurePathWithin(base, artifactPath)
	if err != nil {
		return "", false
	}
	info, err := os.Lstat(safePath)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return safePath, true
}

func readLimitedRegularFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("不是普通文件")
	}
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

func researchBrief(topic, reportPath, today string) string {
	cleanTopic := strings.ReplaceAll(strings.ReplaceAll(topic, "\r", " "), "\n", " ")
	return fmt.Sprintf(`# 深度调研任务：%s

请使用 Gemini.app 原生网页搜索与浏览能力，针对以下主题做系统、详实、带出处的深度调研：

- 调研主题：%s
- 报告输出路径（绝对路径）：`+"`%s`"+`

## 交付要求
1. 将完整 Markdown 调研报告写入 `+"`%s`"+`，开头包含 YAML frontmatter（topic、date: %s、status）。
2. 包含：核心结论摘要、关键事实与数据对比、多源参考链接（附真实 URL）、行动建议与风险。
3. 写完报告后，在任务目录 result.md 写入 3-5 行精华摘要与报告路径，并在最后一行单独写 DONE。
`, cleanTopic, cleanTopic, reportPath, reportPath, today)
}

func researchSlug(topic string, index int, used map[string]bool) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(topic) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '/' || r == ':' || r == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-.")
	if slug == "" || strings.Contains(slug, "..") {
		slug = fmt.Sprintf("research-%02d", index)
	}
	base := slug
	for n := 1; used[slug]; n++ {
		slug = fmt.Sprintf("%s-%d", base, n)
	}
	used[slug] = true
	return slug
}

func extractResearchReportPath(briefPath string) string {
	if strings.TrimSpace(briefPath) == "" {
		return ""
	}
	raw, err := readLimitedRegularFile(briefPath, maxResearchBriefReadBytes)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.Contains(line, "报告输出路径") {
			continue
		}
		if i := strings.Index(line, "`"); i >= 0 {
			rest := line[i+1:]
			if j := strings.Index(rest, "`"); j > 0 {
				return strings.TrimSpace(rest[:j])
			}
		}
		for _, sep := range []string{"：", ":"} {
			if _, after, ok := strings.Cut(line, sep); ok {
				cand := strings.TrimSpace(strings.Trim(after, "` "))
				if cand != "" {
					return cand
				}
			}
		}
	}
	return ""
}

func extractResearchTopic(briefPath string) string {
	if strings.TrimSpace(briefPath) == "" {
		return ""
	}
	raw, err := readLimitedRegularFile(briefPath, maxResearchBriefReadBytes)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "# 深度调研任务：") {
			return strings.TrimSpace(strings.TrimPrefix(line, "# 深度调研任务："))
		}
	}
	return ""
}

func writeResearchIndex(path string, items []ResearchItem) error {
	var b strings.Builder
	b.WriteString("---\n")
	b.WriteString("date: " + time.Now().Format("2006-01-02") + "\n")
	b.WriteString(fmt.Sprintf("total_topics: %d\n", len(items)))
	b.WriteString("---\n\n")
	b.WriteString("# Research Index (" + time.Now().Format("2006-01-02") + ")\n\n")
	b.WriteString("| # | Topic | Status | Report |\n| :---: | :--- | :---: | :--- |\n")
	for i, item := range items {
		rel := item.ReportPath
		if rel != "" {
			rel = "[" + filepath.Base(rel) + "](./" + filepath.Base(rel) + ")"
		}
		topicCell := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(item.Topic, "|", " "), "\r", " "), "\n", " ")
		b.WriteString(fmt.Sprintf("| %d | %s | %s | %s |\n", i+1, topicCell, item.Status, rel))
	}
	return AtomicWriteFile(path, []byte(b.String()), 0o600)
}
