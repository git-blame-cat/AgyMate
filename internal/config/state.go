package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// QuotaPoint stores one historical quota reading for runway estimation.
type QuotaPoint struct {
	TS        int64   `json:"ts"`        // Unix seconds
	Remaining float64 `json:"remaining"` // 0.0 - 1.0
	ResetTS   int64   `json:"resetTs"`   // Unix seconds of resetTime
}

// CachedBucket persists one quota bucket snapshot for offline account display.
type CachedBucket struct {
	GroupName         string  `json:"groupName"`
	BucketID          string  `json:"bucketId"`
	DisplayName       string  `json:"displayName"`
	Description       string  `json:"description,omitempty"`
	Window            string  `json:"window"`
	Disabled          bool    `json:"disabled,omitempty"`
	RemainingFraction float64 `json:"remainingFraction"`
	RemainingPct      float64 `json:"remainingPct"`
	ResetTime         string  `json:"resetTime"`
	ResetUnix         int64   `json:"resetUnix"`
}

// CachedAccountState persists an account's latest subscription tier and quota buckets.
type CachedAccountState struct {
	Email     string         `json:"email"`
	UserName  string         `json:"userName,omitempty"`
	PlanName  string         `json:"planName,omitempty"`
	TierID    string         `json:"tierId,omitempty"`
	Buckets   []CachedBucket `json:"buckets,omitempty"`
	UpdatedAt int64          `json:"updatedAt"`
}

// PersistentState stores 14-day quota samples keyed by "<instanceId>:<bucketId>",
// alert dedup keys, last-known account quota snapshots, and Colab visibility flags.
type PersistentState struct {
	mu                  sync.Mutex
	saveMu              sync.Mutex
	dirty               bool
	path                string
	QuotaHistory        map[string][]QuotaPoint       `json:"quotaHistory"`
	LowQuotaSent        map[string]int64              `json:"lowQuotaSent"`
	QuotaLowSeen        map[string]int64              `json:"quotaLowSeen,omitempty"`
	QuotaRefillSent     map[string]int64              `json:"quotaRefillSent,omitempty"`
	AccountCache        map[string]CachedAccountState `json:"accountCache,omitempty"`
	InstanceAccounts    map[string]string             `json:"instanceAccounts,omitempty"`
	HiddenColabAccounts map[string]bool               `json:"hiddenColabAccounts,omitempty"`

	// HostAppVersion is the last installed Antigravity bundle version AgyMate observed.
	// A change between polls means the official client auto-updated, which restarts the
	// main window and kills every isolated profile window sharing the same bundle.
	HostAppVersion   string `json:"hostAppVersion,omitempty"`
	HostAppVersionAt int64  `json:"hostAppVersionAt,omitempty"`
	// ProfileSnapshot is the set of isolated profiles that were running at the last poll,
	// used to restore the user's window set after an automatic update.
	ProfileSnapshot   []string `json:"profileSnapshot,omitempty"`
	ProfileSnapshotAt int64    `json:"profileSnapshotAt,omitempty"`
	// VersionUpdate* records the most recent detected client update and the profile set
	// that was running just before it, so the dashboard can offer a one-click resume.
	VersionUpdateFrom   string   `json:"versionUpdateFrom,omitempty"`
	VersionUpdateTo     string   `json:"versionUpdateTo,omitempty"`
	VersionUpdateAt     int64    `json:"versionUpdateAt,omitempty"`
	VersionUpdateAckAt  int64    `json:"versionUpdateAckAt,omitempty"`
	VersionUpdateResume []string `json:"versionUpdateResume,omitempty"`
}

