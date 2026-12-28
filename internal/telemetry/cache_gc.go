package telemetry

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/realchendahuang/AgyMate/internal/instances"
)

// CacheItem describes one cleanable conversation/brain UUID entry.
type CacheItem struct {
	InstanceID string    `json:"instanceId"`
	Account    string    `json:"account,omitempty"`
	UUID       string    `json:"uuid"`
	Title      string    `json:"title,omitempty"`
	BrainBytes int64     `json:"brainBytes"`
	ConvBytes  int64     `json:"convBytes"`
	TotalBytes int64     `json:"totalBytes"`
	ModTime    time.Time `json:"modTime"`
	Protected  bool      `json:"protected"` // kept by keepCount or active
	GeminiDir  string    `json:"geminiDir"`
}

// CacheSummary summarizes Brain + Conversations disk footprint per instance.
type CacheSummary struct {
	KeepCount   int              `json:"keepCount"`
	TotalBytes  int64            `json:"totalBytes"`
	Reclaimable int64            `json:"reclaimableBytes"`
	Items       []CacheItem      `json:"items"`
	ByInstance  map[string]int64 `json:"byInstance"`
	ByAccount   map[string]int64 `json:"byAccount,omitempty"`
}

// CleanResult reports what was removed during CleanCache.
type CleanResult struct {
	DeletedCount int   `json:"deletedCount"`
	FreedBytes   int64 `json:"freedBytes"`
}

// ScanCache inventories UUID-named brain/ and conversations/ entries across instances.
func (s *Store) ScanCache(instList []instances.Instance, keepCount int, activeIDs map[string]bool) CacheSummary {
	if keepCount < 1 {
		keepCount = 20
	}
	metas, _ := s.getSummaries(instList)

	summary := CacheSummary{
		KeepCount:  keepCount,
		ByInstance: make(map[string]int64),
		ByAccount:  make(map[string]int64),
	}

	seenGDirs := make(map[string]bool)
	for _, inst := range instList {
		acct := strings.TrimSpace(inst.Account)
		for _, gdir := range inst.GeminiDirs {
			cleanGDir := filepath.Clean(gdir)
			if seenGDirs[cleanGDir] {
				continue
			}
			seenGDirs[cleanGDir] = true
			itemMap := make(map[string]*CacheItem)
			ensureItem := func(id string) *CacheItem {
				it := itemMap[id]
				if it == nil {
					title := metas[inst.ID+":"+id].Title
					it = &CacheItem{
						InstanceID: inst.ID,
						Account:    acct,
						UUID:       id,
						Title:      title,
						GeminiDir:  gdir,
					}
					itemMap[id] = it
				}
				return it
			}

			brainDir := filepath.Join(gdir, "brain")
			if ents, err := os.ReadDir(brainDir); err == nil {
				for _, ent := range ents {
					if !ent.IsDir() || !uuidRe.MatchString(ent.Name()) {
						continue
					}
					p := filepath.Join(brainDir, ent.Name())
					sz, mt := dirSizeAndMod(p)
					it := ensureItem(ent.Name())
					it.BrainBytes += sz
					it.TotalBytes += sz
					if mt.After(it.ModTime) {
						it.ModTime = mt
					}
				}
			}

			convDir := filepath.Join(gdir, "conversations")
			if ents, err := os.ReadDir(convDir); err == nil {
				for _, ent := range ents {
					if ent.IsDir() {
						continue
					}
					name := ent.Name()
					id := stripConvExt(name)
					if !uuidRe.MatchString(id) {
						continue
					}
					info, err := ent.Info()
					if err != nil {
						continue
					}
					it := ensureItem(id)
					it.ConvBytes += info.Size()
					it.TotalBytes += info.Size()
					if info.ModTime().After(it.ModTime) {
						it.ModTime = info.ModTime()
					}
				}
			}

			var instItems []CacheItem
			for _, it := range itemMap {
				instItems = append(instItems, *it)
			}
			sort.Slice(instItems, func(i, j int) bool {
				return instItems[i].ModTime.After(instItems[j].ModTime)
			})
			for i := range instItems {
				if i < keepCount || activeIDs[instItems[i].UUID] {
					instItems[i].Protected = true
				} else {
					summary.Reclaimable += instItems[i].TotalBytes
				}
				summary.TotalBytes += instItems[i].TotalBytes
				summary.ByInstance[inst.ID] += instItems[i].TotalBytes
				if acct != "" {
					summary.ByAccount[strings.ToLower(acct)] += instItems[i].TotalBytes
				}
				summary.Items = append(summary.Items, instItems[i])
			}
		}
	}

	sort.Slice(summary.Items, func(i, j int) bool {
		if summary.Items[i].Protected != summary.Items[j].Protected {
			return !summary.Items[i].Protected
		}
		return summary.Items[i].TotalBytes > summary.Items[j].TotalBytes
	})
	return summary
}

