package manual

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/deranjer/media-tidy/mkv"
)

const day = 24 * time.Hour

// aged edits the file as Media Manager did, then starts over as a plugin
// with an empty data folder.
func aged(t *testing.T) (m *Manager, file, kept string) {
	was, file, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	go was.Run(ctx)
	was.Serve(ctx, "apply/9/55/a1d.js")
	waitFor(t, was, 55, stDone)
	cancel()
	root := was.jobs[55].Root
	if err := os.Rename(filepath.Join(root, TrashDir), filepath.Join(root, OldTrashDir)); err != nil {
		t.Fatal(err)
	}
	cfg := was.cfg
	cfg.DataDir = t.TempDir()
	return New(cfg), file, strings.Replace(was.jobs[55].Backup, TrashDir, OldTrashDir, 1)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestOldTrashExpires(t *testing.T) {
	m, _, kept := aged(t)
	mine := filepath.Join(filepath.Dir(kept), "notes.txt")
	os.WriteFile(mine, []byte("x"), 0o644)
	long := time.Now().Add(-400 * day)
	os.Chtimes(kept, long, long) // a file's age is not how long it was kept
	start := time.Now()
	m.Clean(start)
	m = New(m.cfg) // the time seen lasts over a restart
	m.Clean(start.Add(13 * day))
	if !exists(kept) {
		t.Fatal("deleted too early")
	}
	m.Clean(start.Add(14 * day))
	if exists(kept) {
		t.Fatal("never deleted")
	}
	if !exists(mine) {
		t.Fatal("deleted a file that isn't ours")
	}
	os.Remove(mine)
	m.Clean(start.Add(15 * day))
	if exists(filepath.Join(m.trashRoots()[0], OldTrashDir)) {
		t.Fatal("empty folder left")
	}
}

func TestOldTrashUndo(t *testing.T) {
	m, file, kept := aged(t)
	ctx := context.Background()
	m.Clean(time.Now())
	if b := string(m.Serve(ctx, "title/9.html").Body); !strings.Contains(b, `"undo":true`) {
		t.Fatal("no undo offered")
	}
	// The record holds the file as long as any other, also when edited again.
	m.set(m.jobs[55], stDone, "")
	m.Clean(time.Now().Add(13 * day))
	if err := m.Undo(ctx, 55); err != nil {
		t.Fatal(err)
	}
	f, err := mkv.Probe(file)
	if err != nil || len(f.Tracks) != 3 || exists(kept) {
		t.Fatalf("original not back: %v %+v", err, f)
	}
	m.Clean(time.Now().Add(15 * day))
	if len(m.jobs) != 0 {
		t.Fatal("record left")
	}
}

// Another copy with the same name is not what was rewritten.
func TestOldTrashOtherFile(t *testing.T) {
	m, file, kept := aged(t)
	if !cameFrom(file, kept) {
		t.Fatal("the original doesn't match")
	}
	_, other, _ := setup(t) // the same tracks, but not the same file
	better, _ := os.ReadFile(other)
	for _, b := range [][]byte{better, []byte("not a video")} {
		os.WriteFile(kept, b, 0o644)
		if strings.Contains(string(m.Serve(context.Background(), "title/9.html").Body), `"undo":true`) {
			t.Fatal("offered a file that isn't the original")
		}
	}
}

// A silly number of days must not wrap round and delete originals at once.
func TestHugeBackupDays(t *testing.T) {
	m, _, kept := aged(t)
	for _, days := range []int{math.MaxInt32, 200000} {
		m.cfg.BackupDays = days
		m = New(m.cfg)
		m.Clean(time.Now())
		m.Clean(time.Now().Add(365 * day))
		if !exists(kept) {
			t.Fatalf("%d days: deleted", days)
		}
	}
}