// LoadState opens or initializes the persistent state file.
func LoadState(path string) *PersistentState {
	if path == "" {
		path = StatePath()
	}
	s := &PersistentState{
		path:                path,
		QuotaHistory:        make(map[string][]QuotaPoint),
		LowQuotaSent:        make(map[string]int64),
		QuotaLowSeen:        make(map[string]int64),
		QuotaRefillSent:     make(map[string]int64),
		AccountCache:        make(map[string]CachedAccountState),
		InstanceAccounts:    make(map[string]string),
		HiddenColabAccounts: make(map[string]bool),
	}
	data, err := os.ReadFile(path)
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		if uerr := json.Unmarshal(data, s); uerr != nil {
			backupPath := fmt.Sprintf("%s.corrupt.%d", path, time.Now().Unix())
			if werr := WriteBytesAtomic(backupPath, data, 0o600); werr != nil {
				fmt.Fprintf(os.Stderr, "[agymate] warning: failed to parse state %s (%v) and failed to write backup %s: %v\n", path, uerr, backupPath, werr)
			} else {
				fmt.Fprintf(os.Stderr, "[agymate] warning: failed to parse state %s (%v); preserved corrupt copy at %s\n", path, uerr, backupPath)
			}
			s.QuotaHistory = make(map[string][]QuotaPoint)
			s.LowQuotaSent = make(map[string]int64)
			s.QuotaLowSeen = make(map[string]int64)
			s.QuotaRefillSent = make(map[string]int64)
			s.AccountCache = make(map[string]CachedAccountState)
			s.InstanceAccounts = make(map[string]string)
			s.HiddenColabAccounts = make(map[string]bool)
		}
	}
	if s.QuotaHistory == nil {
		s.QuotaHistory = make(map[string][]QuotaPoint)
	}
	if s.LowQuotaSent == nil {
		s.LowQuotaSent = make(map[string]int64)
	}
	if s.QuotaLowSeen == nil {
		s.QuotaLowSeen = make(map[string]int64)
	}
	if s.QuotaRefillSent == nil {
		s.QuotaRefillSent = make(map[string]int64)
	}
	if s.AccountCache == nil {
		s.AccountCache = make(map[string]CachedAccountState)
	}
	if s.InstanceAccounts == nil {
		s.InstanceAccounts = make(map[string]string)
	}
	if s.HiddenColabAccounts == nil {
		s.HiddenColabAccounts = make(map[string]bool)
	}
	return s
}

func sameResetWindow(a, b int64) bool {
	return a == b || (a > 0 && b > 0 && abs64(a-b) <= 60)
}

func sameQuotaState(a, b QuotaPoint) bool {
	if a.Remaining != b.Remaining {
		return false
	}
	if a.Remaining >= 0.999 {
		// Upstream servers slide resetTime = now + window while quota is idle at 100%.
		return true
	}
	return sameResetWindow(a.ResetTS, b.ResetTS)
}

func compactQuotaPoints(pts []QuotaPoint, nowUnix int64) []QuotaPoint {
	if len(pts) == 0 {
		return nil
	}
	cutoff14d := nowUnix - 14*86400
	cutoff24h := nowUnix - 86400
	cutoff2h := nowUnix - 2*3600
	pruned := make([]QuotaPoint, 0, min(len(pts), 256))
	var lastBucket int64 = -1
	var prevReset int64
	var prevRemaining float64
	for _, pt := range pts {
		if pt.TS < cutoff14d {
			continue
		}
		isReset := prevReset > 0 && pt.ResetTS > prevReset+60 && !(prevRemaining >= 0.999 && pt.Remaining >= 0.999)
		prevReset = pt.ResetTS
		prevRemaining = pt.Remaining

		if pt.TS >= cutoff2h {
			if m := len(pruned); m > 0 && !isReset {
				prev := pruned[m-1]
				if sameQuotaState(prev, pt) && pt.TS-prev.TS < 300 {
					continue
				}
			}
			pruned = append(pruned, pt)
			continue
		}

		bucketSec := int64(3600)
		if pt.TS >= cutoff24h {
			bucketSec = 900
		}
		bucket := pt.TS / bucketSec

		m := len(pruned)
		sameAsLast := m > 0 && sameQuotaState(pruned[m-1], pt)
		if !isReset && sameAsLast {
			if m >= 2 && pruned[m-2].TS < cutoff2h && sameQuotaState(pruned[m-2], pt) {
				pruned[m-1].TS = pt.TS
				pruned[m-1].ResetTS = pt.ResetTS
				lastBucket = bucket
				continue
			}
			if bucket != lastBucket {
				lastBucket = bucket
				pruned = append(pruned, pt)
			}
			continue
		}

		if isReset || !sameAsLast || bucket != lastBucket {
			lastBucket = bucket
			pruned = append(pruned, pt)
		}
	}
	if len(pruned) == 0 {
		return nil
	}
	return pruned
}

