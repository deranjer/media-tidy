package apply

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/deranjer/media-tidy/mkv"
	"github.com/deranjer/media-tidy/rules"
)

func TestInPlace(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "movie.mkv")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=96x64",
		"-f", "lavfi", "-i", "sine=d=2", "-f", "lavfi", "-i", "sine=f=900:d=2", "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "mpeg4", "-c:a", "aac", "-metadata:s:a:0", "language=jpn", "-metadata:s:a:1", "language=eng", path).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	b, _ := BackendFor(path)
	src, err := b.Probe(path)
	if err != nil {
		t.Fatal(err)
	}
	plan := rules.Build(src, rules.Rules{Audio: rules.TrackRules{Keep: []string{"en"}, Default: "first"}})
	o, err := InPlace(context.Background(), b, src, plan, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Changed || o.Backup != filepath.Join(dir, DefaultBackupDir, "movie.mkv") {
		t.Fatalf("unexpected outcome %+v", o)
	}
	if _, err := os.Stat(o.Backup); err != nil {
		t.Fatal("original not in backup folder")
	}
	got, _ := mkv.Probe(path)
	if len(got.Tracks) != 2 || got.Tracks[1].Language != "en" {
		t.Fatalf("file not replaced: %+v", got.Tracks)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 { // movie.mkv and the backup folder; no temp file left
		t.Fatalf("leftovers: %v", entries)
	}
}
