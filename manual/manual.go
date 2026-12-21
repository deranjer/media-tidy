// Package manual is the plugin's Tracks page: pick the tracks of a title's
// files by hand (or from your rules) and rewrite them in the Library, with
// the original kept in .media-tidy-trash for a set number of days.
package manual

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/rules"
)

// TrashDir is the folder, at the top of the plugin's Library folder, that
// originals move into. HolyArrs skips folders whose name starts with a dot.
const TrashDir = ".media-tidy-trash"

// OldTrashDir is the same folder from when the plugin was called Media
// Manager. Its files can still be put back, and are deleted in time too.
const OldTrashDir = ".media-manager-trash"

// Config for a Manager.
type Config struct {
	Lib        *library.Library
	Rules      rules.Rules
	Work       *sync.Mutex   // shared with the import check: one remux at a time
	Probes     *apply.Probes // shared across the plugin
	DataDir    string
	BackupDays int
	Log        *slog.Logger
}

const (
	stQueued  = "queued"
	stWorking = "working"
	stDone    = "done"
	stFailed  = "failed"
	stUndone  = "undone"
)

type job struct {
	FileID  int64  `json:"file_id"`
	TitleID int64  `json:"title_id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Root    string `json:"root"`
	Spec    string `json:"spec"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
	Backup  string `json:"backup,omitempty"`
	// Spare are other files of ours in the trash folder (copies between
	// edits, cleaned copies set aside by Undo), deleted with the backup.
	Spare    []string  `json:"spare,omitempty"`
	Updated  time.Time `json:"updated"`
	Rescan   bool      `json:"rescan,omitempty"` // HolyArrs hasn't been told yet
	progress int
}

// Manager runs manual jobs, one at a time.
type Manager struct {
	cfg   Config
	mu    sync.Mutex
	jobs  map[int64]*job       // by file id
	old   map[string]time.Time // files in OldTrashDir no job knows: when first seen
	queue chan int64
}

func New(cfg Config) *Manager {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.BackupDays <= 0 {
		cfg.BackupDays = 14
	}
	// A century at most: more days than a Duration holds (about 290 years)
	// would wrap round to a negative age, and every original would look too old.
	if cfg.Probes == nil {
		cfg.Probes = &apply.Probes{}
	}
	cfg.BackupDays = min(cfg.BackupDays, 36500)
	m := &Manager{cfg: cfg, jobs: map[int64]*job{}, old: map[string]time.Time{}, queue: make(chan int64, 10000)}
	m.load()
	m.loadOld()
	return m
}

func (m *Manager) statePath() string { return filepath.Join(m.cfg.DataDir, "manual.json") }

func (m *Manager) load() {
	b, err := os.ReadFile(m.statePath())
	if err != nil {
		return
	}
	var saved []*job
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	for _, j := range saved {
		if j.Status == stQueued || j.Status == stWorking {
			// Stopped part way: the original was never touched.
			j.Status, j.Error = stFailed, "stopped before it finished (plugin restarted); press Apply again"
		}
		// A kill part way leaves a half written copy, which would block every
		// later try. No rewrite runs yet at this point, so it is always stale.
		if j.Status == stFailed && j.Path != "" {
			if err := os.Remove(apply.TempPath(j.Path)); err == nil {
				m.cfg.Log.Info("deleted a half written copy", "file", j.Name)
			}
		}
		m.jobs[j.FileID] = j
	}
}

// save writes state; call with mu held.
func (m *Manager) save() {
	if m.cfg.DataDir == "" {
		return
	}
	all := make([]*job, 0, len(m.jobs))
	for _, j := range m.jobs {
		all = append(all, j)
	}
	b, _ := json.MarshalIndent(all, "", " ")
	tmp := m.statePath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, m.statePath())
	}
}

func (m *Manager) get(fileID int64) (job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[fileID]
	if !ok {
		return job{}, false
	}
	return *j, true
}

func (m *Manager) set(j *job, status, errText string) {
	m.mu.Lock()
	j.Status, j.Error, j.Updated = status, errText, time.Now()
	m.save()
	m.mu.Unlock()
}

// Queue starts a job for f with spec, unless one is already waiting or running.
func (m *Manager) Queue(titleID int64, f library.File, spec string) error {
	if f.Path == "" {
		return fmt.Errorf("%s is not in a folder you gave Media Tidy", f.Name)
	}
	if f.LookOnly {
		return fmt.Errorf("%s is protected or in a look-only folder", f.Name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j, ok := m.jobs[f.ID]; ok && (j.Status == stQueued || j.Status == stWorking) {
		return nil
	}
	j := &job{FileID: f.ID, TitleID: titleID, Name: f.Name, Path: f.Path, Root: f.Root, Spec: spec, Status: stQueued, Updated: time.Now()}
	select {
	case m.queue <- f.ID:
	default:
		return fmt.Errorf("too many files waiting; try again later")
	}
	if old, ok := m.jobs[f.ID]; ok {
		j.Spare, j.Rescan = old.Spare, old.Rescan
		switch {
		case old.Backup == "":
		case old.Status == stUndone:
			j.Spare = append(j.Spare, old.Backup) // a cleaned copy, not an original
		default:
			j.Backup = old.Backup // the first original stays the one to undo to
		}
	}
	m.jobs[f.ID] = j
	m.save()
	return nil
}

// Run works through the queue until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	m.rescan(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-m.queue:
			m.mu.Lock()
			j := m.jobs[id]
			m.mu.Unlock()
			if j == nil || j.Status != stQueued {
				continue
			}
			if m.cfg.Work != nil {
				m.cfg.Work.Lock()
			}
			m.set(j, stWorking, "")
			backup, err := m.do(ctx, j)
			if m.cfg.Work != nil {
				m.cfg.Work.Unlock()
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				m.cfg.Log.Error("manual change failed", "file", j.Name, "err", err)
				m.set(j, stFailed, err.Error())
				m.rescan(ctx)
				continue
			}
			m.mu.Lock()
			j.Rescan = j.Rescan || backup != ""
			if j.Backup == "" {
				j.Backup = backup
			} else if backup != "" {
				j.Spare = append(j.Spare, backup)
			}
			m.mu.Unlock()
			m.set(j, stDone, "")
			m.cfg.Log.Info("manual change done", "file", j.Name, "original", backup)
			m.rescan(ctx)
		}
	}
}