func quotaPointsEqual(a, b []QuotaPoint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// CompactQuotaHistory prunes expired (>14d) and downsamples legacy bloated quota histories
// across all keys (including offline or deleted instances). Returns true if any entry changed.
func (s *PersistentState) CompactQuotaHistory(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.QuotaHistory) == 0 {
		return false
	}
	nowUnix := now.Unix()
	changed := false
	for k, pts := range s.QuotaHistory {
		pruned := compactQuotaPoints(pts, nowUnix)
		if len(pruned) == 0 {
			delete(s.QuotaHistory, k)
			changed = true
			continue
		}
		if !quotaPointsEqual(pts, pruned) {
			s.QuotaHistory[k] = pruned
			changed = true
		}
	}
	if changed {
		s.dirty = true
	}
	return changed
}

// RecordQuota appends a quota observation with 14-day retention:
// - within the past 2 hours (runway window): records all changes and 5-minute idle heartbeats
// - 2h..24h: 15-minute downsampling with flat-plateau collapsing
// - 24h..14d: 1-hour downsampling with flat-plateau collapsing and reset transition preservation
func (s *PersistentState) RecordQuota(key string, remaining float64, resetTS int64, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.QuotaHistory == nil {
		s.QuotaHistory = make(map[string][]QuotaPoint)
	}
	nowUnix := now.Unix()
	pts := s.QuotaHistory[key]
	appendNeeded := true
	if n := len(pts); n > 0 {
		last := pts[n-1]
		cur := QuotaPoint{TS: nowUnix, Remaining: remaining, ResetTS: resetTS}
		sameVal := sameQuotaState(last, cur)
		if sameVal && nowUnix-last.TS < 300 {
			// Fast path: skip redundant unchanged samples unless legacy history needs compaction.
			if n <= 300 {
				return
			}
			appendNeeded = false
		} else if last.TS == nowUnix {
			pts[n-1] = QuotaPoint{
				TS:        nowUnix,
				Remaining: remaining,
				ResetTS:   resetTS,
			}
			appendNeeded = false
		}
	}
	if appendNeeded {
		pts = append(pts, QuotaPoint{
			TS:        nowUnix,
			Remaining: remaining,
			ResetTS:   resetTS,
		})
	}

	s.QuotaHistory[key] = compactQuotaPoints(pts, nowUnix)
	s.dirty = true
}

// RunwayEstimate describes burn rate, adaptive exhaustion ETA, and safe pacing budget.
type RunwayEstimate struct {
	BurnPctPerHour      float64 `json:"burnPctPerHour"`
	HoursUntilEmpty     float64 `json:"hoursUntilEmpty"` // -1 if idle/not burning
	ExhaustsBeforeReset bool    `json:"exhaustsBeforeReset"`
	MinutesUntilEmpty   int     `json:"minutesUntilEmpty,omitempty"`
	ExhaustAtUnix       int64   `json:"exhaustAtUnix,omitempty"`
	SafeBurnPctPerHour  float64 `json:"safeBurnPctPerHour,omitempty"`
	PaceRatio           float64 `json:"paceRatio,omitempty"`
}

