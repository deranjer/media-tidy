// Package blocked is the plugin's Fix blocked imports page. It lists the
// downloads HolyArrs would not import, says which ones a track or language
// change can fix, writes a corrected copy into the Library folder and has
// HolyArrs import that by hand. The download itself is never changed.
package blocked

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/rules"
)

// TempDir is the folder, at the top of a Library folder, that corrected
// copies are written in. HolyArrs' import by hand reads Library folders, and
// its scans skip folders whose name starts with a dot.
const TempDir = ".media-tidy-import"

// Config for a Manager.
type Config struct {
	API       *holyarrs.Client
	Lib       *library.Library
	Downloads string        // the Downloads folder; "" when not granted
	Work      *sync.Mutex   // one rewrite at a time across the plugin
	Probes    *apply.Probes // shared across the plugin
	DataDir   string
	Log       *slog.Logger
	// The names the page suggests, from the owner's settings.
	TidyNames, TidyChapters bool
}

// HolyArrs' own play length limits (importer/file_checks.go).
const (
	runtimeCheckFloor = 20 // minutes; shorter titles are not checked
	runtimeShare      = 0.15
	runtimeFloorSecs  = 12 * 60
	runtimeLongShare  = 0.50
	runtimeLongFloor  = 30 * 60
)

const (
	stQueued    = "queued"
	stWorking   = "working"
	stImporting = "importing"
	stDone      = "done"
	stFailed    = "failed"
)

type job struct {
	SlotID     int64     `json:"slot_id"`
	DownloadID int64     `json:"download_id"`
	TitleID    int64     `json:"title_id"`
	Name       string    `json:"name"` // title, year and episode, for showing
	Src        string    `json:"src"`
	Root       string    `json:"root"` // the Library folder it goes to
	Spec       string    `json:"spec"`
	Need       []string  `json:"need"` // languages, one or all of which it must have
	Any        bool      `json:"any"`
	Replace    int64     `json:"replace,omitempty"` // the file it takes the place of
	Status     string    `json:"status"`
	Error      string    `json:"error,omitempty"`
	Result     string    `json:"result,omitempty"`
	Updated    time.Time `json:"updated"`
	progress   int
}

func (j *job) busy() bool {
	return j.Status == stQueued || j.Status == stWorking || j.Status == stImporting
}

func (j *job) dir() string {
	return filepath.Join(j.Root, TempDir, fmt.Sprintf("%d-%d", j.DownloadID, j.SlotID))
}

type cachedTitle struct {
	at time.Time
	t  *title
}

// Manager lists blocked imports and runs fixes, one at a time.
type Manager struct {
	cfg    Config
	mu     sync.Mutex
	jobs   map[int64]*job      // by Slot
	bare   map[int64]time.Time // titles without a cover, and when that was seen
	titles map[int64]cachedTitle
	queue  chan int64
}

func New(cfg Config) *Manager {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Probes == nil {
		cfg.Probes = &apply.Probes{}
	}
	m := &Manager{cfg: cfg, jobs: map[int64]*job{}, bare: map[int64]time.Time{}, titles: map[int64]cachedTitle{}, queue: make(chan int64, 1000)}
	if b, err := os.ReadFile(m.statePath()); err == nil {
		var saved []*job
		if err := json.Unmarshal(b, &saved); err != nil {
			cfg.Log.Warn("fixes file unreadable, starting fresh", "err", err)
		}
		for _, j := range saved {
			if j.Status == stQueued || j.Status == stWorking {
				m.drop(j)
				j.Status, j.Error = stFailed, "Stopped before it finished because the plugin restarted. Press Fix again."
			}
			m.jobs[j.SlotID] = j
		}
	}
	return m
}

func (m *Manager) statePath() string { return filepath.Join(m.cfg.DataDir, "blocked.json") }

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