// CleanCache directly deletes non-protected UUID caches (no backup files).
func (s *Store) CleanCache(instList []instances.Instance, keepCount int, instFilter string, activeIDs map[string]bool) CleanResult {
	scan := s.ScanCache(instList, keepCount, activeIDs)
	acctByInst, _ := buildAccountLookup(instList)
	var res CleanResult
	var removedDBPaths []string
	for _, it := range scan.Items {
		if it.Protected {
			continue
		}
		if !matchesFilter(it.InstanceID, acctByInst[it.InstanceID], instFilter) {
			continue
		}
		if !uuidRe.MatchString(it.UUID) {
			continue
		}
		var freed int64
		brainTarget := filepath.Join(it.GeminiDir, "brain", it.UUID)
		if info, err := os.Stat(brainTarget); err == nil && info.IsDir() {
			if os.RemoveAll(brainTarget) == nil {
				freed += it.BrainBytes
			}
		}
		convDir := filepath.Join(it.GeminiDir, "conversations")
		dbPath := filepath.Join(convDir, it.UUID+".db")
		dbRemoved := true
		var dbSize int64
		if info, err := os.Stat(dbPath); err == nil {
			dbSize = info.Size()
			if err := os.Remove(dbPath); err != nil {
				dbRemoved = false
			} else {
				freed += dbSize
				removedDBPaths = append(removedDBPaths, dbPath)
			}
		}
		if dbRemoved {
			for _, ext := range []string{".db-wal", ".db-shm", ".pb"} {
				p := filepath.Join(convDir, it.UUID+ext)
				if info, err := os.Stat(p); err == nil {
					if os.Remove(p) == nil {
						freed += info.Size()
					}
				}
			}
		}
		if freed > 0 {
			res.DeletedCount++
			res.FreedBytes += freed
		}
	}
	if len(removedDBPaths) > 0 {
		s.evictDeletedDBs(removedDBPaths)
	}
	return res
}

func (s *Store) evictDeletedDBs(dbPaths []string) {
	s.collectMu.Lock()
	for _, p := range dbPaths {
		delete(s.dbCache, p)
	}
	s.collectMu.Unlock()

	s.detailMu.Lock()
	for k := range s.detailCache {
		for _, p := range dbPaths {
			if strings.HasPrefix(k, p+"\x00") {
				delete(s.detailCache, k)
				break
			}
		}
	}
	s.detailMu.Unlock()

	s.snapMu.Lock()
	s.latestSnap = nil
	s.snapMu.Unlock()
}

func stripConvExt(name string) string {
	for _, ext := range []string{".db-wal", ".db-shm", ".db", ".pb"} {
		if strings.HasSuffix(name, ext) {
			return strings.TrimSuffix(name, ext)
		}
	}
	return ""
}

func dirSizeAndMod(dir string) (int64, time.Time) {
	var total int64
	var latest time.Time
	_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
			if info.ModTime().After(latest) {
				latest = info.ModTime()
			}
		}
		return nil
	})
	return total, latest
}
