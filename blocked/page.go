package blocked

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/page"
)

// Prefix starts the address of every file of this page.
const Prefix = "blocked/"

var specRe = regexp.MustCompile(`^[A-Za-z0-9:.~_-]+$`)

// Serve answers one page file request; path starts with Prefix.
func (m *Manager) Serve(ctx context.Context, path string) holyarrs.FileAnswer {
	path = strings.TrimPrefix(path, Prefix)
	switch path {
	case "index.html":
		return m.index(ctx)
	case "progress.js":
		return page.Script(m.progress())
	}
	if s, ok := strings.CutPrefix(path, "poster/"); ok {
		if id, err := strconv.ParseInt(strings.TrimSuffix(s, ".jpg"), 10, 64); err == nil && id > 0 {
			return m.poster(ctx, id)
		}
		return holyarrs.FileAnswer{Status: 404}
	}
	parts := strings.Split(strings.TrimSuffix(path, ".js"), "/")
	if len(parts) == 5 && parts[0] == "fix" && len(parts[4]) <= 3000 && specRe.MatchString(parts[4]) {
		slot, err1 := strconv.ParseInt(parts[1], 10, 64)
		dl, err2 := strconv.ParseInt(parts[2], 10, 64)
		replace, err3 := strconv.ParseInt(parts[3], 10, 64)
		if err1 == nil && err2 == nil && err3 == nil {
			note := ""
			if err := m.Queue(ctx, slot, dl, replace, parts[4]); err != nil {
				note = err.Error()
			}
			return page.Script(map[string]string{"error": note})
		}
	}
	return holyarrs.FileAnswer{Status: 404}
}

func render(name string, data any) holyarrs.FileAnswer {
	var b bytes.Buffer
	if err := tmpl.ExecuteTemplate(&b, name, data); err != nil {
		return holyarrs.FileAnswer{Status: 500}
	}
	return page.HTML(b.Bytes())
}

// trackView is one row of a card's table.
type trackView struct {
	media.Track
	Now   string // the language as it is, in words
	Guess string // the language offered, from the track's name
	First bool   // suggested default
	Box   page.Name
}

type view struct {
	entry
	Name     string
	Ready    bool   // Fix can be pressed, once a language is right
	Good     bool   // as suggested, it would meet HolyArrs' rule
	Unlikely bool   // only if a tag is wrong
	Why      string // what Fix would do, or why it can't be fixed
	Audio    []trackView
	Subs     []trackView
	Names    page.Names
	Current  *copyView // the title's file now, when there is one
	Incoming *copyView

	src, root string
	need      []string
	any       bool
}

// copyView is one side of the comparison before a file is replaced.
type copyView struct {
	id    int64
	Name  string
	Size  string
	Audio string
}

func (v view) replaceID() int64 {
	if v.Current == nil {
		return 0
	}
	return v.Current.id
}

// ReplaceID is replaceID for the page.
func (v view) ReplaceID() int64 { return v.replaceID() }

// Need is the languages the page's own check looks for, as codes of its list.
func (v view) Need() string {
	var out []string
	for _, n := range v.need {
		out = append(out, code(n))
	}
	return strings.Join(out, ",")
}

// Any says whether one of Need is enough.
func (v view) Any() bool { return v.any }

// code is a language as the page's list has it.
func code(lang string) string {
	for _, l := range media.Languages {
		if media.SameLanguage(l.Code, lang) {
			return l.Code
		}
	}
	return lang
}

// Has is the code of the language a track is tagged with now, "" for none.
func (t trackView) Has() string {
	if t.Untagged || t.Language == "und" {
		return ""
	}
	return code(t.Language)
}

func size(n int64) string { return fmt.Sprintf("%.1f GB", float64(n)/(1<<30)) }

// unread says why a file's audio isn't shown.
func unread(name string) string {
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(name), "."))
	switch ext {
	case "MKV", "MK3D", "WEBM", "":
		return "audio could not be read"
	case "M4V":
		ext = "MP4"
	}
	return ext + ", tracks not read"
}

