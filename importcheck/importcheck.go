// Package importcheck answers HolyArrs' import check hook: it cleans the
// tracks of a finished download into the plugin's work folder and hands
// that copy back to be imported instead. The download itself is never
// changed, so seeding goes on.
package importcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/rules"
)

// File is one file of a download, by the plugin folder it sits in.
type File struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
}

// Job is what HolyArrs sends (op "check").
type Job struct {
	DownloadID  int64  `json:"download_id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Files       []File `json:"files"`
	ImportFiles []File `json:"import_files"`
}

// Answer is what the plugin says back.
type Answer struct {
	Answer string `json:"answer"` // pass, wait or replace
	Reason string `json:"reason,omitempty"`
	Folder string `json:"folder,omitempty"`
	Path   string `json:"path,omitempty"`
}

// Config for a Checker.
type Config struct {
	Enabled    bool
	Rules      rules.Rules
	Folders    map[string]string // grant name -> path, as HolyArrs mounted it
	WorkFolder string            // name of the read-write grant to write copies in
	DataDir    string            // where state is kept across restarts
	Log        *slog.Logger
	// Work, when set, is held while a file is rewritten, so the plugin's
	// one CPU core does one remux at a time across all its parts.
	Work *sync.Mutex
}

const (
	stQueued  = "queued"
	stWorking = "working"
	stDone    = "done"
	stFailed  = "failed"
	stPassed  = "passed"
)

type state struct {
	DownloadID int64     `json:"download_id"`
	Title      string    `json:"title"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason,omitempty"`
	Files      []File    `json:"files,omitempty"` // import files to copy or clean
	Updated    time.Time `json:"updated"`
	Answered   time.Time `json:"answered,omitempty"`
	progress   int       // percent, not saved
}

// Checker keeps the work for each download.
type Checker struct {
	cfg   Config
	mu    sync.Mutex
	jobs  map[int64]*state
	queue chan int64
}

func New(cfg Config) *Checker {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	c := &Checker{cfg: cfg, jobs: map[int64]*state{}, queue: make(chan int64, 1000)}
	c.load()
	return c
}

func (c *Checker) statePath() string { return filepath.Join(c.cfg.DataDir, "import-check.json") }

// load reads saved state. Unfinished work is forgotten: HolyArrs asks again
// about every download it is waiting on, and the work starts over then.
func (c *Checker) load() {
	b, err := os.ReadFile(c.statePath())
	if err != nil {
		return
	}
	var saved []*state
	if err := json.Unmarshal(b, &saved); err != nil {
		c.cfg.Log.Warn("state file unreadable, starting fresh", "err", err)
		return
	}
	for _, s := range saved {
		if s.Status == stQueued || s.Status == stWorking {
			os.RemoveAll(c.outDir(s.DownloadID))
			continue
		}
		c.jobs[s.DownloadID] = s
	}
}

// save writes state; call with mu held.
func (c *Checker) save() {
	if c.cfg.DataDir == "" {
		return
	}
	var all []*state
	for _, s := range c.jobs {
		all = append(all, s)
	}
	b, _ := json.MarshalIndent(all, "", " ")
	tmp := c.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err == nil {
		os.Rename(tmp, c.statePath())
	}
}

func (c *Checker) set(s *state, status, reason string) {
	c.mu.Lock()
	s.Status, s.Reason, s.Updated = status, reason, time.Now()
	c.save()
	c.mu.Unlock()
}

func (c *Checker) workRoot() string { return c.cfg.Folders[c.cfg.WorkFolder] }

func (c *Checker) outDir(id int64) string {
	return filepath.Join(c.workRoot(), strconv.FormatInt(id, 10))
}

func (c *Checker) abs(f File) (string, error) {
	root, ok := c.cfg.Folders[f.Folder]
	if !ok {
		return "", fmt.Errorf("no folder %q", f.Folder)
	}
	rel := filepath.FromSlash(f.Path)
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("path %q leaves its folder", f.Path)
	}
	return filepath.Join(root, rel), nil
}

