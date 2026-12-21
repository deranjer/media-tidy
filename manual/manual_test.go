package manual

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/mkv"
	"github.com/deranjer/media-tidy/rules"
)

func setup(t *testing.T) (*Manager, string, *atomic.Int32) {
	return setupFormat(t, ".mkv")
}

func setupFormat(t *testing.T, ext string) (*Manager, string, *atomic.Int32) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := filepath.Join(t.TempDir(), "media")
	movies := filepath.Join(root, "movies")
	os.MkdirAll(filepath.Join(movies, "Arrival (2016)"), 0o755)
	file := filepath.Join(movies, "Arrival (2016)", "Arrival (2016)"+ext)
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=96x64",
		"-f", "lavfi", "-i", "sine=d=2", "-f", "lavfi", "-i", "sine=f=900:d=2", "-map", "0", "-map", "1", "-map", "2",
		"-c:v", "mpeg4", "-c:a", "aac", "-metadata:s:a:0", "language=rus", "-metadata:s:a:1", "language=eng", file).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	rescans := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/library-folders":
			fmt.Fprintf(w, `{"library_folders":[{"id":3,"path":%q}]}`, movies)
		case "GET /api/v1/titles/9/copies":
			fmt.Fprintf(w, `{"files":[{"ID":55,"VersionID":2,"RelativePath":"Arrival (2016)/Arrival (2016)%s","Size":1,"State":"present"}],
				"versions":[{"id":2,"library_folder_id":3}]}`, ext)
		case "POST /api/v1/titles/9/rescan":
			rescans.Add(1)
			w.WriteHeader(202)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	lib := &library.Library{API: &holyarrs.Client{Target: srv.URL, Token: "t", HTTP: srv.Client()}, Grants: map[string]string{"library": root}}
	m := New(Config{Lib: lib, Rules: rules.Rules{Audio: rules.TrackRules{Keep: []string{"en"}, Default: "first"}}, DataDir: t.TempDir()})
	return m, file, rescans
}