// audioWords lists a file's audio languages, in order.
func audioWords(f *media.File) string {
	var out []string
	for _, t := range f.Tracks {
		if t.Type != media.Audio {
			continue
		}
		if t.Untagged || t.Language == "und" {
			out = append(out, "no language tag")
		} else {
			out = append(out, media.LanguageName(t.Language))
		}
	}
	return strings.Join(out, ", ")
}

// aboutAudio says whether HolyArrs' reason is one the tracks can answer.
func aboutAudio(reason string) bool { return strings.Contains(strings.ToLower(reason), "audio") }

// Said is the part of HolyArrs' reason that is about the audio.
func (v view) Said() string {
	for _, s := range strings.Split(v.Reason, ";") {
		if s = strings.TrimSpace(s); aboutAudio(s) {
			return strings.ToUpper(s[:1]) + strings.TrimSuffix(s[1:], ".") + "."
		}
	}
	return v.Reason
}

// view works out what can be done about e.
func (m *Manager) view(ctx context.Context, e entry) view {
	v := view{entry: e, Name: e.name()}
	if e.Reason != "" && !aboutAudio(e.Reason) {
		v.Why = "This isn't about audio or subtitle tracks, so Media Tidy can't fix it. Handle it in HolyArrs' Review."
		return v
	}
	if ctx.Err() != nil {
		v.Why = "Not read yet. Reload this page."
		return v
	}
	t, err := m.title(ctx, e.TitleID)
	if err != nil {
		v.Why = "Could not read the title from HolyArrs: " + err.Error()
		return v
	}
	var folder int64
	var lookOnly bool
	v.need, v.any, folder, lookOnly = t.need(e.Version)
	if lookOnly {
		v.Why = "This title's Library folder is look-only, so nothing can be added to it."
		return v
	}
	if v.root, err = m.cfg.Lib.Folder(ctx, folder); err != nil {
		v.Why = err.Error()
		return v
	}
	if v.root == "" {
		v.Why = "Media Tidy needs this title's Library folder. Pick it as Movies or TV shows on the Plugins page."
		return v
	}
	cur := current(t.Files, e.SlotID)
	switch {
	case cur != nil && e.Reason == "":
		// It may be a fake or worse than it said: never swap a good file for it.
		v.Why = "HolyArrs refused this download without telling plugins why, so Media Tidy won't replace your file with it."
		return v
	case cur == nil && e.HasCopy:
		v.Why = "HolyArrs says this title already has a file, but doesn't say which. Decide in HolyArrs' Review."
		return v
	case cur != nil && (present(t.Files, e.SlotID) > 1 || t.slotFile(e.SlotID) != 0 && t.slotFile(e.SlotID) != cur.ID):
		v.Why = "HolyArrs' record of this title's files doesn't match what is there, so it isn't clear which one would be replaced. Rescan the title, or decide in Review."
		return v
	case cur != nil && cur.Protected:
		v.Why = "This title already has a file, and it is protected. Turn its protection off on the title's page in HolyArrs if you want it replaced."
		return v
	case cur != nil && len(cur.SlotIDs) > 1:
		v.Why = "This title already has a file, and that file holds more than one episode, so HolyArrs can't replace it from here."
		return v
	}
	if v.src, v.Why = m.source(e); v.Why != "" {
		return v
	}
	f, err := m.cfg.Probes.Probe(v.src)
	if err != nil {
		v.Why = "Could not read the file's tracks: " + err.Error()
		return v
	}
	if e.Kind == "movie" {
		if v.Why = lengthOff(f.Duration, t.Runtime); v.Why != "" {
			return v
		}
	}
	if cur != nil {
		v.Current = &copyView{id: cur.ID, Name: filepath.Base(cur.RelativePath), Size: size(cur.Size), Audio: unread(cur.RelativePath)}
		if have, err := m.cfg.Probes.Probe(filepath.Join(v.root, filepath.FromSlash(cur.RelativePath))); err == nil {
			v.Current.Audio = audioWords(have)
		}
		v.Incoming = &copyView{Name: filepath.Base(v.src), Audio: audioWords(f)}
		if st, err := os.Stat(v.src); err == nil {
			v.Incoming.Size = size(st.Size())
		}
	}
	plan := media.Plan{}
	unknown := 0
	var boxes []page.Name
	var have []string
	for _, tr := range f.Tracks {
		tv := trackView{Track: tr, Now: media.LanguageName(tr.Language)}
		pt := media.PlannedTrack{Number: tr.Number}
		if tr.Untagged || tr.Language == "und" {
			tv.Now = "not set"
			tv.Guess = media.GuessLanguage(tr.Name)
			pt.Language = tv.Guess
			if tr.Type == media.Audio {
				unknown++
			}
		} else if tr.Type == media.Audio {
			have = append(have, tv.Now)
		}
		plan.Tracks = append(plan.Tracks, pt)
		tv.Box = page.NewName(tr, tv.Guess, m.cfg.TidyNames)
		if tr.Type == media.Audio || tr.Type == media.Subtitle {
			boxes = append(boxes, tv.Box)
		}
		switch tr.Type {
		case media.Audio:
			v.Audio = append(v.Audio, tv)
		case media.Subtitle:
			v.Subs = append(v.Subs, tv)
		}
	}
	if len(v.Audio) == 0 {
		v.Why = "The file has no audio tracks at all."
		return v
	}
	if e.Reason == "" && len(short(f, tagged(f), v.need, v.any)) == 0 {
		v.Why = "The audio languages are right in this file, so HolyArrs refused it for another reason. See the download in HolyArrs."
		return v
	}
	v.Names = page.NewNames(f, m.cfg.TidyChapters, boxes...)
	v.Audio = wantedFirst(v.Audio, v.need)
	v.Ready = true
	miss := short(f, plan, v.need, v.any)
	switch {
	case len(miss) == 0:
		v.Good, v.Why = true, v.change(f)
	case unknown > 0:
		v.Why = fmt.Sprintf("%s no language. If it's %s, pick that below.", tracks(unknown), names(miss))
	default:
		v.Unlikely = true
		v.Why = fmt.Sprintf("No %s audio in this file, only %s. Press Search again in Review to look for another copy.", names(miss), strings.Join(have, ", "))
	}
	return v
}