func pass(reason string) Answer { return Answer{Answer: "pass", Reason: clip(reason)} }

func clip(s string) string {
	if len(s) > 290 {
		return s[:290]
	}
	return s
}

// Handle answers one ask. It never blocks on the work itself.
func (c *Checker) Handle(job Job) Answer {
	if !c.cfg.Enabled {
		return pass("")
	}
	c.mu.Lock()
	s := c.jobs[job.DownloadID]
	var is state // as it is now: the worker may change s at any time
	if s != nil {
		is = *s
	}
	c.mu.Unlock()
	if s != nil {
		switch is.Status {
		case stQueued:
			return Answer{Answer: "wait", Reason: "tracks: queued"}
		case stWorking:
			return Answer{Answer: "wait", Reason: fmt.Sprintf("cleaning tracks, %d%%", is.progress)}
		case stDone:
			if _, err := os.Stat(c.outDir(job.DownloadID)); err == nil {
				c.mu.Lock()
				s.Answered = time.Now()
				c.save()
				c.mu.Unlock()
				return Answer{Answer: "replace", Reason: is.Reason, Folder: c.cfg.WorkFolder, Path: strconv.FormatInt(job.DownloadID, 10)}
			}
			// The copy is gone; look again from scratch.
		case stFailed, stPassed:
			return pass(is.Reason)
		}
	}
	return c.start(job)
}

// start decides whether a new download needs work, and queues it.
func (c *Checker) start(job Job) Answer {
	if c.workRoot() == "" {
		return pass("media tidy has no work folder")
	}
	if len(job.ImportFiles) == 0 {
		return pass("")
	}
	var changes []string
	for _, f := range job.ImportFiles {
		p, err := c.abs(f)
		if err != nil {
			return c.finish(job, stPassed, "media tidy: "+err.Error())
		}
		b, err := apply.BackendFor(p)
		if err != nil {
			continue // not a format we change; copied as it is if others need work
		}
		src, err := b.Probe(p)
		if err != nil {
			return c.finish(job, stPassed, "media tidy could not read "+path.Base(f.Path)+": "+err.Error())
		}
		plan := rules.Build(src, c.cfg.Rules)
		if !plan.IsNoop(src) {
			changes = append(changes, summary(src, plan))
		}
	}
	if len(changes) == 0 {
		return c.finish(job, stPassed, "")
	}
	s := &state{DownloadID: job.DownloadID, Title: job.Title, Status: stQueued, Files: job.ImportFiles,
		Reason: clip("tracks cleaned: " + strings.Join(changes, "; ")), Updated: time.Now()}
	c.mu.Lock()
	c.jobs[job.DownloadID] = s
	c.save()
	c.mu.Unlock()
	select {
	case c.queue <- job.DownloadID:
	default:
		return c.finish(job, stPassed, "media tidy is too busy; imported as it was")
	}
	c.cfg.Log.Info("queued", "download", job.DownloadID, "title", job.Title)
	return Answer{Answer: "wait", Reason: "tracks: queued"}
}

func (c *Checker) finish(job Job, status, reason string) Answer {
	c.mu.Lock()
	c.jobs[job.DownloadID] = &state{DownloadID: job.DownloadID, Title: job.Title, Status: status, Reason: reason, Updated: time.Now()}
	c.save()
	c.mu.Unlock()
	return pass(reason)
}

// summary says what a plan drops, e.g. "dropped 2 audio, 3 subtitles".
func summary(src *media.File, p media.Plan) string {
	kept := map[uint64]bool{}
	for _, t := range p.Tracks {
		kept[t.Number] = true
	}
	var a, s int
	for _, t := range src.Tracks {
		if kept[t.Number] {
			continue
		}
		switch t.Type {
		case media.Audio:
			a++
		case media.Subtitle:
			s++
		}
	}
	names := 0
	for _, t := range p.Tracks {
		if t.Name != nil {
			names++
		}
	}
	var did []string
	if a+s > 0 {
		did = append(did, fmt.Sprintf("dropped %d audio, %d subtitle", a, s))
	}
	if names > 0 || p.TidyChapters {
		did = append(did, "tidied names")
	}
	if len(did) == 0 {
		return "reordered"
	}
	return strings.Join(did, ", ")
}

