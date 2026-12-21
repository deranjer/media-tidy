package manual

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/rules"
)

// A season is one rescan, not one an episode, and none is lost to a restart.
func TestSeasonRescan(t *testing.T) {
	_, file, _ := setup(t)
	video, _ := os.ReadFile(file)
	root := t.TempDir()
	const n = 6
	var list []string
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("Show/S01E0%d.mkv", i)
		os.MkdirAll(filepath.Join(root, "Show"), 0o755)
		os.WriteFile(filepath.Join(root, name), video, 0o644)
		list = append(list, fmt.Sprintf(`{"ID":%d,"VersionID":2,"RelativePath":%q,"Size":1,"State":"present"}`, i, name))
	}
	var rescans atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/library-folders"):
			fmt.Fprintf(w, `{"library_folders":[{"id":3,"path":%q}]}`, root)
		case strings.HasSuffix(r.URL.Path, "/copies"):
			fmt.Fprintf(w, `{"files":[%s],"versions":[{"id":2,"library_folder_id":3}]}`, strings.Join(list, ","))
		case strings.HasSuffix(r.URL.Path, "/rescan"):
			if down.Load() {
				http.Error(w, "no", 503)
				return
			}
			rescans.Add(1)
			w.WriteHeader(202)
		}
	}))
	defer srv.Close()
	cfg := Config{Lib: &library.Library{API: &holyarrs.Client{Target: srv.URL, Token: "t", HTTP: srv.Client()}, Grants: map[string]string{"TV shows": root}},
		Rules: rules.Rules{Audio: rules.TrackRules{Keep: []string{"en"}, Default: "first"}}, DataDir: t.TempDir()}
	run := func(m *Manager) (stop func()) {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { m.Run(ctx); close(done) }()
		return func() { cancel(); <-done }
	}
	owed := func(m *Manager) (c int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, j := range m.jobs {
			if j.Rescan {
				c++
			}
		}
		return c
	}

	m := New(cfg)
	if a := m.Serve(context.Background(), "rules/9.html"); a.Status != 200 {
		t.Fatal(a.Status)
	}
	stop := run(m)
	for i := int64(1); i <= n; i++ {
		waitFor(t, m, i, stDone)
	}
	for i := 0; i < 200 && owed(m) > 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if rescans.Load() != 1 || owed(m) != 0 {
		t.Fatalf("%d rescans, %d files owed", rescans.Load(), owed(m))
	}

	// HolyArrs doesn't answer: it is asked at the next start instead.
	down.Store(true)
	if a := m.Serve(context.Background(), "apply/9/1/a0d.s0.js"); !strings.Contains(string(a.Body), "error") {
		t.Fatalf("%s", a.Body)
	}
	if err := m.Undo(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	if a := m.Serve(context.Background(), "apply/9/2/a1d.js"); string(a.Body) != `mm({"error":""});` {
		t.Fatalf("%s", a.Body)
	}
	waitFor(t, m, 2, stDone)
	stop()
	if owed(m) != 1 {
		t.Fatalf("%d files owed", owed(m))
	}
	down.Store(false)
	m = New(cfg)
	defer run(m)()
	for i := 0; i < 200 && owed(m) > 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if rescans.Load() != 2 || owed(m) != 0 {
		t.Fatalf("%d rescans, %d files owed", rescans.Load(), owed(m))
	}
}

// With no time left nothing is read, and nothing is passed over in silence.
func TestNoTime(t *testing.T) {
	m, file, _ := setup(t)
	files, err := m.cfg.Lib.Files(context.Background(), 9)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err, file)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if v := m.view(ctx, files[0]); !v.Unread || v.Ready || v.Why == "" {
		t.Fatalf("%+v", v)
	}
}