// change says in a line what Fix would do as suggested.
func (v view) change(f *media.File) string {
	top := v.Audio[0]
	name := top.Now
	var does []string
	if top.Guess != "" {
		name = media.LanguageName(top.Guess)
		does = append(does, "is tagged "+name)
	}
	first := true
	for _, t := range f.Tracks {
		if t.Type == media.Audio {
			first = t.Number == top.Number
			break
		}
	}
	if !first {
		does = append(does, "moves to first")
	}
	if !top.Default {
		does = append(does, "becomes the default")
	}
	if len(does) == 0 {
		return "The audio languages look right. Fix imports it."
	}
	what := name + " audio"
	if top.Guess != "" {
		what = "\u201c" + top.Name + "\u201d"
	}
	last := len(does) - 1
	if last > 0 {
		return what + " " + strings.Join(does[:last], ", ") + " and " + does[last] + "."
	}
	return what + " " + does[0] + "."
}

func tracks(n int) string {
	if n == 1 {
		return "One audio track has"
	}
	return fmt.Sprintf("%d audio tracks have", n)
}

// tagged is f as it is, for checking what its own tags say.
func tagged(f *media.File) media.Plan {
	var p media.Plan
	for _, t := range f.Tracks {
		p.Tracks = append(p.Tracks, media.PlannedTrack{Number: t.Number})
	}
	return p
}

// wantedFirst puts the first track in a wanted language on top, as default.
func wantedFirst(in []trackView, need []string) []trackView {
	for i, t := range in {
		lang := t.Language
		if t.Untagged {
			lang = "und"
		}
		if t.Guess != "" {
			lang = t.Guess
		}
		for _, n := range need {
			if media.SameLanguage(lang, n) && !t.Commentary && !strings.Contains(strings.ToLower(t.Name), "commentary") {
				out := append([]trackView{t}, in[:i]...)
				out = append(out, in[i+1:]...)
				out[0].First = true
				return out
			}
		}
	}
	out := append([]trackView(nil), in...)
	for i := range out {
		if out[i].Default {
			out[i].First = true
			break
		}
	}
	return out
}