// EstimateRunway computes an adaptive burn rate blending recent sprint (20-30m) and cycle
// history (up to 2h), plus exhaustion ETA and safe-pace budget until reset.
func (s *PersistentState) EstimateRunway(key string, currentRemaining float64, resetTS int64, now time.Time) RunwayEstimate {
	s.mu.Lock()
	defer s.mu.Unlock()

	nowUnix := now.Unix()
	var safeBurn float64
	if currentRemaining > 0 && resetTS > nowUnix {
		hoursToReset := float64(resetTS-nowUnix) / 3600.0
		if hoursToReset >= 1.0/60.0 {
			safeBurn = math.Round(((currentRemaining*100.0)/hoursToReset)*100) / 100
		}
	}

	pts := s.QuotaHistory[key]
	if len(pts) < 2 || currentRemaining <= 0 {
		return RunwayEstimate{
			HoursUntilEmpty:    -1,
			SafeBurnPctPerHour: safeBurn,
		}
	}

	windowStart := nowUnix - 2*3600
	sprintStart := nowUnix - 30*60

	// Filter to points within the trailing 2h in the same reset cycle after any refill jump.
	var valid []QuotaPoint
	for i := range pts {
		pt := pts[i]
		if pt.TS < windowStart || pt.TS > nowUnix {
			continue
		}
		if resetTS > 0 && pt.ResetTS > 0 && abs64(pt.ResetTS-resetTS) > 120 {
			continue
		}
		if pt.Remaining+0.005 < currentRemaining {
			valid = valid[:0]
			continue
		}
		valid = append(valid, pt)
	}
	if len(valid) == 0 {
		return RunwayEstimate{
			HoursUntilEmpty:    -1,
			SafeBurnPctPerHour: safeBurn,
		}
	}

	// Cycle burn rate: start from the last point of any leading flat plateau so prior idle
	// time does not dilute active consumption, falling back to the earliest valid sample.
	cycleIdx := 0
	for cycleIdx+1 < len(valid) && valid[cycleIdx+1].Remaining >= valid[cycleIdx].Remaining-0.0005 && nowUnix-valid[cycleIdx+1].TS >= 120 {
		cycleIdx++
	}
	var cycleRate float64
	if dt := nowUnix - valid[cycleIdx].TS; dt >= 120 {
		if drop := valid[cycleIdx].Remaining - currentRemaining; drop > 0.0005 {
			r := (drop * 100.0) / (float64(dt) / 3600.0)
			if r > 0.01 {
				cycleRate = r
			}
		}
	}
	// Fallback to absolute earliest valid sample if leading plateau trimming left too short a span.
	if cycleRate <= 0 && cycleIdx > 0 {
		if dt := nowUnix - valid[0].TS; dt >= 120 {
			if drop := valid[0].Remaining - currentRemaining; drop > 0.0005 {
				r := (drop * 100.0) / (float64(dt) / 3600.0)
				if r > 0.01 {
					cycleRate = r
				}
			}
		}
	}

	// Recent sprint rate (last 20-30 minutes).
	var sprintRate float64
	for i := range valid {
		if valid[i].TS >= sprintStart {
			if dt := nowUnix - valid[i].TS; dt >= 120 {
				if drop := valid[i].Remaining - currentRemaining; drop > 0.0005 {
					r := (drop * 100.0) / (float64(dt) / 3600.0)
					if r > 0.01 {
						sprintRate = r
					}
				}
			}
			break
		}
	}

	var burnPctPerHour float64
	switch {
	case sprintRate > 0.01 && cycleRate > 0.01:
		if sprintRate > cycleRate {
			burnPctPerHour = 0.70*sprintRate + 0.30*cycleRate
		} else {
			burnPctPerHour = 0.50*sprintRate + 0.50*cycleRate
		}
	case sprintRate > 0.01:
		burnPctPerHour = sprintRate
	default:
		burnPctPerHour = cycleRate
	}

	if burnPctPerHour <= 0.01 {
		return RunwayEstimate{
			HoursUntilEmpty:    -1,
			SafeBurnPctPerHour: safeBurn,
		}
	}

	hoursUntilEmpty := (currentRemaining * 100.0) / burnPctPerHour
	minsUntilEmpty := int(math.Round(hoursUntilEmpty * 60.0))
	if minsUntilEmpty < 1 {
		minsUntilEmpty = 1
	}
	exhaustAtUnix := nowUnix + int64(minsUntilEmpty)*60
	exhausts := resetTS > nowUnix && hoursUntilEmpty < float64(resetTS-nowUnix)/3600.0
	var paceRatio float64
	if safeBurn > 0.01 {
		paceRatio = math.Round((burnPctPerHour/safeBurn)*100) / 100
	}
	return RunwayEstimate{
		BurnPctPerHour:      burnPctPerHour,
		HoursUntilEmpty:     hoursUntilEmpty,
		ExhaustsBeforeReset: exhausts,
		MinutesUntilEmpty:   minsUntilEmpty,
		ExhaustAtUnix:       exhaustAtUnix,
		SafeBurnPctPerHour:  safeBurn,
		PaceRatio:           paceRatio,
	}
}

