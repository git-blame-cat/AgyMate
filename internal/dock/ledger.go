package dock

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// SidebarConvPrefix is the strict accessibility identifier prefix for deletable
// Gemini.app sidebar conversations.
const SidebarConvPrefix = "sidebar.conversation."

var convLedgerMu sync.Mutex

// ConvLedgerEntry is one line in <stateDir>/conv_ledger.jsonl.
type ConvLedgerEntry struct {
	ConvID            string `json:"conv_id"`
	TaskID            string `json:"task_id,omitempty"`
	Dir               string `json:"dir,omitempty"`
	Mode              string `json:"mode,omitempty"`
	CreatedAt         string `json:"created_at,omitempty"`
	FinishedAt        string `json:"finished_at,omitempty"`
	Status            string `json:"status,omitempty"`
	Model             string `json:"model,omitempty"`
	OwnedByGeminiDock *bool  `json:"owned_by_geminidock,omitempty"`
}

// ManagedConvRecord is the merged lifecycle view of one managed sidebar conversation.
type ManagedConvRecord struct {
	ConvID     string
	TaskID     string
	Dir        string
	Mode       string
	Status     string
	Model      string
	Owned      bool
	Deleted    bool
	LastActive time.Time
}

// IsValidSidebarConvID returns true iff id is a valid sidebar.conversation.* identifier
// with no whitespace or commas.
func IsValidSidebarConvID(id string) bool {
	if !strings.HasPrefix(id, SidebarConvPrefix) || len(id) <= len(SidebarConvPrefix) {
		return false
	}
	return !strings.ContainsAny(id, ", \t\r\n")
}

// AppendConvLedger atomically appends one JSON line to <stateDir>/conv_ledger.jsonl (0o600).
// Entries whose conv_id does not start with "sidebar.conversation." (or contains whitespace/commas)
// are silently ignored.
func AppendConvLedger(stateDir string, entry ConvLedgerEntry) error {
	cid := strings.TrimSpace(entry.ConvID)
	if !IsValidSidebarConvID(cid) {
		return nil
	}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return nil
	}
	entry.ConvID = cid
	if entry.OwnedByGeminiDock == nil {
		t := true
		entry.OwnedByGeminiDock = &t
	}
	nowISO := time.Now().Format("2006-01-02T15:04:05")
	if strings.EqualFold(strings.TrimSpace(entry.Status), "deleted") {
		if strings.TrimSpace(entry.FinishedAt) == "" {
			entry.FinishedAt = nowISO
		}
	} else if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = nowISO
	}

	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	convLedgerMu.Lock()
	defer convLedgerMu.Unlock()

	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(stateDir, "conv_ledger.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(raw)
	return err
}

type rawLedgerLine struct {
	ConvID                 string `json:"conv_id"`
	ConvIDCamel            string `json:"convId"`
	TaskID                 string `json:"task_id"`
	TaskIDCamel            string `json:"taskId"`
	Dir                    string `json:"dir"`
	Mode                   string `json:"mode"`
	CreatedAt              string `json:"created_at"`
	CreatedAtCamel         string `json:"createdAt"`
	FinishedAt             string `json:"finished_at"`
	FinishedAtCamel        string `json:"finishedAt"`
	Status                 string `json:"status"`
	Model                  string `json:"model"`
	ActualModel            string `json:"actual_model"`
	ModelTier              string `json:"model_tier"`
	OwnedByGeminiDock      *bool  `json:"owned_by_geminidock"`
	OwnedByGeminiDockCamel *bool  `json:"ownedByGeminiDock"`
}

// loadConvLedgerIDs returns the set of valid sidebar conversation IDs already
// present in <stateDir>/conv_ledger.jsonl (ignoring tasks/*.json).
func loadConvLedgerIDs(stateDir string) map[string]bool {
	out := map[string]bool{}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return out
	}
	f, err := os.Open(filepath.Join(stateDir, "conv_ledger.jsonl"))
	if err != nil {
		return out
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var raw rawLedgerLine
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		cid := strings.TrimSpace(firstNonEmptyStr(raw.ConvID, raw.ConvIDCamel))
		if IsValidSidebarConvID(cid) {
			out[cid] = true
		}
	}
	return out
}

