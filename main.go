// Command media-tidy is the HolyArrs plugin. It cleans the audio and
// subtitle tracks of new downloads before HolyArrs imports them.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/deranjer/media-tidy/apply"
	"github.com/deranjer/media-tidy/blocked"
	"github.com/deranjer/media-tidy/holyarrs"
	"github.com/deranjer/media-tidy/importcheck"
	"github.com/deranjer/media-tidy/library"
	"github.com/deranjer/media-tidy/manual"
	"github.com/deranjer/media-tidy/rules"
)

const hook = "import-check"

// icon is the logo, shown beside the page titles.
//
//go:embed icon.svg
var icon []byte

// Folder names, as in holyarrs-plugin.json.
const (
	folderMovies    = "Movies"
	folderTV        = "TV shows"
	folderDownloads = "Downloads"
	folderCleaning  = "Cleaning space"
)

// libraryFolders are the ones the Tracks page may change files in. Which of
// them holds movies or shows makes no difference.
var libraryFolders = []string{folderMovies, folderTV}

// folderEnv is the variable HolyArrs sets for a folder: its name in
// capitals, with anything but letters and digits as _.
func folderEnv(name string) string {
	return "HOLYARRS_PLUGIN_FOLDER_" + strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, strings.ToUpper(name))
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, log, os.Getenv); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, log *slog.Logger, getenv func(string) string) error {
	client, err := holyarrs.FromEnv()
	if err != nil {
		return err
	}
	cfg := loadConfig(getenv, log)
	work := &sync.Mutex{} // one remux at a time: the sandbox gives one CPU core
	cfg.Work = work
	probes := &apply.Probes{}
	ck := importcheck.New(cfg)
	var workers sync.WaitGroup
	workers.Add(3)
	go func() { defer workers.Done(); ck.Run(ctx) }()

	lib := &library.Library{API: client, Grants: map[string]string{}}
	for _, name := range libraryFolders {
		if p := cfg.Folders[name]; p != "" {
			lib.Grants[name] = p
		}
	}
	days, _ := strconv.Atoi(strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_BACKUP_DAYS")))
	mm := manual.New(manual.Config{Lib: lib, Rules: cfg.Rules, Work: work, Probes: probes, DataDir: cfg.DataDir, BackupDays: days, Log: log})
	go func() { defer workers.Done(); mm.Run(ctx) }()
	bl := blocked.New(blocked.Config{API: client, Lib: lib, Downloads: cfg.Folders[folderDownloads], Work: work, Probes: probes, DataDir: cfg.DataDir, Log: log,
		TidyNames: cfg.Rules.TidyNames, TidyChapters: cfg.Rules.TidyChapters})
	go func() { defer workers.Done(); bl.Run(ctx) }()

	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			ck.Clean(time.Now())
			mm.Clean(time.Now())
			bl.Clean(time.Now())
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go servePages(ctx, log, client, mm, bl)
	log.Info("started", "clean_imports", cfg.Enabled, "work_folder", cfg.Folders[cfg.WorkFolder] != "", "library_folders", len(lib.Grants))

	poll(ctx, log, client, hook, func(job *holyarrs.Job) any {
		var j importcheck.Job
		if err := json.Unmarshal(job.Payload, &j); err != nil || job.Op != "check" {
			return importcheck.Answer{Answer: "pass"}
		}
		return ck.Handle(j)
	})
	// Let a rewrite that is under way remove its half written copy. HolyArrs
	// kills the plugin 5 seconds after asking it to stop.
	done := make(chan struct{})
	go func() { workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
	}
	return ctx.Err()
}

// poll asks hook for work until ctx ends and answers each job with handle.
func poll(ctx context.Context, log *slog.Logger, client *holyarrs.Client, hookName string, handle func(*holyarrs.Job) any) {
	pollEach(ctx, log, client, hookName, func(run func()) { run() }, handle)
}

// pollEach is poll with each job handed to do.
func pollEach(ctx context.Context, log *slog.Logger, client *holyarrs.Client, hookName string, do func(func()), handle func(*holyarrs.Job) any) {
	failures := 0
	for ctx.Err() == nil {
		job, err := client.Poll(ctx, hookName)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			wait := time.Duration(min(failures, 6)) * 5 * time.Second
			log.Warn("asking HolyArrs for work failed", "hook", hookName, "err", err, "retry_in", wait)
			sleep(ctx, wait)
			continue
		}
		failures = 0
		if job == nil {
			continue
		}
		do(func() {
			if err := client.Answer(ctx, hookName, job.ID, handle(job)); err != nil {
				log.Warn("answering HolyArrs failed", "hook", hookName, "err", err)
			}
		})
	}
}

