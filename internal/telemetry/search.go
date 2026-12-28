package telemetry

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

func buildAccountLookup(instList []instances.Instance) (map[string]string, map[string]string) {
	acctByInst := make(map[string]string, len(instList))
	labelByInst := make(map[string]string, len(instList))
	for _, inst := range instList {
		acctByInst[inst.ID] = strings.TrimSpace(inst.Account)
		labelByInst[inst.ID] = strings.TrimSpace(inst.Label)
	}
	return acctByInst, labelByInst
}

func matchesFilter(instID, account, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" || filter == "all" {
		return true
	}
	if strings.HasPrefix(filter, "acct:") {
		target := strings.TrimSpace(strings.TrimPrefix(filter, "acct:"))
		if target == "" {
			return true
		}
		return account != "" && strings.EqualFold(strings.TrimSpace(account), target)
	}
	return instID == filter
}

func normalizeWorkspacePath(ws string) string {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return ""
	}
	if len(ws) > 1 {
		ws = strings.TrimRight(ws, "/\\")
	}
	return ws
}

func workspaceDisplayName(ws string) string {
	ws = normalizeWorkspacePath(ws)
	if ws == "" {
		return "Unassigned"
	}
	base := filepath.Base(ws)
	if base == "" || base == "." || base == "/" {
		return ws
	}
	return base
}

func resolveEffectiveWorkspace(metas map[string]summaryMeta, instID, cascadeID string) (string, bool) {
	m, ok := metas[instID+":"+cascadeID]
	if !ok {
		return "", false
	}
	isSubagent := strings.TrimSpace(m.ParentID) != ""
	cur := m
	visited := make(map[string]bool, 4)
	for hop := 0; hop < 8; hop++ {
		if ws := normalizeWorkspacePath(cur.Workspace); ws != "" {
			return ws, isSubagent
		}
		pid := strings.TrimSpace(cur.ParentID)
		if pid == "" || visited[pid] {
			break
		}
		visited[pid] = true
		next, exists := metas[instID+":"+pid]
		if !exists {
			break
		}
		cur = next
	}
	return "", isSubagent
}

func matchesWorkspaceFilter(ws, filter string) bool {
	filter = strings.TrimSpace(filter)
	if filter == "" || filter == "all" {
		return true
	}
	normWS := normalizeWorkspacePath(ws)
	if filter == "__unassigned__" {
		return normWS == ""
	}
	return strings.EqualFold(normWS, normalizeWorkspacePath(filter))
}

func csvSafeCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	default:
		return s
	}
}

// ExportCSV renders the telemetry project/model breakdown & recent calls as a UTF-8 BOM CSV.
func (s *Store) ExportCSV(rep TelemetryReport) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Type", "Name/Time", "Instance", "Calls", "InputTokens", "CacheTokens", "OutputTokens", "TotalUSD"})
	for _, ws := range rep.ByWorkspace {
		_ = w.Write([]string{
			"Workspace",
			csvSafeCell(ws.Name),
			csvSafeCell(rep.Instance),
			strconv.Itoa(ws.Calls),
			strconv.FormatInt(ws.Input, 10),
			strconv.FormatInt(ws.Cache, 10),
			strconv.FormatInt(ws.Output, 10),
			fmt.Sprintf("%.4f", ws.TotalUSD),
		})
	}
	for _, m := range rep.ByModel {
		_ = w.Write([]string{
			"Model",
			csvSafeCell(m.ModelName),
			csvSafeCell(rep.Instance),
			strconv.Itoa(m.Calls),
			strconv.FormatInt(m.Input, 10),
			strconv.FormatInt(m.Cache, 10),
			strconv.FormatInt(m.Output, 10),
			fmt.Sprintf("%.4f", m.TotalUSD),
		})
	}
	for _, rc := range rep.RecentCalls {
		_ = w.Write([]string{
			"Call",
			csvSafeCell(strings.TrimSpace(rc.TimeStr + " " + rc.Title)),
			csvSafeCell(rc.InstanceID),
			"1",
			strconv.FormatInt(rc.Input, 10),
			strconv.FormatInt(rc.Cache, 10),
			strconv.FormatInt(rc.Output, 10),
			fmt.Sprintf("%.4f", rc.USD),
		})
	}
	w.Flush()
	return buf.Bytes()
}