// LoadManagedConvs builds the strict whitelist of managed sidebar conversations by merging
// <stateDir>/conv_ledger.jsonl with current <stateDir>/tasks/*.json records.
func LoadManagedConvs(stateDir string) map[string]ManagedConvRecord {
	out := map[string]ManagedConvRecord{}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return out
	}

	// 1. Read conv_ledger.jsonl in chronological order.
	ledgerPath := filepath.Join(stateDir, "conv_ledger.jsonl")
	if f, err := os.Open(ledgerPath); err == nil {
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var raw rawLedgerLine
			if err := json.Unmarshal([]byte(line), &raw); err != nil {
				continue
			}
			cid := strings.TrimSpace(firstNonEmptyStr(raw.ConvID, raw.ConvIDCamel))
			if !IsValidSidebarConvID(cid) {
				continue
			}
			rec, exists := out[cid]
			if !exists {
				rec = ManagedConvRecord{
					ConvID: cid,
					Owned:  true,
				}
			}
			if v := strings.TrimSpace(firstNonEmptyStr(raw.TaskID, raw.TaskIDCamel)); v != "" {
				rec.TaskID = v
			}
			if v := strings.TrimSpace(raw.Dir); v != "" {
				rec.Dir = v
			}
			if v := strings.TrimSpace(raw.Mode); v != "" {
				rec.Mode = v
			}
			if v := strings.TrimSpace(firstNonEmptyStr(raw.Model, raw.ActualModel, raw.ModelTier)); v != "" {
				rec.Model = v
			}
			if raw.OwnedByGeminiDock != nil {
				rec.Owned = *raw.OwnedByGeminiDock
			} else if raw.OwnedByGeminiDockCamel != nil {
				rec.Owned = *raw.OwnedByGeminiDockCamel
			}
			if st := strings.TrimSpace(raw.Status); st != "" {
				rec.Status = st
				rec.Deleted = strings.EqualFold(st, "deleted")
			}
			for _, tsStr := range []string{
				firstNonEmptyStr(raw.CreatedAt, raw.CreatedAtCamel),
				firstNonEmptyStr(raw.FinishedAt, raw.FinishedAtCamel),
			} {
				if ts, ok := parseLedgerTime(tsStr); ok && ts.After(rec.LastActive) {
					rec.LastActive = ts
				}
			}
			out[cid] = rec
		}
		_ = f.Close()
	}

	// 2. Supplement from current tasks/*.json so native tasks recorded before ledger existed are covered.
	tasksDir := filepath.Join(stateDir, "tasks")
	if entries, err := os.ReadDir(tasksDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			path := filepath.Join(tasksDir, ent.Name())
			var st TaskState
			if !ReadJSONFile(path, &st) {
				continue
			}
			cid := strings.TrimSpace(st.ConvID)
			if !IsValidSidebarConvID(cid) {
				continue
			}
			var taskLast time.Time
			for _, tsStr := range []string{st.StartedAt, st.AppCheckedAt, st.FinishedAt} {
				if ts, ok := parseLedgerTime(tsStr); ok && ts.After(taskLast) {
					taskLast = ts
				}
			}
			if st.StartedTS > 0 {
				ts := time.Unix(int64(st.StartedTS), 0)
				if ts.After(taskLast) {
					taskLast = ts
				}
			}
			if taskLast.IsZero() {
				if info, ierr := ent.Info(); ierr == nil {
					taskLast = info.ModTime()
				}
			}

			rec, exists := out[cid]
			if !exists {
				out[cid] = ManagedConvRecord{
					ConvID:     cid,
					TaskID:     st.TaskID,
					Dir:        st.Dir,
					Mode:       firstNonEmptyStr(st.Mode, "task"),
					Status:     st.Status,
					Model:      firstNonEmptyStr(st.ActualModel, st.Model, st.ModelTier),
					Owned:      true,
					Deleted:    false,
					LastActive: taskLast,
				}
				continue
			}
			// Preserve deleted tombstones from conv_ledger.jsonl.
			if rec.TaskID == "" {
				rec.TaskID = st.TaskID
			}
			if rec.Dir == "" {
				rec.Dir = st.Dir
			}
			if rec.Mode == "" {
				rec.Mode = firstNonEmptyStr(st.Mode, "task")
			}
			if rec.Model == "" {
				rec.Model = firstNonEmptyStr(st.ActualModel, st.Model, st.ModelTier)
			}
			if !rec.Deleted && rec.Status == "" {
				rec.Status = st.Status
			}
			if taskLast.After(rec.LastActive) {
				rec.LastActive = taskLast
			}
			out[cid] = rec
		}
	}

	return out
}

func parseLedgerTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
	} {
		var (
			ts  time.Time
			err error
		)
		if layout == time.RFC3339 || layout == time.RFC3339Nano {
			ts, err = time.Parse(layout, s)
		} else {
			ts, err = time.ParseInLocation(layout, s, time.Local)
		}
		if err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}
