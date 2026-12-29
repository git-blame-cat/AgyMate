package dock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func nextUniqueTaskID() string {
	base := time.Now().Format("20060102-150405")
	seq := taskIDSeq.Add(1) % 100
	var rnd [2]byte
	_, _ = rand.Read(rnd[:])
	return fmt.Sprintf("%s-%02d%s", base, seq, hex.EncodeToString(rnd[:]))
}

func createTaskDir(projectDir string) (string, string, error) {
	root := filepath.Join(projectDir, ".gemini-task")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", "", err
	}
	for idx := 0; ; idx++ {
		candidate := nextUniqueTaskID()
		if idx > 0 {
			candidate = fmt.Sprintf("%s-%02d", candidate, idx)
		}
		dir := filepath.Join(root, candidate)
		err := os.Mkdir(dir, 0o700)
		if err == nil {
			return candidate, dir, nil
		}
		if !os.IsExist(err) {
			return "", "", err
		}
	}
}

func touchAliveFile(taskDir string, ts time.Time) {
	p := filepath.Join(taskDir, AliveFilename)
	_ = os.WriteFile(p, []byte(fmt.Sprintf("%.3f\n", float64(ts.UnixNano())/1e9)), 0o600)
}

func latestTaskDirMtime(taskDir string) float64 {
	var latest float64
	if st, err := os.Stat(taskDir); err == nil {
		latest = float64(st.ModTime().UnixNano()) / 1e9
	}
	_ = filepath.WalkDir(taskDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Name() == AliveFilename {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			mt := float64(info.ModTime().UnixNano()) / 1e9
			if mt > latest {
				latest = mt
			}
		}
		return nil
	})
	return latest
}

func saveTaskState(stateFile string, st *TaskState) {
	_ = WriteJSONAtomic(stateFile, st, 0o600)
}

func appendRunHelperOptions(args []string, opts RunOptions) []string {
	if v := strings.TrimSpace(opts.Model); v != "" {
		args = append(args, "--model", v)
	}
	if v := strings.TrimSpace(opts.Mode); v != "" {
		args = append(args, "--mode", v)
	}
	if v := strings.TrimSpace(opts.Tool); v != "" {
		args = append(args, "--tool", v)
	}
	if v := strings.TrimSpace(opts.Notebook); v != "" {
		args = append(args, "--notebook", v)
	}
	if v := strings.TrimSpace(opts.Gem); v != "" {
		args = append(args, "--gem", v)
	}
	for _, ap := range opts.Attachments {
		if v := strings.TrimSpace(ap); v != "" {
			args = append(args, "--attach", v)
		}
	}
	if opts.NewConv {
		args = append(args, "--new-conv")
	}
	return args
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func fileSizeBytes(p string) int64 {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return 0
	}
	return st.Size()
}

func fileMtimeSec(p string) float64 {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return 0
	}
	return float64(st.ModTime().UnixNano()) / 1e9
}

func readActivityFileAt(p string) float64 {
	if p == "" {
		return 0
	}
	var doc struct {
		At float64 `json:"at"`
	}
	if ReadJSONFile(p, &doc) {
		return doc.At
	}
	return 0
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