// ShouldNotifyLowQuota marks low-quota alerts once per reset window.
func (s *PersistentState) ShouldNotifyLowQuota(key string, resetTS int64, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.LowQuotaSent == nil {
		s.LowQuotaSent = make(map[string]int64)
	}
	prev, ok := s.LowQuotaSent[key]
	if ok && (prev == resetTS || (resetTS == 0 && now.Unix()-prev < 3600)) {
		return false
	}
	if resetTS > 0 {
		s.LowQuotaSent[key] = resetTS
	} else {
		s.LowQuotaSent[key] = now.Unix()
	}
	s.dirty = true
	return true
}

// EvaluateQuotaRefill tracks when a bucket drops into low/exhausted territory and returns true
// once when that bucket recovers to healthy capacity (>= 80%).
func (s *PersistentState) EvaluateQuotaRefill(key string, remainingPct float64, warnPct int, resetTS int64, now time.Time) bool {
	if key == "" {
		return false
	}
	if warnPct <= 0 {
		warnPct = 20
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.QuotaLowSeen == nil {
		s.QuotaLowSeen = make(map[string]int64)
	}
	if s.QuotaRefillSent == nil {
		s.QuotaRefillSent = make(map[string]int64)
	}

	lowThreshold := float64(warnPct)
	if remainingPct <= lowThreshold {
		prev, hasPrev := s.QuotaLowSeen[key]
		if resetTS > 0 {
			if !hasPrev || prev != resetTS {
				s.QuotaLowSeen[key] = resetTS
				s.dirty = true
			}
		} else if !hasPrev {
			s.QuotaLowSeen[key] = now.Unix()
			s.dirty = true
		}
		return false
	}

	if remainingPct < 80.0 {
		return false
	}

	if _, wasLow := s.QuotaLowSeen[key]; !wasLow {
		return false
	}
	delete(s.QuotaLowSeen, key)
	s.dirty = true

	prevSent, sentOK := s.QuotaRefillSent[key]
	if sentOK {
		if resetTS > 0 && prevSent == resetTS {
			return false
		}
		if resetTS == 0 && now.Unix()-prevSent < 3600 {
			return false
		}
	}
	if resetTS > 0 {
		s.QuotaRefillSent[key] = resetTS
	} else {
		s.QuotaRefillSent[key] = now.Unix()
	}
	return true
}

const accountSnapshotHeartbeatSec = 900 // 15m idle heartbeat to avoid 60s fsync churn

func cachedBucketsSemanticallyEqual(a, b []CachedBucket) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.GroupName != y.GroupName ||
			x.BucketID != y.BucketID ||
			x.DisplayName != y.DisplayName ||
			x.Description != y.Description ||
			x.Window != y.Window ||
			x.Disabled != y.Disabled ||
			x.RemainingFraction != y.RemainingFraction ||
			x.RemainingPct != y.RemainingPct {
			return false
		}
		if x.RemainingFraction >= 0.999 && y.RemainingFraction >= 0.999 {
			// Upstream slides resetTime every poll while idle at 100%.
			continue
		}
		if !sameResetWindow(x.ResetUnix, y.ResetUnix) {
			return false
		}
	}
	return true
}