// servePages declares the plugin's pages and serves their files.
func servePages(ctx context.Context, log *slog.Logger, client *holyarrs.Client, mm *manual.Manager, bl *blocked.Manager) {
	pages := []holyarrs.Page{
		{ID: "tracks", Title: "Tracks", File: "index.html", OnTitles: []string{"movie", "show"}},
		{ID: "blocked", Title: "Fix blocked imports", File: blocked.Prefix + "index.html", Sidebar: &holyarrs.Sidebar{Section: "activity", Weight: 2}},
	}
	for ctx.Err() == nil {
		err := client.DeclarePages(ctx, pages)
		if err == nil {
			break
		}
		log.Warn("declaring the pages failed (is pages.add approved?)", "err", err)
		sleep(ctx, time.Minute)
	}
	// A page's pictures and progress must not wait for a slow page.
	slots := make(chan struct{}, 6)
	pollEach(ctx, log, client, "pages", func(run func()) {
		slots <- struct{}{}
		go func() { defer func() { <-slots }(); run() }()
	}, func(job *holyarrs.Job) any {
		var p struct {
			Path string `json:"path"`
		}
		if job.Op != "file" || json.Unmarshal(job.Payload, &p) != nil {
			return holyarrs.FileAnswer{Status: 404}
		}
		if path.Base(p.Path) == "icon.svg" { // beside whichever page asks
			return holyarrs.FileAnswer{Status: 200, Type: "image/svg+xml", Body: icon}
		}
		// HolyArrs waits 10 seconds for a page file.
		c, cancel := context.WithTimeout(ctx, 9*time.Second)
		defer cancel()
		if strings.HasPrefix(p.Path, blocked.Prefix) {
			return bl.Serve(c, p.Path)
		}
		return mm.Serve(c, p.Path)
	})
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// loadConfig reads the folders and settings HolyArrs starts the plugin with.
func loadConfig(getenv func(string) string, log *slog.Logger) importcheck.Config {
	set := func(k string) string {
		return strings.TrimSpace(getenv("HOLYARRS_PLUGIN_SETTING_" + strings.ToUpper(k)))
	}
	folders := map[string]string{}
	if raw := getenv("HOLYARRS_PLUGIN_FOLDERS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &folders); err != nil {
			log.Warn("HOLYARRS_PLUGIN_FOLDERS unreadable", "err", err)
		}
	}
	for _, name := range append([]string{folderDownloads, folderCleaning}, libraryFolders...) {
		if p := getenv(folderEnv(name)); p != "" && folders[name] == "" {
			folders[name] = p
		}
	}
	return importcheck.Config{
		Enabled:    !strings.EqualFold(set("clean_imports"), "off"),
		Rules:      rulesFrom(set),
		Folders:    folders,
		WorkFolder: folderCleaning,
		DataDir:    getenv("HOLYARRS_PLUGIN_DATA"),
		Log:        log,
	}
}

func list(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		out = append(out, p)
	}
	return out
}

func on(v string, def bool) bool {
	switch strings.ToLower(v) {
	case "true", "on", "yes", "1":
		return true
	case "false", "off", "no", "0":
		return false
	}
	return def
}

// defaultChoice maps the settings sheet's words to rules' values.
func defaultChoice(v, def string) string {
	switch strings.ToLower(v) {
	case "leave as is":
		return "keep"
	case "first kept track":
		return "first"
	case "none":
		return "none"
	case "forced track":
		return "forced"
	case "":
		return def
	}
	return def
}

func rulesFrom(set func(string) string) rules.Rules {
	tidy := func(k string) bool { return strings.EqualFold(set(k), "tidy up") }
	return rules.Rules{
		TidyNames:    tidy("track_names"),
		TidyChapters: tidy("chapter_names"),
		Audio: rules.TrackRules{
			Keep:           list(set("audio_keep")),
			KeepUnknown:    on(set("audio_keep_unknown"), true),
			DropCommentary: on(set("audio_drop_commentary"), false),
			Default:        defaultChoice(set("audio_default"), "first"),
		},
		Subtitles: rules.TrackRules{
			Keep:                list(set("subtitles_keep")),
			KeepUnknown:         on(set("subtitles_keep_unknown"), false),
			DropHearingImpaired: on(set("subtitles_drop_sdh"), false),
			DropForced:          on(set("subtitles_drop_forced"), false),
			Default:             defaultChoice(set("subtitles_default"), "keep"),
		},
	}
}