// rescanAfter is how long HolyArrs may go without hearing of a changed file
// while more of the same title are waiting.
const rescanAfter = 5 * time.Minute

// rescan asks HolyArrs to read the titles again that have changed files. For
// a show that also looks its episodes up online, so a season is asked for
// after its last file, not after every one. What is owed is saved, so a
// restart in between loses nothing.
func (m *Manager) rescan(ctx context.Context) {
	type title struct {
		due   []*job
		first time.Time
		more  bool // files of it are waiting
	}
	titles := map[int64]*title{}
	m.mu.Lock()
	for _, j := range m.jobs {
		t := titles[j.TitleID]
		if t == nil {
			t = &title{}
			titles[j.TitleID] = t
		}
		t.more = t.more || j.Status == stQueued
		if j.Rescan {
			if t.due = append(t.due, j); t.first.IsZero() || j.Updated.Before(t.first) {
				t.first = j.Updated
			}
		}
	}
	m.mu.Unlock()
	for id, t := range titles {
		if len(t.due) == 0 || t.more && time.Since(t.first) < rescanAfter {
			continue
		}
		if err := m.cfg.Lib.Rescan(ctx, id); err != nil {
			m.cfg.Log.Warn("asking HolyArrs to rescan failed", "title", id, "err", err)
			continue
		}
		m.mu.Lock()
		for _, j := range t.due {
			j.Rescan = false
		}
		m.save()
		m.mu.Unlock()
	}
}

func (m *Manager) trashFor(j *job) string {
	rel, err := filepath.Rel(j.Root, filepath.Dir(j.Path))
	if err != nil || !filepath.IsLocal(rel) {
		rel = ""
	}
	return filepath.Join(j.Root, TrashDir, rel)
}

func (m *Manager) do(ctx context.Context, j *job) (string, error) {
	b, err := apply.BackendFor(j.Path)
	if err != nil {
		return "", err
	}
	src, err := b.Probe(j.Path)
	if err != nil {
		return "", err
	}
	plan, err := rules.Explicit(src, j.Spec)
	if err != nil {
		return "", err
	}
	ctx = media.WithProgress(ctx, func(done, total int64) {
		if total > 0 {
			m.mu.Lock()
			j.progress = int(done * 100 / total)
			m.mu.Unlock()
		}
	})
	o, err := apply.InPlace(ctx, b, src, plan, apply.Options{BackupDir: m.trashFor(j)})
	if err != nil {
		return "", err
	}
	if !o.Changed {
		return "", nil
	}
	return o.Backup, nil
}

// Undo puts the original back. The cleaned file moves to the trash folder.
func (m *Manager) Undo(ctx context.Context, fileID int64) error {
	m.mu.Lock()
	j, ok := m.jobs[fileID]
	m.mu.Unlock()
	if !ok || (j.Status != stDone && j.Status != stFailed) || j.Backup == "" {
		return fmt.Errorf("there is no original to put back")
	}
	if _, err := os.Stat(j.Backup); err != nil {
		return fmt.Errorf("the original is no longer in the trash folder")
	}
	if m.cfg.Work != nil {
		// Never wait here: a rewrite can take minutes, and the page has seconds.
		if !m.cfg.Work.TryLock() {
			return fmt.Errorf("another file is being rewritten; try again when it is done")
		}
		defer m.cfg.Work.Unlock()
	}
	ext := filepath.Ext(j.Path)
	if err := os.MkdirAll(m.trashFor(j), 0o755); err != nil {
		return err
	}
	aside := filepath.Join(m.trashFor(j), strings.TrimSuffix(filepath.Base(j.Path), ext)+".cleaned-"+time.Now().Format("20060102-150405")+ext)
	if err := os.Rename(j.Path, aside); err != nil {
		return err
	}
	if err := os.Rename(j.Backup, j.Path); err != nil {
		os.Rename(aside, j.Path)
		return err
	}
	m.mu.Lock()
	j.Backup = aside // the cleaned copy is now what the trash keeps
	m.mu.Unlock()
	m.set(j, stUndone, "")
	if err := m.cfg.Lib.Rescan(ctx, j.TitleID); err != nil {
		m.cfg.Log.Warn("asking HolyArrs to rescan failed", "title", j.TitleID, "err", err)
	}
	return nil
}

// Clean deletes kept originals older than BackupDays, and old records.
func (m *Manager) Clean(now time.Time) {
	keep := time.Duration(m.cfg.BackupDays) * 24 * time.Hour
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for id, j := range m.jobs {
		if j.Status == stQueued || j.Status == stWorking || now.Sub(j.Updated) < keep {
			continue
		}
		for _, p := range append([]string{j.Backup}, j.Spare...) {
			if !inTrash(p) {
				continue
			}
			if err := os.Remove(p); err == nil {
				m.cfg.Log.Info("deleted kept file", "file", p)
			}
		}
		delete(m.jobs, id)
		changed = true
	}
	if changed {
		m.save()
	}
	m.cleanOld(now, keep)
}

func atoi(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0
}