// RecordAccountSnapshot persists an account's latest subscription tier, quota buckets,
// and its mapping from instID so offline instances retain identity and cached quotas.
// It marks state dirty only when semantic fields change or the 15m heartbeat elapses,
// avoiding idle 60-second SSD fsync churn.
func (s *PersistentState) RecordAccountSnapshot(instID string, snap CachedAccountState) {
	email := strings.TrimSpace(snap.Email)
	if email == "" {
		return
	}
	lower := strings.ToLower(email)

	cp := CachedAccountState{
		Email:     email,
		UserName:  snap.UserName,
		PlanName:  snap.PlanName,
		TierID:    snap.TierID,
		UpdatedAt: snap.UpdatedAt,
	}
	if len(snap.Buckets) > 0 {
		cp.Buckets = append([]CachedBucket(nil), snap.Buckets...)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.InstanceAccounts == nil {
		s.InstanceAccounts = make(map[string]string)
	}
	if s.AccountCache == nil {
		s.AccountCache = make(map[string]CachedAccountState)
	}
	instChanged := false
	if instID != "" && s.InstanceAccounts[instID] != email {
		s.InstanceAccounts[instID] = email
		instChanged = true
	}
	prev, hadPrev := s.AccountCache[lower]
	if hadPrev {
		if cp.UserName == "" {
			cp.UserName = prev.UserName
		}
		if cp.PlanName == "" {
			cp.PlanName = prev.PlanName
			if cp.TierID == "" {
				cp.TierID = prev.TierID
			}
		}
		if len(cp.Buckets) == 0 && len(prev.Buckets) > 0 {
			cp.Buckets = append([]CachedBucket(nil), prev.Buckets...)
		}
		sameMeta := prev.Email == cp.Email &&
			prev.UserName == cp.UserName &&
			prev.PlanName == cp.PlanName &&
			prev.TierID == cp.TierID
		if !instChanged && sameMeta && cachedBucketsSemanticallyEqual(prev.Buckets, cp.Buckets) {
			if cp.UpdatedAt-prev.UpdatedAt < accountSnapshotHeartbeatSec {
				return
			}
		}
	}
	s.AccountCache[lower] = cp
	s.dirty = true
}

// GetAccountSnapshot returns a cloned cached snapshot for email, rolling over any quota
// bucket whose ResetUnix has already passed relative to now.
func (s *PersistentState) GetAccountSnapshot(email string, now time.Time) (CachedAccountState, bool) {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "" {
		return CachedAccountState{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	snap, ok := s.AccountCache[lower]
	if !ok {
		return CachedAccountState{}, false
	}
	return cloneAndRolloverCachedAccount(snap, now.Unix()), true
}

// AllAccountSnapshots returns a copy of all cached account snapshots with reset rollover applied.
func (s *PersistentState) AllAccountSnapshots(now time.Time) map[string]CachedAccountState {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowUnix := now.Unix()
	out := make(map[string]CachedAccountState, len(s.AccountCache))
	for k, v := range s.AccountCache {
		out[k] = cloneAndRolloverCachedAccount(v, nowUnix)
	}
	return out
}

// LastInstanceAccount returns the last known Google account email associated with instID.
func (s *PersistentState) LastInstanceAccount(instID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.InstanceAccounts[instID]
}

// LastHostAppVersion returns the last observed official Antigravity bundle version.
func (s *PersistentState) LastHostAppVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.HostAppVersion
}

// NoteHostAppVersion records the installed Antigravity version and the set of isolated
// profiles that are running right now. When the version differs from the previous poll,
// it preserves the previous running set as the post-update resume candidates and reports
// (changed=true, previousVersion). The very first observation only seeds the baseline.
func (s *PersistentState) NoteHostAppVersion(version string, runningProfiles []string, now time.Time) (changed bool, previous string) {
	version = strings.TrimSpace(version)
	if version == "" {
		return false, ""
	}
	nextSnapshot := normalizeInstanceIDs(runningProfiles)

	s.mu.Lock()
	defer s.mu.Unlock()

	previous = s.HostAppVersion
	changed = previous != "" && previous != version

	if changed {
		// The poll that observes the new version runs after the updater killed all
		// profile windows, so `nextSnapshot` is usually empty. Keep the pre-update set.
		s.VersionUpdateFrom = previous
		s.VersionUpdateTo = version
		s.VersionUpdateAt = now.Unix()
		s.VersionUpdateAckAt = 0
		s.VersionUpdateResume = append([]string(nil), s.ProfileSnapshot...)
		s.dirty = true
	}

	if previous != version {
		s.HostAppVersion = version
		s.HostAppVersionAt = now.Unix()
		s.dirty = true
	}

	if !changed && !sameInstanceIDs(s.ProfileSnapshot, nextSnapshot) {
		s.ProfileSnapshot = nextSnapshot
		s.ProfileSnapshotAt = now.Unix()
		s.dirty = true
	}
	return changed, previous
}

// VersionUpdate describes the most recent detected Antigravity auto-update.
type VersionUpdate struct {
	From             string   `json:"from,omitempty"`
	To               string   `json:"to,omitempty"`
	DetectedAt       int64    `json:"detectedAt,omitempty"`
	AckedAt          int64    `json:"ackedAt,omitempty"`
	ResumeCandidates []string `json:"resumeCandidates,omitempty"`
}

// VersionUpdate returns the last detected client update. The second return value is
// false when no update has been observed yet.
func (s *PersistentState) VersionUpdate() (VersionUpdate, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.VersionUpdateAt == 0 || s.VersionUpdateTo == "" {
		return VersionUpdate{}, false
	}
	return VersionUpdate{
		From:             s.VersionUpdateFrom,
		To:               s.VersionUpdateTo,
		DetectedAt:       s.VersionUpdateAt,
		AckedAt:          s.VersionUpdateAckAt,
		ResumeCandidates: append([]string(nil), s.VersionUpdateResume...),
	}, true
}

// AckVersionUpdate marks the detected update as handled so the dashboard stops offering
// the resume/sync banner. The resume candidate list is cleared as well.
func (s *PersistentState) AckVersionUpdate(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.VersionUpdateAt == 0 {
		return
	}
	s.VersionUpdateAckAt = now.Unix()
	s.VersionUpdateResume = nil
	s.dirty = true
}

func normalizeInstanceIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func isSortedUniqueIDs(ids []string) bool {
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			return false
		}
	}
	return true
}