// Run does queued work, one download at a time, until ctx ends.
func (c *Checker) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-c.queue:
			c.mu.Lock()
			s := c.jobs[id]
			c.mu.Unlock()
			if s == nil || s.Status != stQueued {
				continue
			}
			c.set(s, stWorking, s.Reason)
			start := time.Now()
			if c.cfg.Work != nil {
				c.cfg.Work.Lock()
			}
			err := c.work(ctx, s)
			if c.cfg.Work != nil {
				c.cfg.Work.Unlock()
			}
			if err != nil {
				os.RemoveAll(c.outDir(id))
				if ctx.Err() != nil {
					return // stopping: forgotten on restart, redone when asked again
				}
				c.cfg.Log.Error("cleaning failed", "download", id, "title", s.Title, "err", err)
				c.set(s, stFailed, clip("media tidy could not clean tracks, imported as it was: "+err.Error()))
				continue
			}
			c.cfg.Log.Info("cleaned", "download", id, "title", s.Title, "took", time.Since(start).Round(time.Second))
			c.set(s, stDone, s.Reason)
		}
	}
}

// commonDir is the folder all paths share, so the copy keeps the layout
// inside the download but not the folders above it.
func commonDir(files []File) string {
	if len(files) == 0 {
		return ""
	}
	dir := path.Dir(files[0].Path)
	for _, f := range files[1:] {
		for dir != "." && !strings.HasPrefix(f.Path, dir+"/") {
			dir = path.Dir(dir)
		}
	}
	if dir == "." {
		return ""
	}
	return dir
}

func (c *Checker) work(ctx context.Context, s *state) error {
	out := c.outDir(s.DownloadID)
	os.RemoveAll(out)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	var total, done int64
	for _, f := range s.Files {
		p, err := c.abs(f)
		if err != nil {
			return err
		}
		st, err := os.Stat(p)
		if err != nil {
			return err
		}
		total += st.Size()
	}
	report := func(d int64) {
		if total > 0 {
			c.mu.Lock()
			s.progress = int((done + d) * 100 / total)
			c.mu.Unlock()
		}
	}
	base := commonDir(s.Files)
	for _, f := range s.Files {
		p, _ := c.abs(f)
		rel := strings.TrimPrefix(strings.TrimPrefix(f.Path, base), "/")
		dst := filepath.Join(out, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		st, _ := os.Stat(p)
		if err := c.one(media.WithProgress(ctx, func(d, _ int64) { report(d) }), p, dst); err != nil {
			return fmt.Errorf("%s: %w", path.Base(f.Path), err)
		}
		done += st.Size()
		report(0)
	}
	return nil
}

// one cleans a video file, or copies any other file, to dst.
func (c *Checker) one(ctx context.Context, src, dst string) error {
	if b, err := apply.BackendFor(src); err == nil {
		f, err := b.Probe(src)
		if err != nil {
			return err
		}
		plan := rules.Build(f, c.cfg.Rules)
		if !plan.IsNoop(f) {
			_, err := apply.ToFile(ctx, b, f, dst, plan, true)
			return err
		}
	}
	return copyFile(ctx, src, dst)
}

func copyFile(ctx context.Context, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, ctxReader{ctx, in})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (r ctxReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Clean removes copies HolyArrs has had for a day and old records.
func (c *Checker) Clean(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for id, s := range c.jobs {
		var gone bool
		switch s.Status {
		case stDone:
			gone = (!s.Answered.IsZero() && now.Sub(s.Answered) > 24*time.Hour) || now.Sub(s.Updated) > 3*24*time.Hour
		case stFailed, stPassed:
			gone = now.Sub(s.Updated) > 7*24*time.Hour
		}
		if gone {
			if s.Status == stDone {
				os.RemoveAll(c.outDir(id))
			}
			delete(c.jobs, id)
			changed = true
		}
	}
	if changed {
		c.save()
	}
}
