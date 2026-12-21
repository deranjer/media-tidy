package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"
)

// TestWire runs the plugin against a fake HolyArrs and checks what it sends.
func TestWire(t *testing.T) {
	var mu sync.Mutex
	var answers []map[string]any
	sent := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" || r.URL.Path != "/api/v1/plugin-hooks/import-check" {
			http.Error(w, "bad request", 400)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			var m map[string]any
			b, _ := io.ReadAll(r.Body)
			json.Unmarshal(b, &m)
			answers = append(answers, m)
			w.WriteHeader(204)
			return
		}
		if sent {
			w.WriteHeader(204)
			return
		}
		sent = true
		w.Write([]byte(`{"id":"j1","op":"check","payload":{"download_id":7,"kind":"movie","title":"X","import_files":[]}}`))
	}))
	defer srv.Close()
	t.Setenv("HOLYARRS_PLUGIN_TARGET", srv.URL)
	t.Setenv("HOLYARRS_PLUGIN_TOKEN", "tok")
	env := map[string]string{"HOLYARRS_PLUGIN_DATA": t.TempDir(), "HOLYARRS_PLUGIN_FOLDER_CLEANING_SPACE": t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return os.Getenv(k)
	})
	for ctx.Err() == nil {
		mu.Lock()
		n := len(answers)
		mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(answers) != 1 || answers[0]["job"] != "j1" || answers[0]["data"].(map[string]any)["answer"] != "pass" {
		t.Fatalf("answers %v", answers)
	}
}

func TestRulesFromSettings(t *testing.T) {
	env := map[string]string{
		"HOLYARRS_PLUGIN_SETTING_AUDIO_KEEP":         "en, ja",
		"HOLYARRS_PLUGIN_SETTING_SUBTITLES_DEFAULT":  "Forced track",
		"HOLYARRS_PLUGIN_SETTING_AUDIO_KEEP_UNKNOWN": "false",
	}
	cfg := loadConfig(func(k string) string { return env[k] }, slog.Default())
	r := cfg.Rules
	if len(r.Audio.Keep) != 2 || r.Audio.Keep[1] != "ja" || r.Audio.KeepUnknown || r.Subtitles.Default != "forced" || r.Audio.Default != "first" || !cfg.Enabled {
		t.Fatalf("rules %+v", r)
	}
}

// The manifest and the code must agree on the folders, and both ways HolyArrs
// hands them over must work.
func TestFolders(t *testing.T) {
	b, err := os.ReadFile("holyarrs-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var man struct {
		Access struct {
			Folders []struct {
				Name, Mode string
				Required   bool
			}
		}
	}
	if err := json.Unmarshal(b, &man); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{folderMovies: "read_write", folderTV: "read_write", folderDownloads: "read", folderCleaning: "read_write"}
	if len(man.Access.Folders) != len(want) {
		t.Fatalf("manifest has %d folders", len(man.Access.Folders))
	}
	for _, f := range man.Access.Folders {
		if want[f.Name] != f.Mode || f.Required {
			t.Errorf("folder %+v", f)
		}
	}
	for name, env := range map[string]map[string]string{
		"json": {"HOLYARRS_PLUGIN_FOLDERS": `{"Movies":"/m","TV shows":"/t","Downloads":"/d","Cleaning space":"/c"}`},
		"env": {"HOLYARRS_PLUGIN_FOLDER_MOVIES": "/m", "HOLYARRS_PLUGIN_FOLDER_TV_SHOWS": "/t",
			"HOLYARRS_PLUGIN_FOLDER_DOWNLOADS": "/d", "HOLYARRS_PLUGIN_FOLDER_CLEANING_SPACE": "/c"},
	} {
		cfg := loadConfig(func(k string) string { return env[k] }, slog.Default())
		f := cfg.Folders
		if f[folderMovies] != "/m" || f[folderTV] != "/t" || f[folderDownloads] != "/d" || f[cfg.WorkFolder] != "/c" {
			t.Errorf("%s: %v", name, f)
		}
	}
}