func waitFor(t *testing.T, m *Manager, fid int64, status string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if j, ok := m.get(fid); ok && j.Status == status {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	j, _ := m.get(fid)
	t.Fatalf("job never reached %s: %+v", status, j)
}

func TestTitlePageAndApply(t *testing.T) {
	for _, ext := range []string{".mkv", ".mp4", ".mov"} {
		t.Run(ext, func(t *testing.T) { titlePageAndApply(t, ext) })
	}
}

func titlePageAndApply(t *testing.T, ext string) {
	m, file, rescans := setupFormat(t, ext)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	page := m.Serve(ctx, "title/9.html")
	body := string(page.Body)
	if page.Status != 200 || !strings.Contains(body, `data-sel="a1"`) || !strings.Contains(body, "Apply my rules to 1 file") || !strings.Contains(body, `data-rules="a1d"`) {
		t.Fatalf("title page wrong (%d):\n%s", page.Status, body)
	}
	if strings.Contains(body, "</script") && strings.Count(body, "<script") != strings.Count(body, "</script>") {
		t.Fatal("unbalanced scripts")
	}

	// Keep English first and default, Russian second.
	if a := m.Serve(ctx, "apply/9/55/a1d.a0.js"); a.Status != 200 || string(a.Body) != `mm({"error":""});` {
		t.Fatalf("apply answer %d %s", a.Status, a.Body)
	}
	waitFor(t, m, 55, stDone)
	b, err := apply.BackendFor(file)
	if err != nil {
		t.Fatal(err)
	}
	f, err := b.Probe(file)
	if err != nil {
		t.Fatal(err)
	}
	if f.Tracks[1].Language != "en" || !f.Tracks[1].Default || f.Tracks[2].Language != "ru" || f.Tracks[2].Default {
		t.Fatalf("file not changed as asked: %+v", f.Tracks)
	}
	j, _ := m.get(55)
	if !strings.Contains(j.Backup, TrashDir) {
		t.Fatalf("backup at %q", j.Backup)
	}
	if _, err := os.Stat(j.Backup); err != nil {
		t.Fatal("original not kept")
	}
	for i := 0; i < 200 && rescans.Load() == 0; i++ { // asked just after the job is done
		time.Sleep(10 * time.Millisecond)
	}
	if rescans.Load() != 1 {
		t.Fatal("HolyArrs was not asked to rescan")
	}

	// Undo puts the original back.
	if a := m.Serve(ctx, "undo/9/55.html"); a.Status != 200 || strings.Contains(string(a.Body), "Could not") {
		t.Fatalf("undo: %s", a.Body)
	}
	f, _ = b.Probe(file)
	if f.Tracks[1].Language != "ru" {
		t.Fatalf("original not restored: %+v", f.Tracks)
	}

	// Kept files go after the set days.
	m.Clean(time.Now().Add(15 * 24 * time.Hour))
	if _, ok := m.get(55); ok {
		t.Fatal("old record not cleaned")
	}
}

func TestApplyRulesAndBadInput(t *testing.T) {
	m, file, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	if a := m.Serve(ctx, "rules/9.html"); a.Status != 200 {
		t.Fatalf("rules answer %d", a.Status)
	}
	waitFor(t, m, 55, stDone)
	f, _ := mkv.Probe(file)
	if len(f.Tracks) != 2 || f.Tracks[1].Language != "en" {
		t.Fatalf("rules not applied: %+v", f.Tracks)
	}
	for _, p := range []string{"apply/9/55/a0<x.js", "title/x.html", "../etc/passwd", "apply/9/55/s0.js"} {
		a := m.Serve(ctx, p)
		if p == "apply/9/55/s0.js" {
			if !strings.Contains(string(a.Body), "no track s0") {
				t.Fatalf("%s: %s", p, a.Body)
			}
			continue
		}
		if a.Status != 404 {
			t.Fatalf("%s answered %d", p, a.Status)
		}
	}
	if a := m.Serve(ctx, "index.html"); a.Status != 200 || !strings.Contains(string(a.Body), "title_id") {
		t.Fatal("index page wrong")
	}
}

// Every file the plugin leaves in the trash folder goes after the set days,
// also after several edits and an undo, and Undo always finds the original.
func TestRepeatedEditsLeaveNothingBehind(t *testing.T) {
	m, file, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	orig, _ := os.ReadFile(file)
	edit := func(spec string) {
		t.Helper()
		m.Serve(ctx, "apply/9/55/"+spec+".js")
		waitFor(t, m, 55, stDone)
	}
	edit("a1d.a0")
	edit("a0d") // the copy between the edits goes to the trash too
	if err := m.Undo(ctx, 55); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(file); string(now) != string(orig) {
		t.Fatal("undo after two edits did not restore the first original")
	}
	edit("a1d") // after an undo, the file is the original again
	if j, _ := m.get(55); len(j.Spare) != 2 {
		t.Fatalf("spare files: %v", j.Spare)
	}
	left := func() (n int) {
		filepath.Walk(m.jobs[55].Root, func(p string, i os.FileInfo, err error) error {
			if err == nil && !i.IsDir() && strings.Contains(p, TrashDir) {
				n++
			}
			return nil
		})
		return n
	}
	if n := left(); n != 3 {
		t.Fatalf("%d files in the trash, want 3", n)
	}
	root := m.jobs[55].Root
	m.Clean(time.Now().Add(15 * 24 * time.Hour))
	filepath.Walk(root, func(p string, i os.FileInfo, err error) error {
		if err == nil && !i.IsDir() && strings.Contains(p, TrashDir) {
			t.Errorf("never deleted: %s", p)
		}
		return nil
	})
}

// A plugin killed part way leaves a hidden half written copy; the next start
// removes it so the file can be changed again, and keeps the way back.
func TestRestartAfterKill(t *testing.T) {
	m, file, _ := setup(t)
	tmp := apply.TempPath(file)
	os.WriteFile(tmp, []byte("half"), 0o644)
	m.jobs[55] = &job{FileID: 55, TitleID: 9, Path: file, Root: filepath.Dir(filepath.Dir(file)), Status: stWorking, Backup: "x", Updated: time.Now()}
	m.save()
	n := New(m.cfg)
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("half written copy still there")
	}
	if j, _ := n.get(55); j.Status != stFailed || j.Backup != "x" {
		t.Fatalf("after restart: %+v", j)
	}
}

// Undo must answer at once while another file is being rewritten.
func TestUndoDoesNotWait(t *testing.T) {
	m, file, _ := setup(t)
	m.cfg.Work = &sync.Mutex{}
	m.jobs[55] = &job{FileID: 55, TitleID: 9, Path: file, Status: stDone, Backup: file}
	m.cfg.Work.Lock()
	defer m.cfg.Work.Unlock()
	if err := m.Undo(context.Background(), 55); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Fatalf("got %v", err)
	}
}