func sameInstanceIDs(a, b []string) bool {
	if len(a) == len(b) && isSortedUniqueIDs(a) && isSortedUniqueIDs(b) {
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	na, nb := normalizeInstanceIDs(a), normalizeInstanceIDs(b)
	if len(na) != len(nb) {
		return false
	}
	for i := range na {
		if na[i] != nb[i] {
			return false
		}
	}
	return true
}

// BucketTrendPct returns a chronologically ordered slice of downsampled remaining % points (0..100) for bucketKey.
func (s *PersistentState) BucketTrendPct(bucketKey string, maxPoints int) []float64 {
	if maxPoints <= 0 {
		maxPoints = 24
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pts := s.QuotaHistory[bucketKey]
	if len(pts) == 0 {
		return nil
	}
	sampled := downsampleQuotaPoints(pts, maxPoints)
	out := make([]float64, 0, len(sampled))
	for _, pt := range sampled {
		pct := pt.Remaining * 100.0
		if pct < 0 {
			pct = 0
		} else if pct > 100 {
			pct = 100
		}
		out = append(out, float64(int(pct*10+0.5))/10.0)
	}
	return out
}

// QuotaSeries returns downsampled historical quota samples grouped by bucket key (optionally filtered by prefix).
func (s *PersistentState) QuotaSeries(prefix string, maxPoints int) map[string][]QuotaPoint {
	if maxPoints <= 0 {
		maxPoints = 72
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]QuotaPoint)
	for k, pts := range s.QuotaHistory {
		if prefix != "" && !strings.HasPrefix(k, prefix) {
			continue
		}
		if len(pts) == 0 {
			continue
		}
		out[k] = downsampleQuotaPoints(pts, maxPoints)
	}
	return out
}

func downsampleQuotaPoints(pts []QuotaPoint, maxPoints int) []QuotaPoint {
	if len(pts) <= maxPoints || maxPoints < 2 {
		cp := make([]QuotaPoint, len(pts))
		copy(cp, pts)
		return cp
	}
	out := make([]QuotaPoint, 0, maxPoints)
	lastIdx := len(pts) - 1
	for i := 0; i < maxPoints; i++ {
		idx := i * lastIdx / (maxPoints - 1)
		out = append(out, pts[idx])
	}
	return out
}

// SetColabHidden records whether a non-OAuth (colab-safe) Colab account was hidden by the user.
func (s *PersistentState) SetColabHidden(email string, hidden bool) {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.HiddenColabAccounts == nil {
		s.HiddenColabAccounts = make(map[string]bool)
	}
	if hidden {
		if !s.HiddenColabAccounts[lower] {
			s.HiddenColabAccounts[lower] = true
			s.dirty = true
		}
	} else {
		if s.HiddenColabAccounts[lower] {
			delete(s.HiddenColabAccounts, lower)
			s.dirty = true
		}
	}
}

// IsColabHidden reports whether email was marked hidden from the Colab pool.
func (s *PersistentState) IsColabHidden(email string) bool {
	lower := strings.ToLower(strings.TrimSpace(email))
	if lower == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.HiddenColabAccounts[lower]
}

func cloneAndRolloverCachedAccount(src CachedAccountState, nowUnix int64) CachedAccountState {
	dst := src
	if len(src.Buckets) > 0 {
		dst.Buckets = make([]CachedBucket, len(src.Buckets))
		for i, b := range src.Buckets {
			if b.ResetUnix > 0 && nowUnix >= b.ResetUnix {
				b.RemainingFraction = 1.0
				b.RemainingPct = 100.0
				b.ResetTime = ""
				b.ResetUnix = 0
			}
			dst.Buckets[i] = b
		}
	}
	return dst
}

// IsDirty reports whether in-memory state has unsaved changes.
func (s *PersistentState) IsDirty() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dirty
}

// SaveIfDirty persists state atomically only when in-memory state changed since the last Save.
func (s *PersistentState) SaveIfDirty() error {
	return s.save(true)
}

// Save persists state atomically using compact JSON.
// Serialization happens under s.mu while file I/O is serialized under s.saveMu,
// preventing concurrent map iteration/write panics and out-of-order file writes.
func (s *PersistentState) Save() error {
	return s.save(false)
}

func (s *PersistentState) save(onlyIfDirty bool) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.Lock()
	if onlyIfDirty && !s.dirty {
		s.mu.Unlock()
		return nil
	}
	raw, path, err := s.marshalLocked()
	if err == nil {
		s.dirty = false
	}
	s.mu.Unlock()
	if err != nil || path == "" {
		return err
	}
	if err := WriteBytesAtomic(path, raw, 0o600); err != nil {
		s.mu.Lock()
		s.dirty = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func (s *PersistentState) marshalLocked() ([]byte, string, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return nil, s.path, err
	}
	raw = append(raw, '\n')
	return raw, s.path, nil
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