// jobView is what the page shows of a job.
type jobView struct {
	Key     string `json:"key"`
	TitleID int64  `json:"title"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Percent int    `json:"percent"`
	Text    string `json:"text"`
	At      int64  `json:"at"`
}

// progress is every fix, newest first.
func (m *Manager) progress() []jobView {
	var all []job
	for _, j := range m.snapshot() {
		all = append(all, j)
	}
	newestFirst(all)
	out := []jobView{}
	for _, j := range all {
		out = append(out, jobView{fmt.Sprintf("%d-%d", j.SlotID, j.DownloadID), j.TitleID, j.Name, j.Status, j.progress, j.Error + j.Result, j.Updated.UnixMilli()})
	}
	return out
}

const (
	posterAge = 7 * 24 * time.Hour
	bareAge   = 10 * time.Minute // how long a title is known to have no cover
)

// poster is a title's cover: the one HolyArrs keeps, or a picture next to the
// title's files. The page draws its own when there is neither.
func (m *Manager) poster(ctx context.Context, titleID int64) holyarrs.FileAnswer {
	kept := filepath.Join(m.cfg.DataDir, "posters", fmt.Sprintf("%d.jpg", titleID))
	if m.cfg.DataDir != "" {
		if st, err := os.Stat(kept); err == nil && time.Since(st.ModTime()) < posterAge {
			if b, err := os.ReadFile(kept); err == nil {
				return picture(b)
			}
		}
	}
	m.mu.Lock()
	bare := time.Since(m.bare[titleID]) < bareAge
	m.mu.Unlock()
	if bare {
		return holyarrs.FileAnswer{Status: 404}
	}
	t, err := m.title(ctx, titleID)
	if err != nil {
		return holyarrs.FileAnswer{Status: 404}
	}
	for _, a := range t.Artwork {
		b, err := m.cfg.API.Picture(ctx, a+"?size=250")
		if err != nil || !isPicture(b) {
			m.cfg.Log.Debug("reading a cover failed", "title", titleID, "err", err)
			continue
		}
		if m.cfg.DataDir != "" && os.MkdirAll(filepath.Dir(kept), 0o755) == nil {
			os.WriteFile(kept, b, 0o644)
		}
		return picture(b)
	}
	for _, f := range t.Files {
		for _, v := range t.Versions {
			root, err := m.cfg.Lib.Folder(ctx, v.FolderID)
			if err != nil || root == "" {
				continue
			}
			// The title's folder, never the Library folder itself.
			top, _, nested := strings.Cut(filepath.ToSlash(f.RelativePath), "/")
			if !nested || !filepath.IsLocal(top) {
				continue
			}
			for _, name := range []string{"poster.jpg", "folder.jpg", "cover.jpg"} {
				p := filepath.Join(root, top, name)
				if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
					continue
				}
				if b, err := os.ReadFile(p); err == nil && isPicture(b) {
					return picture(b)
				}
			}
		}
	}
	if ctx.Err() == nil {
		m.mu.Lock()
		m.bare[titleID] = time.Now()
		m.mu.Unlock()
	}
	return holyarrs.FileAnswer{Status: 404}
}

func isPicture(b []byte) bool { return strings.HasPrefix(http.DetectContentType(b), "image/") }

func picture(b []byte) holyarrs.FileAnswer {
	return holyarrs.FileAnswer{Status: 200, Type: "image/jpeg", Body: b}
}

// index shows what can be fixed, and what can't only when HolyArrs' reason is
// about the tracks. Everything else belongs in HolyArrs' Review alone.
func (m *Manager) index(ctx context.Context) holyarrs.FileAnswer {
	data := map[string]any{"Languages": media.Languages}
	// Keep a second to draw the page in.
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	list, err := m.entries(ctx)
	if err != nil {
		data["Error"] = err.Error()
	}
	jobs := m.snapshot()
	var good, pick, cannot []view
	for _, e := range list {
		j, has := jobs[e.SlotID]
		has = has && j.DownloadID == e.DownloadID && j.Status != stDone
		v := m.view(ctx, e)
		switch {
		case v.Good || has && j.busy():
			good = append(good, v)
		case v.Ready && !v.Unlikely:
			pick = append(pick, v)
		case v.Ready || has || aboutAudio(e.Reason):
			cannot = append(cannot, v)
		}
	}
	data["Items"], data["Jobs"] = append(append(good, pick...), cannot...), m.progress()
	return render("index", data)
}