// SearchHit represents one matched conversation across instances.
type SearchHit struct {
	InstanceID string `json:"instanceId"`
	Account    string `json:"account,omitempty"`
	CascadeID  string `json:"cascadeId"`
	Title      string `json:"title"`
	Workspace  string `json:"workspace"`
	Status     string `json:"status"`
	StepCount  int    `json:"stepCount"`
	ModifiedAt string `json:"modifiedAt"`
	Snippet    string `json:"snippet,omitempty"`
}

// SearchConversations queries FTS5 (and falls back to LIKE) across all instances'
// conversation_summaries.db in strictly read-only mode.
func (s *Store) SearchConversations(ctx context.Context, instList []instances.Instance, query, instFilter string, limit int) []SearchHit {
	return s.SearchConversationsFiltered(ctx, instList, query, instFilter, "all", limit)
}

// SearchConversationsFiltered queries conversations with optional instance/account and project workspace filtering.
func (s *Store) SearchConversationsFiltered(ctx context.Context, instList []instances.Instance, query, instFilter, workspaceFilter string, limit int) []SearchHit {
	if ctx != nil && ctx.Err() != nil {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	query = strings.TrimSpace(query)
	workspaceFilter = strings.TrimSpace(workspaceFilter)

	// Fast path for empty query: serve directly from mtime-cached immutable summaryMeta
	// instead of reopening every instance's conversation_summaries.db on each request.
	if query == "" {
		metas, _ := s.getSummaries(instList)
		acctByInst, _ := buildAccountLookup(instList)
		allowedInst := make(map[string]bool, len(instList))
		for _, inst := range instList {
			if matchesFilter(inst.ID, acctByInst[inst.ID], instFilter) {
				allowedInst[inst.ID] = true
			}
		}
		var hits []SearchHit
		for _, m := range metas {
			if !allowedInst[m.InstanceID] || strings.TrimSpace(m.ParentID) != "" {
				continue
			}
			if !matchesWorkspaceFilter(m.Workspace, workspaceFilter) {
				continue
			}
			hits = append(hits, SearchHit{
				InstanceID: m.InstanceID,
				Account:    acctByInst[m.InstanceID],
				CascadeID:  m.CascadeID,
				Title:      m.Title,
				Workspace:  m.Workspace,
				Status:     m.Status,
				StepCount:  m.StepCount,
				ModifiedAt: m.ModifiedAt,
			})
		}
		sort.Slice(hits, func(i, j int) bool {
			return hits[i].ModifiedAt > hits[j].ModifiedAt
		})
		if len(hits) > limit {
			hits = hits[:limit]
		}
		return hits
	}

	fetchLimit := limit
	if workspaceFilter != "" && workspaceFilter != "all" {
		fetchLimit = limit * 5
		if fetchLimit < 200 {
			fetchLimit = 200
		}
	}
	var hits []SearchHit
	seen := make(map[string]bool)

	for _, inst := range instList {
		if ctx != nil && ctx.Err() != nil {
			break
		}
		acct := strings.TrimSpace(inst.Account)
		if !matchesFilter(inst.ID, acct, instFilter) {
			continue
		}
		for _, gdir := range inst.GeminiDirs {
			if ctx != nil && ctx.Err() != nil {
				break
			}
			sumDB := filepath.Join(gdir, "conversation_summaries.db")
			if _, err := os.Stat(sumDB); err != nil {
				continue
			}
			con, err := openReadOnlySQLite(sumDB)
			if err != nil {
				continue
			}

			ftsQuery := sanitizeFTS5Query(query)
			snipMap := make(map[string]string)
			var matchedIDs []string
			if ftsQuery != "" {
				rows, err := con.QueryContext(ctx,
					`SELECT conversation_id, snippet(conversations_fts, 13, '', '', '...', 18)
					 FROM conversations_fts
					 WHERE conversations_fts MATCH ?
					 ORDER BY last_modified_time DESC LIMIT ?`, ftsQuery, fetchLimit*2)
				if err == nil {
					for rows.Next() {
						var cid, snip string
						if rows.Scan(&cid, &snip) == nil {
							if _, exists := snipMap[cid]; !exists {
								snipMap[cid] = strings.TrimSpace(snip)
								matchedIDs = append(matchedIDs, cid)
							}
						}
					}
					rows.Close()
				}
			}

			// Fallback LIKE search on title / workspace_uris (matching top-level conversations only)
			escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
			likePattern := "%" + escaped + "%"
			lrows, err := con.QueryContext(ctx,
				`SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''), COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, '')
				 FROM conversation_summaries
				 WHERE COALESCE(parent_conversation_id, '') = '' AND (title LIKE ? ESCAPE '\' OR workspace_uris LIKE ? ESCAPE '\')
				 ORDER BY last_modified_time DESC LIMIT ?`, likePattern, likePattern, fetchLimit)
			if err == nil {
				for lrows.Next() {
					var h SearchHit
					var ws string
					if lrows.Scan(&h.CascadeID, &h.Title, &ws, &h.Status, &h.StepCount, &h.ModifiedAt) == nil {
						cleanWS := cleanWorkspaceURI(ws)
						if !matchesWorkspaceFilter(cleanWS, workspaceFilter) {
							continue
						}
						key := inst.ID + ":" + h.CascadeID
						if seen[key] {
							continue
						}
						seen[key] = true
						h.InstanceID = inst.ID
						h.Account = acct
						h.Workspace = cleanWS
						h.Snippet = snipMap[h.CascadeID]
						hits = append(hits, h)
					}
				}
				lrows.Close()
			}

			// Batch-fetch FTS-matched summaries via IN (...) instead of N+1 per-row queries.
			unseenIDs := make([]string, 0, len(matchedIDs))
			for _, cid := range matchedIDs {
				if !seen[inst.ID+":"+cid] {
					unseenIDs = append(unseenIDs, cid)
				}
			}
			const batchSize = 200
			for start := 0; start < len(unseenIDs); start += batchSize {
				end := start + batchSize
				if end > len(unseenIDs) {
					end = len(unseenIDs)
				}
				batch := unseenIDs[start:end]
				placeholders := strings.TrimSuffix(strings.Repeat("?,", len(batch)), ",")
				args := make([]any, len(batch))
				for i, cid := range batch {
					args[i] = cid
				}
				brows, berr := con.QueryContext(ctx,
					`SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''), COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, ''), COALESCE(parent_conversation_id, '')
					 FROM conversation_summaries WHERE conversation_id IN (`+placeholders+`)`, args...)
				if berr != nil {
					continue
				}
				for brows.Next() {
					var h SearchHit
					var ws, pid string
					if brows.Scan(&h.CascadeID, &h.Title, &ws, &h.Status, &h.StepCount, &h.ModifiedAt, &pid) == nil && pid == "" {
						cleanWS := cleanWorkspaceURI(ws)
						if !matchesWorkspaceFilter(cleanWS, workspaceFilter) {
							continue
						}
						key := inst.ID + ":" + h.CascadeID
						if seen[key] {
							continue
						}
						seen[key] = true
						h.InstanceID = inst.ID
						h.Account = acct
						h.Workspace = cleanWS
						h.Snippet = snipMap[h.CascadeID]
						hits = append(hits, h)
					}
				}
				brows.Close()
			}
			con.Close()
		}
	}

	sort.Slice(hits, func(i, j int) bool {
		return hits[i].ModifiedAt > hits[j].ModifiedAt
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func sanitizeFTS5Query(q string) string {
	terms := strings.Fields(q)
	if len(terms) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(terms))
	for _, t := range terms {
		t = strings.ReplaceAll(t, `"`, ``)
		if t != "" {
			quoted = append(quoted, `"`+t+`"`)
		}
	}
	return strings.Join(quoted, " ")
}

// CheckStepWaitingApproval inspects the newest step row of a conversation DB (read-only)
// to tell whether the agent is paused waiting for user permission / question answer.
func CheckStepWaitingApproval(geminiDirs []string, cascadeID string) bool {
	if !uuidRe.MatchString(cascadeID) {
		return false
	}
	for _, gdir := range geminiDirs {
		dbPath := filepath.Join(gdir, "conversations", cascadeID+".db")
		if _, err := os.Stat(dbPath); err != nil {
			continue
		}
		con, err := openReadOnlySQLite(dbPath)
		if err != nil {
			continue
		}
		var perms, meta []byte
		err = con.QueryRow(`SELECT permissions, metadata FROM steps ORDER BY idx DESC LIMIT 1`).Scan(&perms, &meta)
		con.Close()
		if err == nil {
			if len(perms) > 0 {
				return true
			}
			if len(meta) > 0 {
				md := parseProtoDict(meta)
				if b4 := md.firstBytes(4); len(b4) > 0 {
					tc := parseProtoDict(b4)
					if strings.EqualFold(strings.TrimSpace(tc.firstString(2)), "ask_question") {
						return true
					}
				}
			}
		}
	}
	return false
}
