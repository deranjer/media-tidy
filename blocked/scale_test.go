package blocked

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/library"
)

// readSoFar is how much this process has read, where Linux says so.
func readSoFar() (n int64) {
	b, _ := os.ReadFile("/proc/self/io")
	fmt.Sscanf(string(b), "rchar: %d", &n)
	return n
}

// A long Review: 25 movies held up over their audio, and 25 refused for
// reasons no track can answer.
func TestManyBlocked(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	const n = 25
	root := t.TempDir()
	movies, dl := filepath.Join(root, "media"), filepath.Join(root, "dl")
	os.MkdirAll(movies, 0o755)
	one := filepath.Join(root, "one.mkv")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=96x64", "-f", "lavfi", "-i", "sine=d=2",
		"-c:v", "mpeg4", "-c:a", "aac", "-metadata:s:a:0", "title=English", one).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	video, _ := os.ReadFile(one)
	var review, refused, raw []string
	for i := 1; i <= n; i++ {
		dir := filepath.Join(dl, fmt.Sprintf("m%d", i))
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "a.mkv"), video, 0o644)
		review = append(review, fmt.Sprintf(`{"slot_id":%d,"title_id":%d,"title":"M%d","version":"Main","reason":"Audio languages missing.","kind":"movie","download_id":%d}`, i, i, i, i))
		refused = append(refused, fmt.Sprintf(`{"id":%d,"phase":"import_refused","kind":"movie","title_id":%d,"title":"R%d","version":"Main","refused_why":"It plays 60 min but the title runs 155 min."}`, 100+i, 100+i, i))
		raw = append(raw, fmt.Sprintf(`{"ID":%d,"SavePath":"/dl","FilesSeen":[{"name":"m%d/a.mkv","size":%d}]}`, i, i, len(video)))
	}
	var mu sync.Mutex
	calls := map[string]int{}
	number := regexp.MustCompile(`\d+`)
	taken := func() (all int, by map[string]int) {
		mu.Lock()
		defer mu.Unlock()
		by, calls = calls, map[string]int{}
		for _, c := range by {
			all += c
		}
		return all, by
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/api/v1")
		mu.Lock()
		calls[number.ReplaceAllString(p, "N")]++
		mu.Unlock()
		switch {
		case p == "/needs-decision":
			fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(review, ","))
		case p == "/downloads/view":
			fmt.Fprintf(w, `{"downloads":[%s]}`, strings.Join(refused, ","))
		case p == "/downloads":
			fmt.Fprintf(w, `{"downloads":[%s]}`, strings.Join(raw, ","))
		case p == "/library-folders":
			fmt.Fprintf(w, `{"library_folders":[{"id":3,"path":%q}]}`, movies)
		case strings.HasSuffix(p, "/copies"):
			w.Write([]byte(`{"files":[],"versions":[{"id":2,"label":"Main","library_folder_id":3,"audio_languages":["en"]}]}`))
		case strings.HasPrefix(p, "/titles/"):
			fmt.Fprintf(w, `{"kind":"movie","original_language":"en","versions":[],"slots":[{"id":%s,"version_id":2,"state":"wanted"}]}`, strings.TrimPrefix(p, "/titles/"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	api := &holyarrs.Client{Target: srv.URL, Token: "t", HTTP: srv.Client()}
	m := New(Config{API: api, Lib: &library.Library{API: api, Grants: map[string]string{"Movies": movies}}, Downloads: dl, DataDir: t.TempDir()})
	look := func(what string, most int) {
		t.Helper()
		from, at := readSoFar(), time.Now()
		if p := get(m, "blocked/index.html"); strings.Count(p, `class="primary fix"`) != n {
			t.Fatalf("%s: %d of %d can be fixed", what, strings.Count(p, `class="primary fix"`), n)
		}
		all, by := taken()
		t.Logf("%s: %d calls %v, %d kB read, %s", what, all, by, (readSoFar()-from)>>10, time.Since(at).Round(time.Millisecond))
		if all > most {
			t.Errorf("%s: %d calls, want %d at most", what, all, most)
		}
	}
	look("first look", 4+2*n)
	look("again", 3)
	m.Clean(time.Now().Add(2 * time.Minute)) // titles are asked for again, files not read
	look("minutes later", 3+2*n)

	// Pressing Fix looks at that one title afresh, and leaves the others be.
	if a := get(m, "blocked/fix/6/6/0/a0d:eng.js"); a != `mm({"error":""});` {
		t.Fatalf("answer %s", a)
	}
	if all, by := taken(); all > 5 {
		t.Errorf("Fix: %d calls %v", all, by)
	}
	look("after Fix", 3)

	// Nothing a track can answer: the paths of downloads aren't even asked for.
	review = nil
	m.jobs = map[int64]*job{}
	get(m, "blocked/index.html")
	if all, by := taken(); all != 2 {
		t.Errorf("nothing to fix: %d calls %v", all, by)
	}
}
