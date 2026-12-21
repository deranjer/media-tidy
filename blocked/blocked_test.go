package blocked

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/media"
)

// fake is a small HolyArrs with one blocked movie: Slot 6, download 4.
type fake struct {
	mu                          sync.Mutex
	movies                      string
	placed                      *media.File // what was imported
	path                        string      // from where
	outcome                     string
	hasCopy                     bool
	reason                      string
	audio                       string
	runtime                     int
	sideSeen                    bool
	refused                     bool
	ext                         string
	oldID                       int64 // the title's file
	protected, atOnce, replaced bool
	covers                      int
	noCover                     bool
	slotFile                    int64
}

const fakeCover = "\xff\xd8\xff\xe0cover"

func setup(t *testing.T, audioName string) (*Manager, *fake, string) {
	return setupFormat(t, audioName, "mkv")
}

func setupFormat(t *testing.T, audioName, ext string) (*Manager, *fake, string) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	root := t.TempDir()
	dl := filepath.Join(root, "dl", "movies", "Kid.1921")
	fk := &fake{movies: filepath.Join(root, "media"), outcome: "placed", ext: ext, audio: `["en"]`,
		reason: "Inspected audio does not establish every language required by this Version."}
	os.MkdirAll(dl, 0o755)
	os.MkdirAll(fk.movies, 0o755)
	src := filepath.Join(dl, "kid."+ext)
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=96x64", "-f", "lavfi", "-i", "sine=d=2",
		"-f", "lavfi", "-i", "sine=f=900:d=2", "-map", "0", "-map", "1", "-map", "2", "-c:v", "mpeg4", "-c:a", "aac",
		"-metadata:s:a:0", "language=fre", "-metadata:s:a:1", "language=und", "-metadata:s:a:1", "title="+audioName, "-metadata:s:a:1", "handler_name="+audioName, src).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	os.WriteFile(filepath.Join(dl, "kid.en.srt"), []byte("x"), 0o644)
	size, _ := os.Stat(src)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fk.mu.Lock()
		defer fk.mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/needs-decision":
			if fk.placed != nil || fk.refused {
				w.Write([]byte(`{"items":[]}`))
				return
			}
			fmt.Fprintf(w, `{"items":[{"slot_id":6,"title_id":9,"title":"The <Kid>","year":1921,"version":"Main","reason":%q,"has_copy":%v,"kind":"movie","download_id":4,"import_file":"kid.%s"}]}`, fk.reason, fk.hasCopy, ext)
		case "GET /api/v1/downloads/view": // the client's own path, not ours
			phase := "needs_a_decision"
			if fk.refused {
				phase = "import_refused"
			}
			fmt.Fprintf(w, `{"downloads":[{"id":4,"phase":%q,"kind":"movie","title_id":9,"title":"The Kid","version":"Main"}]}`, phase)
		case "GET /api/v1/downloads":
			fmt.Fprintf(w, `{"downloads":[{"ID":4,"SavePath":"/client/movies","FilesSeen":[{"name":"Kid.1921/kid.%s","size":%d},{"name":"Kid.1921/kid.en.srt","size":1}]}]}`, fk.ext, size.Size())
		case "GET /api/v1/titles/9":
			fmt.Fprintf(w, `{"kind":"movie","artwork":["/api/v1/artwork/c.jpg"],"original_language":"en","runtime_minutes":%d,"versions":[{"id":2,"label":"Main"}],"slots":[{"id":6,"version_id":2,"state":"needs_a_decision","file":{"ID":%d}}]}`, fk.runtime, fk.slotFile) // no folder, as for any plugin
		case "GET /api/v1/titles/9/copies":
			files := ""
			if fk.oldID > 0 {
				files = fmt.Sprintf(`{"ID":%d,"SlotIDs":[6],"RelativePath":"Kid/old.mkv","Size":1610612736,"State":"present","Protected":%v}`, fk.oldID, fk.protected)
			}
			fmt.Fprintf(w, `{"files":[%s],"versions":[{"id":2,"label":"Main","library_folder_id":3,"audio_languages":%s}]}`, files, fk.audio)
		case "GET /api/v1/artwork/c.jpg":
			if fk.noCover {
				http.Error(w, "no", 403)
				return
			}
			fk.covers++
			w.Write([]byte(fakeCover))
		case "GET /api/v1/library-folders":
			fmt.Fprintf(w, `{"library_folders":[{"id":3,"path":%q}]}`, fk.movies)
		case "POST /api/v1/manual-import/scan":
			fmt.Fprintf(w, `{"files":[],"delete_at_once":%v}`, fk.atOnce)
		case "POST /api/v1/manual-import":
			var in struct {
				Items []struct {
					Path    string `json:"path"`
					SlotID  int64  `json:"slot_id"`
					Mode    string `json:"mode"`
					Replace bool   `json:"replace"`
				} `json:"items"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			if len(in.Items) != 1 || in.Items[0].SlotID != 6 || in.Items[0].Mode != "move" || in.Items[0].Replace != (fk.oldID > 0) {
				http.Error(w, "bad", 400)
				return
			}
			if fk.outcome != "placed" {
				fmt.Fprintf(w, `{"placed":0,"results":[{"outcome":"refused","error":%q}]}`, fk.outcome)
				return
			}
			fk.path, fk.replaced = in.Items[0].Path, in.Items[0].Replace
			if b, err := apply.BackendFor(fk.path); err == nil {
				fk.placed, _ = b.Probe(fk.path)
			}
			_, err := os.Stat(filepath.Join(filepath.Dir(fk.path), "kid.en.srt"))
			fk.sideSeen = err == nil
			w.Write([]byte(`{"placed":1,"results":[{"outcome":"placed"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	api := &holyarrs.Client{Target: srv.URL, Token: "t", HTTP: srv.Client()}
	m := New(Config{API: api, Lib: &library.Library{API: api, Grants: map[string]string{"TV shows": fk.movies}},
		Downloads: filepath.Join(root, "dl"), DataDir: t.TempDir()})
	return m, fk, src
}

func start(t *testing.T, m *Manager) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func ended(t *testing.T, m *Manager) job {
	t.Helper()
	for i := 0; i < 300; i++ {
		if j, ok := m.snapshot()[6]; ok && !j.busy() {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never ended: %+v", m.snapshot())
	return job{}
}

func get(m *Manager, p string) string { return string(m.Serve(context.Background(), p).Body) }

func TestFix(t *testing.T) {
	for _, ext := range []string{"mkv", "mp4"} {
		t.Run(ext, func(t *testing.T) { fix(t, ext) })
	}
}

func fix(t *testing.T, ext string) {
	m, fk, src := setupFormat(t, "English Stereo", ext)
	before, _ := os.ReadFile(src)
	start(t, m)
	p := get(m, "blocked/index.html")
	if !strings.Contains(p, ">Ready to fix<") || !strings.Contains(p, "is tagged English, moves to first and becomes the default.") || !strings.Contains(p, `value="eng" selected`) || strings.Contains(p, "<Kid>") {
		t.Fatalf("page:\n%s", p)
	}
	if strings.Index(p, `data-sel="a1"`) > strings.Index(p, `data-sel="a0"`) {
		t.Fatal("the wanted track should come first")
	}
	// Leaving the language out would not satisfy HolyArrs' rule.
	if a := get(m, "blocked/fix/6/4/0/a1d.a0.js"); !strings.Contains(a, "No audio track would be English") {
		t.Fatalf("answer %s", a)
	}
	if a := get(m, "blocked/fix/6/4/0/a1d:eng.a0.js"); a != `mm({"error":""});` {
		t.Fatalf("answer %s", a)
	}
	if j := ended(t, m); j.Status != stDone || !strings.Contains(j.Result, "English, French") {
		t.Fatalf("job %+v", j)
	}
	if fk.placed == nil || fk.placed.Tracks[1].Language != "en" || !fk.placed.Tracks[1].Default || !fk.sideSeen {
		t.Fatalf("imported %+v, side %v", fk.placed, fk.sideSeen)
	}
	if !strings.HasPrefix(fk.path, filepath.Join(fk.movies, TempDir)) {
		t.Fatalf("imported from %s", fk.path)
	}
	// The import result is persisted before the worker removes its staging copy.
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(filepath.Join(fk.movies, TempDir)); os.IsNotExist(err) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(fk.movies, TempDir)); !os.IsNotExist(err) {
		t.Fatal("the hidden folder was left behind")
	}
	if after, _ := os.ReadFile(src); string(after) != string(before) {
		t.Fatal("the download changed")
	}
	if p := get(m, "blocked/index.html"); !strings.Contains(p, "Imported.") || !strings.Contains(p, "\"key\":\"6-4\"") {
		t.Fatalf("page:\n%s", p)
	}
}

func TestImportRefused(t *testing.T) {
	m, fk, _ := setup(t, "")
	fk.outcome = "no room"
	start(t, m)
	if p := get(m, "blocked/index.html"); !strings.Contains(p, "One audio track has no language. If it&#39;s English, pick that below.") {
		t.Fatalf("page:\n%s", p)
	}
	get(m, "blocked/fix/6/4/0/a1d:eng.js")
	if j := ended(t, m); j.Status != stFailed || !strings.Contains(j.Error, "no room") {
		t.Fatalf("job %+v", j)
	}
	if _, err := os.Stat(filepath.Join(fk.movies, TempDir)); !os.IsNotExist(err) {
		t.Fatal("the hidden folder was left behind")
	}
	if p := get(m, "blocked/index.html"); !strings.Contains(p, `"status":"failed"`) || !strings.Contains(p, `class="primary fix"`) {
		t.Fatalf("a failed fix should be offered again:\n%s", p)
	}
}

func TestWhyNot(t *testing.T) {
	m, fk, src := setup(t, "English")
	check := func(want string) {
		t.Helper()
		m.titles = map[int64]cachedTitle{}
		if p := get(m, "blocked/index.html"); !strings.Contains(p, want) || strings.Contains(p, `class="primary fix"`) {
			t.Errorf("want %q in:\n%s", want, p[strings.Index(p, "<h1"):])
		}
		if a := get(m, "blocked/fix/6/4/0/a1d:eng.js"); a == `mm({"error":""});` {
			t.Errorf("%q: Fix was accepted", want)
		}
	}
	fk.hasCopy = true
	check("already has a file")
	fk.hasCopy = false
	fk.oldID, fk.protected = 55, true
	check("it is protected")
	fk.oldID, fk.protected = 0, false
	fk.runtime = 100
	check("may not be the right movie")
	fk.runtime = 0
	reason := fk.reason
	fk.reason = "It plays 60 min but the title runs 155 min."
	m.titles = map[int64]cachedTitle{}
	if p := get(m, "blocked/index.html"); strings.Contains(p, "Kid") || !strings.Contains(p, "Nothing here that Media Tidy can fix.") {
		t.Errorf("a reason that isn't about tracks should not be listed:\n%s", p)
	}
	if a := get(m, "blocked/fix/6/4/0/a1d:eng.js"); a == `mm({"error":""});` {
		t.Error("Fix was accepted for a reason that isn't about tracks")
	}
	fk.reason = reason
	dl := m.cfg.Downloads
	m.cfg.Downloads = ""
	check("has no Downloads folder")
	m.cfg.Downloads = dl
	lib := m.cfg.Lib
	m.cfg.Lib = &library.Library{API: lib.API}
	check("needs this title&#39;s Library folder")
	m.cfg.Lib = lib
	os.Rename(src, strings.TrimSuffix(src, "mkv")+"avi")
	fk.ext = "avi"
	check("file format is unsupported")
	fk.ext = "rar" // the unpacked video is found in the folder
	check("file format is unsupported")
}

func TestLanguageNotThere(t *testing.T) {
	m, fk, _ := setup(t, "French commentary")
	fk.audio = `["ja"]`
	p := get(m, "blocked/index.html")
	if !strings.Contains(p, "pick that below") {
		t.Fatalf("an untagged track may be Japanese:\n%s", p)
	}
	v := media.Plan{Tracks: []media.PlannedTrack{{Number: 1}}}
	f := &media.File{Tracks: []media.Track{{Number: 1, Type: media.Audio, Language: "en", Untagged: true}}}
	if len(missing(f, v, []string{"en"})) != 1 {
		t.Fatal("an unnamed language is only a guess")
	}
}

func TestReplace(t *testing.T) {
	m, fk, _ := setup(t, "English")
	fk.reason, fk.audio = "The first audio track is FR, not the title's EN.", `[]`
	fk.oldID, fk.hasCopy, fk.atOnce = 55, true, true
	start(t, m)
	p := get(m, "blocked/index.html")
	for _, want := range []string{"In your Library", "old.mkv", "1.5 GB", "kid.mkv", "French, no language tag", ">Fix and replace<", `data-old="55"`} {
		if !strings.Contains(p, want) {
			t.Errorf("no %q in:\n%s", want, p)
		}
	}
	// Agreeing to replace nothing, or another file, is not agreeing to this.
	for _, id := range []string{"0", "54"} {
		if a := get(m, "blocked/fix/6/4/"+id+"/a1d:eng.js"); !strings.Contains(a, "changed") {
			t.Errorf("replacing %s was accepted", id)
		}
	}
	// HolyArrs would replace the file its own record points to.
	fk.slotFile, m.titles = 44, map[int64]cachedTitle{}
	if p := get(m, "blocked/index.html"); !strings.Contains(p, "Rescan the title") || strings.Contains(p, ">Fix and replace<") {
		t.Errorf("page:\n%s", p)
	}
	fk.slotFile = 55
	// A replaced file that can't be brought back is never replaced.
	get(m, "blocked/fix/6/4/55/a1d:eng.a0.js")
	if j := ended(t, m); j.Status != stFailed || !strings.Contains(j.Error, "delete replaced files at once") || fk.placed != nil {
		t.Fatalf("job %+v", j)
	}
	fk.mu.Lock()
	fk.atOnce = false
	fk.mu.Unlock()
	get(m, "blocked/fix/6/4/55/a1d:eng.a0.js")
	if j := ended(t, m); j.Status != stDone || !strings.Contains(j.Result, "Recently deleted") || !fk.replaced {
		t.Fatalf("job %+v", j)
	}
}

func TestPresentAndUnread(t *testing.T) {
	v := view{entry: entry{Reason: "The file for S01E02 could not be placed: holds S01E02; inspected audio is wrong; choose a copy."}}
	if s := v.Said(); s != "Inspected audio is wrong." {
		t.Fatal(s)
	}
	files := []libFile{{ID: 1, SlotIDs: []int64{6}, State: "present"}, {ID: 2, SlotIDs: []int64{6}, State: "present"}, {ID: 3, SlotIDs: []int64{6}, State: "deleted"}, {ID: 4, SlotIDs: []int64{7}, State: "present"}}
	if n := present(files, 6); n != 2 {
		t.Fatal(n)
	}
	if s := unread("a/Patch Adams.m4v"); s != "audio could not be read" {
		t.Fatal(s)
	}
}

// The file is changed by someone else while the copy is written.
func TestReplaceChanged(t *testing.T) {
	m, fk, _ := setup(t, "English")
	fk.oldID = 56
	j := &job{SlotID: 6, DownloadID: 4, TitleID: 9, Replace: 55, Root: fk.movies}
	if err := m.mayReplace(context.Background(), j, "x"); err == nil {
		t.Fatal("another file would be replaced")
	}
	j.Replace = 0
	if err := m.mayReplace(context.Background(), j, "x"); err == nil {
		t.Fatal("a file that arrived meanwhile would be replaced")
	}
	if in, err := m.inLibrary(context.Background(), &job{SlotID: 6, TitleID: 9, Replace: 56}); err != nil || in {
		t.Fatal("the old file is not the imported one")
	}
}

// A refused download comes without a reason, so the file itself decides.
func TestRefused(t *testing.T) {
	m, fk, _ := setup(t, "English")
	fk.refused = true
	if p := get(m, "blocked/index.html"); !strings.Contains(p, "without telling plugins why") || !strings.Contains(p, ">Ready to fix<") {
		t.Fatalf("page:\n%s", p)
	}
	fk.oldID = 55 // never swap a file for one refused for reasons unknown
	if a := get(m, "blocked/fix/6/4/55/a1d:eng.js"); !strings.Contains(a, "won't replace") && !strings.Contains(a, "won\\u0027t replace") {
		t.Fatalf("answer %s", a)
	}
	fk.oldID = 0
	fk.audio = `["fr"]`
	m.titles = map[int64]cachedTitle{}
	if p := get(m, "blocked/index.html"); strings.Contains(p, "Kid") || !strings.Contains(p, "Nothing here") {
		t.Fatalf("page:\n%s", p)
	}
}

func TestRestart(t *testing.T) {
	m, fk, _ := setup(t, "English")
	j := &job{SlotID: 6, DownloadID: 4, TitleID: 9, Root: fk.movies, Status: stWorking, Updated: time.Now()}
	os.MkdirAll(j.dir(), 0o755)
	os.WriteFile(filepath.Join(j.dir(), "half.mkv"), []byte("x"), 0o644)
	m.jobs[6] = j
	m.save()
	n := New(m.cfg)
	if got := n.snapshot()[6]; got.Status != stFailed || !strings.Contains(got.Error, "Press Fix again") {
		t.Fatalf("job %+v", got)
	}
	if _, err := os.Stat(filepath.Join(fk.movies, TempDir)); !os.IsNotExist(err) {
		t.Fatal("half written copy left behind")
	}
}

func TestLocate(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "movies", "X"), 0o755)
	want := filepath.Join(root, "movies", "X")
	for _, p := range []string{want, "/downloads/movies/X", `D:\dl\movies\X`, "/movies/X"} {
		if got := locate(root, p); got != want {
			t.Errorf("locate(%q) = %q", p, got)
		}
	}
	for _, p := range []string{"", "/downloads/movies/Y", "/a/../../X"} {
		if got := locate(root, p); got != "" {
			t.Errorf("locate(%q) = %q", p, got)
		}
	}
}

func TestEpisodesOf(t *testing.T) {
	for name, want := range map[string]string{
		"Show.S01E02.1080p.mkv": "1 [2]", "show s01e02e03.mkv": "1 [2 3]", "Show.S01E02-E03.mkv": "1 [2 3]",
		"Show.S01E02-03.mkv": "1 [2 3]", "Movie.2010.1080p.mkv": "0 []", "Show.S01E02.720p.x264.mkv": "1 [2]", "Show - s2e10 - Name.mkv": "2 [10]",
	} {
		s, e := episodesOf(name)
		if got := fmt.Sprint(s, " ", e); got != want && got != strings.Replace(want, " ", "  ", 1) {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}

func TestGuessLanguage(t *testing.T) {
	for name, want := range map[string]string{"English 5.1": "eng", "Français (VFF)": "fre", "Stereo": "", "English / French": "", "Commentary by Cat": "", "ENG DTS": "eng",
		"Anglais AC3 5.1": "eng", "Inglés": "eng", "Englisch (Forced)": "eng", "VFF AC3": "fre", "VFQ 2.0": "fre", "Français forcé": "fre", "Castellano DTS": "spa",
		"Español (Latino)": "spa", "Deutsch": "ger", "Allemand": "ger", "Italiano AC3": "ita", "Engels": "eng", "Anglais / VF": "", "VF": "fre", "Surround VFX": ""} {
		if got := media.GuessLanguage(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// The page asks for progress and pictures by themselves, so it never reloads.
func TestProgressAndPoster(t *testing.T) {
	m, fk, _ := setup(t, "English")
	if a := get(m, "blocked/progress.js"); a != "mm([]);" {
		t.Fatalf("answer %s", a)
	}
	m.jobs[6] = &job{SlotID: 6, DownloadID: 4, TitleID: 9, Name: "</script>", Status: stWorking, progress: 42}
	if a := get(m, "blocked/progress.js"); !strings.Contains(a, `"key":"6-4"`) || !strings.Contains(a, `"percent":42`) || strings.Contains(a, "</script>") {
		t.Fatalf("answer %s", a)
	}
	// HolyArrs' own cover first, kept for a while.
	a := m.Serve(context.Background(), "blocked/poster/9.jpg")
	if a.Status != 200 || string(a.Body) != fakeCover || fk.covers != 1 {
		t.Fatalf("poster %d %q", a.Status, a.Body)
	}
	m.Serve(context.Background(), "blocked/poster/9.jpg")
	if fk.covers != 1 {
		t.Fatal("the cover was fetched again")
	}
	// Without permission: the picture next to the title's files, or none.
	os.RemoveAll(filepath.Join(m.cfg.DataDir, "posters"))
	fk.noCover, fk.oldID, m.titles = true, 55, map[int64]cachedTitle{}
	bare := func() { m.bare = map[int64]time.Time{} }
	if a := m.Serve(context.Background(), "blocked/poster/9.jpg"); a.Status != 404 {
		t.Fatalf("poster %d", a.Status)
	}
	os.MkdirAll(filepath.Join(fk.movies, "Kid"), 0o755)
	os.WriteFile(filepath.Join(fk.movies, "Kid", "poster.jpg"), []byte("no picture"), 0o644)
	bare()
	if a := m.Serve(context.Background(), "blocked/poster/9.jpg"); a.Status != 404 {
		t.Fatal("a file that is no picture was served")
	}
	os.WriteFile(filepath.Join(fk.movies, "Kid", "poster.jpg"), []byte(fakeCover+"2"), 0o644)
	if a := m.Serve(context.Background(), "blocked/poster/9.jpg"); a.Status != 404 {
		t.Fatal("a title known to have no cover was looked at again at once")
	}
	bare()
	if a := m.Serve(context.Background(), "blocked/poster/9.jpg"); a.Status != 200 || string(a.Body) != fakeCover+"2" {
		t.Fatalf("poster %d", a.Status)
	}
	if a := m.Serve(context.Background(), "blocked/poster/../x.jpg"); a.Status != 404 {
		t.Fatal("odd path served")
	}
}
