package importcheck

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/rules"
)

func setup(t *testing.T) (*Checker, Job, string) {
	return setupFormat(t, ".mkv")
}

func setupFormat(t *testing.T, ext string) (*Checker, Job, string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := t.TempDir()
	dl, work, data := filepath.Join(root, "dl"), filepath.Join(root, "work"), filepath.Join(root, "data")
	rel := "Arrival.2016.1080p/Arrival.2016.1080p" + ext
	for _, d := range []string{filepath.Join(dl, "Arrival.2016.1080p"), work, data} {
		os.MkdirAll(d, 0o755)
	}
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=96x64",
		"-f", "lavfi", "-i", "sine=d=2", "-f", "lavfi", "-i", "sine=f=900:d=2", "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "mpeg4", "-c:a", "aac", "-metadata:s:a:0", "language=rus", "-metadata:s:a:1", "language=eng",
		filepath.Join(dl, filepath.FromSlash(rel))).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	os.WriteFile(filepath.Join(dl, "Arrival.2016.1080p", "Arrival.2016.1080p.en.srt"), []byte("1\n00:00:00,000 --> 00:00:01,000\nhi\n"), 0o644)
	c := New(Config{
		Enabled:    true,
		Rules:      rules.Rules{Audio: rules.TrackRules{Keep: []string{"en"}, Default: "first"}},
		Folders:    map[string]string{"downloads": dl, "work": work},
		WorkFolder: "work",
		DataDir:    data,
	})
	job := Job{DownloadID: 42, Kind: "movie", Title: "Arrival", ImportFiles: []File{
		{Folder: "downloads", Path: rel},
		{Folder: "downloads", Path: "Arrival.2016.1080p/Arrival.2016.1080p.en.srt"},
	}}
	return c, job, work
}

func TestCleanAndReplace(t *testing.T) {
	for _, ext := range []string{".mkv", ".mp4", ".mov"} {
		t.Run(ext, func(t *testing.T) { cleanAndReplace(t, ext) })
	}
}

func cleanAndReplace(t *testing.T, ext string) {
	c, job, work := setupFormat(t, ext)
	if a := c.Handle(job); a.Answer != "wait" {
		t.Fatalf("first answer %+v, want wait", a)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go c.Run(ctx)
	var a Answer
	for i := 0; i < 100; i++ {
		if a = c.Handle(job); a.Answer != "wait" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if a.Answer != "replace" || a.Folder != "work" || a.Path != "42" {
		t.Fatalf("got %+v, want replace work/42", a)
	}
	path := filepath.Join(work, "42", "Arrival.2016.1080p"+ext)
	backend, err := apply.BackendFor(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := backend.Probe(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Tracks) != 2 || f.Tracks[1].Language != "en" {
		t.Fatalf("copy has wrong tracks: %+v", f.Tracks)
	}
	if !strings.HasSuffix(f.Path, ext) {
		t.Fatal("container extension changed")
	}
	if _, err := os.Stat(filepath.Join(work, "42", "Arrival.2016.1080p.en.srt")); err != nil {
		t.Fatal("side file not copied")
	}
	// A restart remembers the finished copy.
	c2 := New(c.cfg)
	if a := c2.Handle(job); a.Answer != "replace" {
		t.Fatalf("after restart got %+v", a)
	}
	// Cleaned up a day after HolyArrs took it.
	c2.Clean(time.Now().Add(25 * time.Hour))
	if _, err := os.Stat(filepath.Join(work, "42")); !os.IsNotExist(err) {
		t.Fatal("work copy not cleaned up")
	}
}

func TestNothingToDo(t *testing.T) {
	c, job, work := setup(t)
	c.cfg.Rules = rules.Default()
	if a := c.Handle(job); a.Answer != "pass" {
		t.Fatalf("got %+v, want pass", a)
	}
	if e, _ := os.ReadDir(work); len(e) != 0 {
		t.Fatal("work folder should stay empty")
	}
}

func TestDisabled(t *testing.T) {
	c, job, _ := setup(t)
	c.cfg.Enabled = false
	if a := c.Handle(job); a.Answer != "pass" {
		t.Fatalf("got %+v", a)
	}
}

func TestCommonDir(t *testing.T) {
	cases := map[string][]File{
		"a/b": {{Path: "a/b/x.mkv"}, {Path: "a/b/sub/y.srt"}},
		"":    {{Path: "x.mkv"}},
		"a":   {{Path: "a/b/x.mkv"}, {Path: "a/c/y.mkv"}},
	}
	for want, files := range cases {
		if got := commonDir(files); got != want {
			t.Errorf("commonDir(%v) = %q, want %q", files, got, want)
		}
	}
}
