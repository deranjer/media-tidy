package manual

import (
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/media"
)

// The plugin was called Media Manager before, under another id, so HolyArrs
// gave this one an empty data folder: what Media Manager kept in OldTrashDir
// is there without any record of it. These files are found on disk instead.

func inTrash(p string) bool {
	sep := string(filepath.Separator)
	return strings.Contains(p, sep+TrashDir+sep) || strings.Contains(p, sep+OldTrashDir+sep)
}

func (m *Manager) oldPath() string { return filepath.Join(m.cfg.DataDir, "old-trash.json") }

func (m *Manager) loadOld() {
	if b, err := os.ReadFile(m.oldPath()); err == nil {
		json.Unmarshal(b, &m.old)
	}
	if m.old == nil {
		m.old = map[string]time.Time{}
	}
}

// saveOld writes when files were first seen.
// Call with mu held.
func (m *Manager) saveOld() {
	b, _ := json.MarshalIndent(m.old, "", " ")
	tmp := m.oldPath() + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		os.Rename(tmp, m.oldPath())
	}
}

// cleanOld deletes files in OldTrashDir that no job knows, keep after they
// were first seen: a file's own dates say when it was made, not when it was
// put there. Call with mu held.
func (m *Manager) cleanOld(now time.Time, keep time.Duration) {
	if m.cfg.DataDir == "" || m.cfg.Lib == nil {
		return
	}
	known := map[string]bool{}
	for _, j := range m.jobs {
		known[j.Backup] = true
		for _, p := range j.Spare {
			known[p] = true
		}
	}
	seen := map[string]time.Time{}
	for _, root := range m.trashRoots() {
		dir := filepath.Join(root, OldTrashDir)
		var folders []string
		filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				folders = append(folders, p)
				return nil
			}
			if _, err := apply.BackendFor(p); err != nil || !d.Type().IsRegular() || known[p] {
				return nil // only files Media Manager can have put there
			}
			first, ok := m.old[p]
			if !ok {
				first = now
			}
			if now.Sub(first) >= keep {
				if err := os.Remove(p); err == nil {
					m.cfg.Log.Info("deleted a file Media Manager kept", "file", p)
					return nil
				}
			}
			seen[p] = first
			return nil
		})
		for i := len(folders) - 1; i >= 0; i-- {
			os.Remove(folders[i]) // only when empty
		}
	}
	same := len(seen) == len(m.old)
	for p := range seen {
		_, ok := m.old[p]
		same = same && ok
	}
	if !same {
		m.old = seen
		m.saveOld()
	}
}

func (m *Manager) trashRoots() []string {
	var out []string
	seen := map[string]bool{}
	for _, r := range m.cfg.Lib.Grants {
		if r != "" && !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// adopt gives f a record when Media Manager kept its original, so that Undo
// works. The first original has the file's own name; copies from later edits
// and undos have a time in theirs.
func (m *Manager) adopt(titleID int64, f library.File) {
	if f.Path == "" || f.LookOnly {
		return
	}
	if _, ok := m.get(f.ID); ok {
		return
	}
	rel, err := filepath.Rel(f.Root, f.Path)
	if err != nil || !filepath.IsLocal(rel) {
		return
	}
	kept := filepath.Join(f.Root, OldTrashDir, rel)
	if st, err := os.Lstat(kept); err != nil || !st.Mode().IsRegular() || !cameFrom(f.Path, kept) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[f.ID]; ok {
		return
	}
	at, ok := m.old[kept]
	if !ok {
		at = time.Now()
	}
	m.jobs[f.ID] = &job{FileID: f.ID, TitleID: titleID, Name: f.Name, Path: f.Path, Root: f.Root, Status: stDone, Backup: kept, Updated: at}
	m.save()
}

// cameFrom says whether the file at path was rewritten from the one at orig:
// same length, and every track is one of the original's. A better copy that
// HolyArrs imported since, under the same name, is not.
func cameFrom(path, orig string) bool {
	probe := func(p string) *media.File {
		b, err := apply.BackendFor(p)
		if err != nil {
			return nil
		}
		f, err := b.Probe(p)
		if err != nil {
			return nil
		}
		return f
	}
	now, was := probe(path), probe(orig)
	if now == nil || was == nil || len(now.Tracks) == 0 || math.Abs(now.Duration-was.Duration) > 0.01 {
		return false
	}
	type id struct {
		uid   uint64
		kind  media.TrackType
		codec string
	}
	have := map[id]bool{}
	for _, t := range was.Tracks {
		have[id{t.UID, t.Type, t.Codec}] = true
	}
	for _, t := range now.Tracks {
		if !have[id{t.UID, t.Type, t.Codec}] {
			return false
		}
	}
	return true
}