func (m *Manager) set(j *job, status, text string) {
	m.mu.Lock()
	j.Status, j.Updated, j.Error, j.Result = status, time.Now(), "", ""
	if status == stFailed {
		j.Error = text
	} else {
		j.Result = text
	}
	m.save()
	m.mu.Unlock()
}

// drop deletes a job's copy, and the folder above when that leaves it empty.
func (m *Manager) drop(j *job) {
	if j.Root == "" {
		return
	}
	if err := os.RemoveAll(j.dir()); err != nil {
		m.cfg.Log.Warn("deleting a corrected copy failed", "folder", j.dir(), "err", err)
	}
	os.Remove(filepath.Join(j.Root, TempDir)) // only when empty
}

type version struct {
	ID       int64    `json:"id"`
	Label    string   `json:"label"`
	FolderID int64    `json:"library_folder_id"`
	Audio    []string `json:"audio_languages"`
	LookOnly bool     `json:"look_only"`
}

// title is what the page needs of one title.
type title struct {
	Files    []libFile `json:"-"`
	Kind     string    `json:"kind"`
	Name     string    `json:"name"`
	Year     int       `json:"year"`
	Original string    `json:"original_language"`
	Artwork  []string  `json:"artwork"`
	Runtime  int       `json:"runtime_minutes"`
	Versions []version `json:"versions"`
	Slots    []struct {
		ID        int64  `json:"id"`
		VersionID int64  `json:"version_id"`
		State     string `json:"state"`
		File      *struct {
			ID int64
		} `json:"file"`
	} `json:"slots"`
}

// slotFile is the file HolyArrs would replace: the one its Slot points to. It
// is 0 when HolyArrs doesn't say.
func (t *title) slotFile(slotID int64) int64 {
	for _, s := range t.Slots {
		if s.ID == slotID && s.File != nil {
			return s.File.ID
		}
	}
	return 0
}

// libFile is one of the title's files.
type libFile struct {
	ID           int64
	SlotIDs      []int64
	RelativePath string
	Size         int64
	State        string
	Protected    bool
}

type copies struct {
	Files    []libFile `json:"files"`
	Versions []version `json:"versions"`
}

func (m *Manager) copies(ctx context.Context, titleID int64) (copies, error) {
	var out copies
	err := m.cfg.API.Get(ctx, fmt.Sprintf("/api/v1/titles/%d/copies", titleID), &out)
	return out, err
}

// current is the file a Slot has now, or nil.
func current(files []libFile, slotID int64) *libFile {
	for i, f := range files {
		if f.State != "present" {
			continue
		}
		for _, s := range f.SlotIDs {
			if s == slotID {
				return &files[i]
			}
		}
	}
	return nil
}

// present counts the files a Slot has now.
func present(files []libFile, slotID int64) int {
	n := 0
	for _, f := range files {
		if current([]libFile{f}, slotID) != nil {
			n++
		}
	}
	return n
}

func (m *Manager) title(ctx context.Context, id int64) (*title, error) {
	m.mu.Lock()
	c, ok := m.titles[id]
	m.mu.Unlock()
	if ok && time.Since(c.at) < time.Minute {
		return c.t, nil
	}
	var t title
	if err := m.cfg.API.Get(ctx, fmt.Sprintf("/api/v1/titles/%d", id), &t); err != nil {
		return nil, err
	}
	// The title itself leaves out its Library folders for plugins; the list
	// of its files names them.
	files, err := m.copies(ctx, id)
	if err != nil {
		return nil, err
	}
	t.Versions, t.Files = files.Versions, files.Files
	m.mu.Lock()
	m.titles[id] = cachedTitle{time.Now(), &t}
	m.mu.Unlock()
	return &t, nil
}

// forget makes the next look at a title ask HolyArrs again.
func (m *Manager) forget(titleID int64) {
	m.mu.Lock()
	delete(m.titles, titleID)
	m.mu.Unlock()
}

