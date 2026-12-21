package mkv

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deranjer/media-tidy/media"
)

// withChapters is sample with four chapters, named as given.
func withChapters(t *testing.T, names ...string) string {
	in := sample(t, "-metadata:s:a:0", "title=Francés AC3", "-metadata:s:a:1", "title=Inglés DD+ 5.1 @ 1024 kb/s", "-metadata:s:s:0", "title=Inglés SDH [Completos Planos]")
	meta := ";FFMETADATA1\n"
	for i, n := range names {
		meta += "[CHAPTER]\nTIMEBASE=1/1\nSTART=" + string(rune('0'+i)) + "\nEND=" + string(rune('1'+i)) + "\ntitle=" + n + "\n"
	}
	mf, out := filepath.Join(t.TempDir(), "m.txt"), filepath.Join(t.TempDir(), "in.mkv")
	os.WriteFile(mf, []byte(meta), 0o644)
	if b, err := exec.Command("ffmpeg", "-v", "error", "-i", in, "-i", mf, "-map", "0", "-c", "copy", "-map_chapters", "1", out).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	return out
}

func show(t *testing.T, path string, args ...string) string {
	b, err := exec.Command("ffprobe", append(append([]string{"-v", "error"}, args...), path)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, b)
	}
	return strings.ReplaceAll(strings.TrimSpace(string(b)), "\r", "")
}

func TestNamesAndChapters(t *testing.T) {
	in := withChapters(t, "Capítulo 01", "Capítulo 02", "La huida", "Capítulo 04")
	src, err := Probe(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(src.Chapters) != 4 || src.ForeignChapter() != "Capítulo 01" || src.Chapters[3].Start == 0 {
		t.Fatalf("chapters %+v", src.Chapters)
	}
	name, none := "English DD+ 5.1", ""
	plan := media.Plan{TidyChapters: true}
	for _, tr := range src.Tracks {
		plan.Tracks = append(plan.Tracks, media.PlannedTrack{Number: tr.Number, Default: tr.Default, Forced: tr.Forced})
	}
	if plan.IsNoop(src) {
		t.Fatal("chapters to tidy are something to do")
	}
	plan.Tracks[1].Name, plan.Tracks[2].Name = &none, &name
	out := filepath.Join(t.TempDir(), "out.mkv")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(src, out, plan, res); err != nil {
		t.Fatal(err)
	}
	if got := show(t, out, "-show_entries", "chapter=start_time:chapter_tags=title", "-of", "csv=p=0"); got != "0.000000,Chapter 1\n1.000000,Chapter 2\n2.000000,La huida\n3.000000,Chapter 4" {
		t.Fatalf("ffprobe chapters:\n%s", got)
	}
	if got := show(t, out, "-select_streams", "a", "-show_entries", "stream_tags=language,title", "-of", "csv=p=0"); got != "fre\neng,English DD+ 5.1" {
		t.Fatalf("ffprobe audio:\n%s", got)
	}
	if got := show(t, out, "-select_streams", "s:0", "-show_entries", "stream_tags=title", "-of", "csv=p=0"); !strings.HasPrefix(got, "Inglés SDH") {
		t.Fatalf("a name nobody changed changed: %s", got)
	}
	if md5Of(t, in, "0:a:1") != md5Of(t, out, "0:a:1") || md5Of(t, in, "0:v:0") != md5Of(t, out, "0:v:0") {
		t.Fatal("audio or video differs")
	}
	// Verify notices names and chapters that are not as planned.
	other := "x"
	plan.Tracks[2].Name = &other
	if Verify(src, out, plan, res) == nil {
		t.Fatal("a wrong name passed Verify")
	}
	plan.Tracks[2].Name, plan.TidyChapters = &name, false
	if Verify(src, out, plan, res) == nil {
		t.Fatal("changed chapters passed Verify")
	}
}

// Without tidying, the chapters are copied byte for byte.
func TestChaptersUntouched(t *testing.T) {
	in := withChapters(t, "Capítulo 01")
	src, _ := Probe(in)
	plan := media.Plan{Tracks: []media.PlannedTrack{{Number: src.Tracks[0].Number}, {Number: src.Tracks[2].Number}}}
	out := filepath.Join(t.TempDir(), "out.mkv")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil || Verify(src, out, plan, res) != nil {
		t.Fatal(err, Verify(src, out, plan, res))
	}
	if b, _ := os.ReadFile(out); !bytes.Contains(b, []byte("Capítulo 01")) {
		t.Fatal("chapter name lost")
	}
}