type episode struct {
	SlotID  int64  `json:"slot_id"`
	Season  int    `json:"season"`
	Episode int    `json:"episode"`
	Label   string `json:"label"`
	State   string `json:"state"`
}

// entry is one Slot whose download was not imported.
type entry struct {
	SlotID, DownloadID, TitleID int64
	Title, Version, Kind        string
	Year                        int
	Reason                      string
	HasCopy                     bool
	Folder                      string     // the download's folder or file
	Files                       []seenFile // its files, as the Downloader sees them
	File                        string     // the one video, when HolyArrs names it
	Episode                     *episode
}

type seenFile struct {
	path string // with the save folder
	name string
	size int64
}

func (e entry) name() string {
	n := e.Title
	if e.Year > 0 {
		n += fmt.Sprintf(" (%d)", e.Year)
	}
	if e.Episode != nil {
		n += " " + e.Episode.Label
	}
	return n
}

func hasFile(slotState string) bool { return slotState == "in_library" || slotState == "better_wanted" }

// entries reads the imports waiting in Review and the refused ones.
func (m *Manager) entries(ctx context.Context) ([]entry, error) {
	var dec struct {
		Items []struct {
			SlotID       int64    `json:"slot_id"`
			TitleID      int64    `json:"title_id"`
			Title        string   `json:"title"`
			Year         int      `json:"year"`
			Version      string   `json:"version"`
			Reason       string   `json:"reason"`
			HasCopy      bool     `json:"has_copy"`
			Kind         string   `json:"kind"`
			Episode      *episode `json:"episode"`
			DownloadID   int64    `json:"download_id"`
			ImportFile   string   `json:"import_file"`
			ImportFolder string   `json:"import_folder"`
		} `json:"items"`
	}
	if err := m.cfg.API.Get(ctx, "/api/v1/needs-decision", &dec); err != nil {
		return nil, fmt.Errorf("reading Review: %w", err)
	}
	var view struct {
		Downloads []struct {
			ID        int64     `json:"id"`
			Phase     string    `json:"phase"`
			TitleID   int64     `json:"title_id"`
			Title     string    `json:"title"`
			Year      int       `json:"year"`
			Version   string    `json:"version"`
			Kind      string    `json:"kind"`
			Refused   string    `json:"refused_why"`
			SlotState string    `json:"slot_state"`
			Episodes  []episode `json:"episodes"`
		} `json:"downloads"`
	}
	if err := m.cfg.API.Get(ctx, "/api/v1/downloads/view", &view); err != nil {
		return nil, fmt.Errorf("reading downloads: %w", err)
	}
	// Most imports wait for reasons no track can answer. Only those that one
	// can, or that a fix is known for, are worth looking up.
	fixes := map[int64]bool{}
	for _, j := range m.snapshot() {
		fixes[j.DownloadID] = true
	}
	worth := func(download int64, reason string) bool { return reason == "" || aboutAudio(reason) || fixes[download] }
	any := false
	for _, i := range dec.Items {
		any = any || i.DownloadID != 0 && worth(i.DownloadID, i.Reason)
	}
	for _, d := range view.Downloads {
		any = any || d.Phase == "import_refused" && worth(d.ID, d.Refused)
	}
	if !any {
		return nil, nil
	}
	// The view leaves the paths out for plugins; the plain list has them.
	var raw struct {
		Downloads []struct {
			ID        int64
			SavePath  string
			FilesSeen []struct {
				Name string `json:"name"`
				Size int64  `json:"size"`
			}
		} `json:"downloads"`
	}
	if err := m.cfg.API.Get(ctx, "/api/v1/downloads?limit=500", &raw); err != nil {
		return nil, fmt.Errorf("reading downloads: %w", err)
	}
	folders, files := map[int64]string{}, map[int64][]seenFile{}
	for _, d := range raw.Downloads {
		folders[d.ID] = d.SavePath
		for _, f := range d.FilesSeen {
			files[d.ID] = append(files[d.ID], seenFile{strings.TrimRight(d.SavePath, `/\`) + "/" + f.Name, f.Name, f.Size})
		}
	}
	var out []entry
	seen := map[int64]bool{}
	for _, i := range dec.Items {
		if i.DownloadID == 0 || (i.Kind != "movie" && i.Kind != "show") {
			continue // nothing arrived, or music
		}
		e := entry{SlotID: i.SlotID, DownloadID: i.DownloadID, TitleID: i.TitleID, Title: i.Title, Version: i.Version, Kind: i.Kind,
			Year: i.Year, Reason: i.Reason, HasCopy: i.HasCopy, Folder: i.ImportFolder, File: i.ImportFile, Files: files[i.DownloadID], Episode: i.Episode}
		if e.Folder == "" {
			e.Folder = folders[i.DownloadID]
		}
		seen[e.SlotID] = true
		out = append(out, e)
	}
	for _, d := range view.Downloads {
		if d.ID == 0 || d.Phase != "import_refused" || !worth(d.ID, d.Refused) || (d.Kind != "movie" && d.Kind != "show") {
			continue
		}
		e := entry{DownloadID: d.ID, TitleID: d.TitleID, Title: d.Title, Year: d.Year, Version: d.Version, Kind: d.Kind,
			Reason: d.Refused, HasCopy: hasFile(d.SlotState), Folder: folders[d.ID], Files: files[d.ID]}
		if d.Kind == "show" {
			for _, ep := range d.Episodes {
				if ep.SlotID == 0 || seen[ep.SlotID] {
					continue
				}
				seen[ep.SlotID] = true
				one := e
				one.SlotID, one.Episode, one.HasCopy = ep.SlotID, &ep, hasFile(ep.State)
				out = append(out, one)
			}
			continue
		}
		t, err := m.title(ctx, d.TitleID)
		if err != nil {
			continue
		}
		for _, v := range t.Versions {
			for _, s := range t.Slots {
				if v.Label == d.Version && s.VersionID == v.ID {
					e.SlotID, e.HasCopy = s.ID, hasFile(s.State)
				}
			}
		}
		if e.SlotID > 0 && !seen[e.SlotID] {
			seen[e.SlotID] = true
			out = append(out, e)
		}
	}
	return out, nil
}

// locate finds a path of the Downloader's, or of HolyArrs', in the Downloads
// folder. The Downloader may know the same folder by another name, so each
// shorter end of the path is tried until one is there.
func locate(root, p string) string {
	if root == "" || p == "" {
		return ""
	}
	if rel, err := filepath.Rel(root, p); err == nil && filepath.IsLocal(rel) {
		if _, err := os.Stat(p); err == nil && rel != "." {
			return p
		}
		return ""
	}
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	for i := range parts {
		rel := filepath.Join(parts[i:]...)
		if !filepath.IsLocal(rel) {
			continue
		}
		full := filepath.Join(root, rel)
		if _, err := os.Stat(full); err == nil {
			return full
		}
	}
	return ""
}

var (
	videoExt  = regexp.MustCompile(`(?i)\.(mkv|mk3d|webm|mp4|m4v|avi|ts|m2ts|mov|wmv|mpe?g)$`)
	sampleRe  = regexp.MustCompile(`(?i)(^|[^a-z])sample([^a-z]|$)`)
	episodeRe = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,4})[ ._-]?((?:e\d{1,4}[ ._-]?(?:-?e?\d{1,4}(?:[ ._-]|$))?)+)`)
	numberRe  = regexp.MustCompile(`\d+`)
)

// videos lists the videos at p, a folder or one file, samples left out.
func videos(p string) []string {
	var out []string
	n := 0
	filepath.WalkDir(p, func(f string, d os.DirEntry, err error) error {
		if n++; n > 5000 {
			return filepath.SkipAll
		}
		if err != nil || !d.Type().IsRegular() || !videoExt.MatchString(f) {
			return nil
		}
		rel, _ := filepath.Rel(filepath.Dir(p), f)
		if !sampleRe.MatchString(rel) {
			out = append(out, f)
		}
		return nil
	})
	return out
}

// episodesOf reads the season and episodes a file name holds.
func episodesOf(name string) (season int, eps []int) {
	x := episodeRe.FindStringSubmatch(name)
	if x == nil {
		return 0, nil
	}
	season, _ = strconv.Atoi(x[1])
	for _, n := range numberRe.FindAllString(x[2], -1) {
		e, _ := strconv.Atoi(n)
		eps = append(eps, e)
	}
	return season, eps
}

// source finds the video to import for e, or says why there is none.
func (m *Manager) source(e entry) (string, string) {
	if m.cfg.Downloads == "" {
		return "", "Media Tidy has no Downloads folder, so it can't look at the file. Pick it on the Plugins page."
	}
	vs, why := m.candidates(e)
	if why != "" {
		return "", why
	}
	if e.File != "" {
		for _, v := range vs {
			if filepath.Base(v) == e.File {
				vs = []string{v}
				break
			}
		}
	}
	if e.Episode != nil {
		var hit []string
		for _, v := range vs {
			s, eps := episodesOf(filepath.Base(v))
			if s != e.Episode.Season {
				continue
			}
			for _, n := range eps {
				if n == e.Episode.Episode {
					if len(eps) > 1 {
						return "", "This file holds more than one episode. Match it by hand in Review."
					}
					hit = append(hit, v)
				}
			}
		}
		if len(hit) == 0 && len(vs) == 1 {
			if _, eps := episodesOf(filepath.Base(vs[0])); len(eps) == 0 {
				hit = vs // one video for one episode, with no number in its name
			}
		}
		vs = hit
	}
	switch {
	case len(vs) == 0:
		return "", "No video for this was found in the download."
	case len(vs) > 1:
		return "", "The download holds more than one video that could be this. Match the files by hand in Review."
	}
	if _, err := apply.BackendFor(vs[0]); err != nil {
		return "", "This file format is unsupported. Media Tidy can change Matroska, MP4, M4V and MOV files."
	}
	return vs[0], ""
}

// candidates are the download's videos, samples left out.
func (m *Manager) candidates(e entry) ([]string, string) {
	const gone = "The download isn't in the Downloads folder you gave Media Tidy, or its files are gone."
	if len(e.Files) == 0 {
		at := locate(m.cfg.Downloads, e.Folder)
		if at == "" || same(at, m.cfg.Downloads) {
			return nil, gone
		}
		return videos(at), ""
	}
	var out []string
	named := false
	for _, f := range e.Files {
		if !videoExt.MatchString(f.path) || sampleRe.MatchString(filepath.Base(f.path)) {
			continue
		}
		named = true
		p := locate(m.cfg.Downloads, f.path)
		if st, err := os.Stat(p); p != "" && err == nil && st.Mode().IsRegular() && (f.size == 0 || st.Size() == f.size) {
			out = append(out, p)
		}
	}
	if !named {
		// Archives: HolyArrs or the Downloader unpacked them in the folder.
		save, _ := strings.CutSuffix(e.Files[0].path, e.Files[0].name)
		top, _, nested := strings.Cut(e.Files[0].name, "/")
		if at := locate(m.cfg.Downloads, save+top); nested && at != "" {
			return videos(at), ""
		}
	}
	if named && len(out) == 0 {
		return nil, gone
	}
	return out, ""
}

func same(a, b string) bool { return filepath.Clean(a) == filepath.Clean(b) }

// need is the languages a file must have before it may go in: every one the
// Version asks for, or else (any) the title's own language.
func (t *title) need(version string) (langs []string, any bool, folder int64, lookOnly bool) {
	for _, v := range t.Versions {
		if v.Label != version {
			continue
		}
		folder, lookOnly = v.FolderID, v.LookOnly
		if len(v.Audio) > 0 {
			return v.Audio, false, folder, lookOnly
		}
	}
	if t.Original != "" {
		return []string{t.Original}, true, folder, lookOnly
	}
	return nil, false, folder, lookOnly
}

// missing is the languages of need that no audio track of p would carry.
func missing(f *media.File, p media.Plan, need []string) []string {
	var out []string
	for _, n := range need {
		found := false
		for _, pt := range p.Tracks {
			t, _ := f.Track(pt.Number)
			if t.Type != media.Audio {
				continue
			}
			lang := t.Language
			if pt.Language != "" {
				lang = pt.Language
			} else if t.Untagged {
				lang = "und" // only a guess until someone says so
			}
			found = found || media.SameLanguage(lang, n)
		}
		if !found {
			out = append(out, n)
		}
	}
	return out
}

func short(f *media.File, p media.Plan, need []string, any bool) []string {
	miss := missing(f, p, need)
	if any && len(miss) < len(need) {
		return nil
	}
	return miss
}

func names(langs []string) string {
	var out []string
	for _, l := range langs {
		out = append(out, media.LanguageName(l))
	}
	return strings.Join(out, " and ")
}

// lengthOff repeats HolyArrs' play length check, which an import by hand
// skips, so Fix never lets a wrong or fake movie in.
func lengthOff(seconds float64, minutes int) string {
	if seconds <= 0 || minutes < runtimeCheckFloor {
		return ""
	}
	want := float64(minutes * 60)
	if seconds >= want-max(want*runtimeShare, runtimeFloorSecs) && seconds <= want+max(want*runtimeLongShare, runtimeLongFloor) {
		return ""
	}
	return fmt.Sprintf("It also plays %d min but the title runs %d min, so it may not be the right movie. Check it in Review.", int(seconds+30)/60, minutes)
}

// Queue starts a fix. replace is the file the person agreed to replace, or 0;
// it must be the one the title has.
func (m *Manager) Queue(ctx context.Context, slotID, downloadID, replace int64, spec string) error {
	list, err := m.entries(ctx)
	if err != nil {
		return err
	}
	for _, e := range list {
		if e.SlotID != slotID || e.DownloadID != downloadID {
			continue
		}
		m.forget(e.TitleID) // decide on fresh facts
		v := m.view(ctx, e)
		if !v.Ready {
			return errors.New(v.Why)
		}
		if v.replaceID() != replace {
			return errors.New("The title's file in your Library changed. Look at the page again before you press Fix.")
		}
		f, err := m.cfg.Probes.Probe(v.src)
		if err != nil {
			return err
		}
		plan, err := rules.Explicit(f, spec)
		if err != nil {
			return err
		}
		if miss := short(f, plan, v.need, v.any); len(miss) > 0 {
			return fmt.Errorf("No audio track would be %s, so HolyArrs' rule would still not be met. Pick the language of the right track first.", names(miss))
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if old := m.jobs[slotID]; old != nil && old.busy() {
			return nil
		}
		select {
		case m.queue <- slotID:
		default:
			return errors.New("Too many fixes are waiting. Try again later.")
		}
		m.jobs[slotID] = &job{SlotID: slotID, DownloadID: downloadID, TitleID: e.TitleID, Name: e.name(), Src: v.src, Root: v.root,
			Spec: spec, Need: v.need, Any: v.any, Replace: replace, Status: stQueued, Updated: time.Now()}
		m.save()
		return nil
	}
	return errors.New("That import is no longer blocked.")
}

// Run works through the queue until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	m.settle(ctx)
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
			start := time.Now()
			err := m.fix(ctx, j)
			if m.cfg.Work != nil {
				m.cfg.Work.Unlock()
			}
			if ctx.Err() != nil {
				if j.Status != stImporting {
					m.drop(j)
				}
				return // settled or failed at the next start
			}
			m.drop(j)
			m.forget(j.TitleID)
			if err != nil {
				m.cfg.Log.Error("fixing a blocked import failed", "title", j.Name, "err", err)
				m.set(j, stFailed, err.Error())
				continue
			}
			m.cfg.Log.Info("fixed a blocked import", "title", j.Name, "took", time.Since(start).Round(time.Second))
		}
	}
}

// settle finds out how imports ended that a restart cut off.
func (m *Manager) settle(ctx context.Context) {
	m.mu.Lock()
	var open []*job
	for _, j := range m.jobs {
		if j.Status == stImporting {
			open = append(open, j)
		}
	}
	m.mu.Unlock()
	for _, j := range open {
		in, err := m.inLibrary(ctx, j)
		switch {
		case err != nil:
			m.set(j, stFailed, "The plugin restarted during the import. Check the title in your Library before trying again.")
		case in:
			m.set(j, stDone, "Imported.")
		default:
			m.set(j, stFailed, "Stopped before it finished because the plugin restarted. Press Fix again.")
		}
		m.drop(j)
	}
}

// inLibrary says whether j's Slot has a file.
func (m *Manager) inLibrary(ctx context.Context, j *job) (bool, error) {
	files, err := m.copies(ctx, j.TitleID)
	if err != nil {
		return false, err
	}
	c := current(files.Files, j.SlotID)
	return c != nil && c.ID != j.Replace, nil
}

func (m *Manager) fix(ctx context.Context, j *job) error {
	m.set(j, stWorking, "")
	b, err := apply.BackendFor(j.Src)
	if err != nil {
		return err
	}
	src, err := b.Probe(j.Src)
	if err != nil {
		return err
	}
	plan, err := rules.Explicit(src, j.Spec)
	if err != nil {
		return err
	}
	// The download's folder name comes along: HolyArrs reads the quality from
	// it when the file's own name says nothing.
	dir := filepath.Join(j.dir(), filepath.Base(filepath.Dir(j.Src)))
	if err := os.RemoveAll(j.dir()); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := m.mayReplace(ctx, j, dir); err != nil {
		return err
	}
	out := filepath.Join(dir, filepath.Base(j.Src))
	pctx := media.WithProgress(ctx, func(done, total int64) {
		if total > 0 {
			m.mu.Lock()
			j.progress = int(done * 100 / total)
			m.mu.Unlock()
		}
	})
	if _, err := apply.ToFile(pctx, b, src, out, plan, true); err != nil {
		return err
	}
	// HolyArrs checks no languages on an import by hand, so read the copy
	// again and check them here.
	got, err := b.Probe(out)
	if err != nil {
		return fmt.Errorf("reading the corrected copy: %w", err)
	}
	if miss := short(got, tagged(got), j.Need, j.Any); len(miss) > 0 {
		return fmt.Errorf("the corrected copy has no %s audio, so it was not imported", names(miss))
	}
	if err := copySides(ctx, j.Src, dir); err != nil {
		return fmt.Errorf("copying the subtitle files: %w", err)
	}
	// Writing took a while: look again before anything is replaced.
	if err := m.mayReplace(ctx, j, dir); err != nil {
		return err
	}
	m.set(j, stImporting, "")
	var ans struct {
		Results []struct {
			Outcome string `json:"outcome"`
			Error   string `json:"error"`
		} `json:"results"`
	}
	_, err = m.cfg.API.Patient(2*time.Hour).Send(ctx, "POST", "/api/v1/manual-import", map[string]any{"items": []map[string]any{
		{"path": out, "slot_id": j.SlotID, "title_id": j.TitleID, "mode": "move", "replace": j.Replace > 0}}}, &ans)
	var se *holyarrs.StatusError
	switch {
	case errors.As(err, &se) && se.Status == 403:
		return errors.New("HolyArrs refused: approve Media Tidy's new permissions on the Plugins page, and check that it has this Library folder")
	case errors.As(err, &se):
		return err
	case err != nil:
		// No answer: it may still have gone in.
		if in, e := m.inLibrary(ctx, j); e != nil || !in {
			return fmt.Errorf("HolyArrs did not answer: %w", err)
		}
	case len(ans.Results) != 1 || ans.Results[0].Outcome != "placed":
		why := "no reason given"
		if len(ans.Results) == 1 && ans.Results[0].Error != "" {
			why = ans.Results[0].Error
		}
		return errors.New("HolyArrs did not import it: " + why)
	}
	var langs []string
	for _, t := range got.Tracks {
		if t.Type == media.Audio {
			langs = append(langs, media.LanguageName(t.Language))
		}
	}
	text := "Imported. Audio: " + strings.Join(langs, ", ") + "."
	if j.Replace > 0 {
		text += " The old file is in HolyArrs' Recently deleted."
	}
	m.set(j, stDone, text)
	return nil
}

// mayReplace makes sure the title still has the file the person agreed to
// replace (or none), and that HolyArrs keeps a replaced file for a while.
func (m *Manager) mayReplace(ctx context.Context, j *job, dir string) error {
	files, err := m.copies(ctx, j.TitleID)
	if err != nil {
		return err
	}
	now := int64(0)
	if c := current(files.Files, j.SlotID); c != nil {
		now = c.ID
	}
	if now != j.Replace || present(files.Files, j.SlotID) > 1 {
		return errors.New("the title's file in your Library changed, so nothing was imported")
	}
	if j.Replace == 0 {
		return nil
	}
	var scan struct {
		AtOnce *bool `json:"delete_at_once"`
	}
	if _, err := m.cfg.API.Send(ctx, "POST", "/api/v1/manual-import/scan", map[string]any{"path": dir}, &scan); err != nil {
		return fmt.Errorf("asking HolyArrs whether it keeps replaced files: %w", err)
	}
	if scan.AtOnce == nil || *scan.AtOnce {
		return errors.New("HolyArrs is set to delete replaced files at once, so your current file could not be brought back. Nothing was changed")
	}
	return nil
}

// copySides brings along subtitle files named after the video.
func copySides(ctx context.Context, src, dir string) error {
	stem := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	list, err := os.ReadDir(filepath.Dir(src))
	if err != nil {
		return err
	}
	for _, e := range list {
		if !e.Type().IsRegular() || !strings.HasPrefix(e.Name(), stem+".") {
			continue
		}
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".srt", ".ass", ".ssa", ".sub", ".idx", ".vtt", ".sup", ".smi":
		default:
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(filepath.Dir(src), e.Name()), filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// Clean forgets old results.
func (m *Manager) Clean(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, t := range m.titles {
		if now.Sub(t.at) > time.Minute {
			delete(m.titles, id)
		}
	}
	for id, at := range m.bare {
		if now.Sub(at) > bareAge {
			delete(m.bare, id)
		}
	}
	if m.cfg.DataDir != "" {
		// Covers nobody has looked at since they went stale.
		dir := filepath.Join(m.cfg.DataDir, "posters")
		list, _ := os.ReadDir(dir)
		for _, f := range list {
			if st, err := f.Info(); err == nil && now.Sub(st.ModTime()) > posterAge {
				os.Remove(filepath.Join(dir, f.Name()))
			}
		}
	}
	n := len(m.jobs)
	for id, j := range m.jobs {
		if !j.busy() && now.Sub(j.Updated) > 7*24*time.Hour {
			delete(m.jobs, id)
		}
	}
	if len(m.jobs) != n {
		m.save()
	}
}

func (m *Manager) snapshot() map[int64]job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[int64]job{}
	for id, j := range m.jobs {
		out[id] = *j
	}
	return out
}

func newestFirst(jobs []job) {
	sort.Slice(jobs, func(i, k int) bool { return jobs[i].Updated.After(jobs[k].Updated) })
}
