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

// sample builds a test file with ffmpeg; the test is skipped without it.
func sample(t *testing.T, extra ...string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	srt := filepath.Join(dir, "s.srt")
	os.WriteFile(srt, []byte("1\n00:00:00,500 --> 00:00:02,000\nHello\n"), 0o644)
	out := filepath.Join(dir, "in.mkv")
	args := []string{"-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=d=4:s=160x120:r=24",
		"-f", "lavfi", "-i", "sine=f=440:d=4", "-f", "lavfi", "-i", "sine=f=660:d=4",
		"-i", srt, "-i", srt,
		"-map", "0", "-map", "1", "-map", "2", "-map", "3", "-map", "4",
		"-c:v", "mpeg4", "-g", "24", "-c:a", "aac", "-c:s", "srt", "-cluster_time_limit", "500",
		"-metadata:s:a:0", "language=fre", "-metadata:s:a:1", "language=eng",
		"-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=fre",
		"-disposition:a:0", "default", "-disposition:a:1", "0"}
	args = append(args, extra...)
	args = append(args, out)
	if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, b)
	}
	return out
}

func md5Of(t *testing.T, path, stream string) string {
	t.Helper()
	b, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", stream, "-f", "md5", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg md5 %s %s: %v\n%s", path, stream, err, b)
	}
	return strings.TrimSpace(string(b))
}

func TestProbe(t *testing.T) {
	f, err := Probe(sample(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Tracks) != 5 {
		t.Fatalf("want 5 tracks, got %d", len(f.Tracks))
	}
	a0, a1 := f.Tracks[1], f.Tracks[2]
	if a0.Language != "fr" || !a0.Default || a1.Language != "en" || a1.Default || a1.Selector() != "a1" {
		t.Fatalf("audio tracks wrong: %+v %+v", a0, a1)
	}
}

func TestRemuxReorderAndDrop(t *testing.T) {
	in := sample(t)
	src, err := Probe(in)
	if err != nil {
		t.Fatal(err)
	}
	// video, English audio (default), French audio, English subtitles (forced); French subs dropped.
	plan := media.Plan{Tracks: []media.PlannedTrack{
		{Number: src.Tracks[0].Number},
		{Number: src.Tracks[2].Number, Default: true},
		{Number: src.Tracks[1].Number},
		{Number: src.Tracks[3].Number, Forced: true},
	}}
	out := filepath.Join(t.TempDir(), "out.mkv")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(src, out, plan, res); err != nil {
		t.Fatal(err)
	}
	got, _ := Probe(out)
	if got.Tracks[1].Language != "en" || got.Tracks[2].Language != "fr" || len(got.Tracks) != 4 {
		t.Fatalf("wrong output tracks: %+v", got.Tracks)
	}
	// The payloads must be untouched.
	if md5Of(t, in, "0:a:1") != md5Of(t, out, "0:a:0") || md5Of(t, in, "0:v") != md5Of(t, out, "0:v") {
		t.Fatal("decoded media differs after remux")
	}
	if b, err := exec.Command("ffmpeg", "-v", "error", "-ss", "3", "-i", out, "-frames:v", "1", "-f", "null", "-").CombinedOutput(); err != nil || len(b) > 0 {
		t.Fatalf("seeking the new file failed: %v %s", err, b)
	}
}

func TestRemuxRefusesConvert(t *testing.T) {
	in := sample(t)
	src, _ := Probe(in)
	plan := media.Plan{Tracks: []media.PlannedTrack{{Number: src.Tracks[1].Number, Convert: &media.Conversion{Codec: "opus"}}}}
	if _, err := Apply(context.Background(), in, filepath.Join(t.TempDir(), "o.mkv"), plan); err == nil {
		t.Fatal("conversion should be refused")
	}
}

func TestNotMatroska(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.mkv")
	os.WriteFile(p, []byte("hello world, not a video"), 0o644)
	if _, err := Probe(p); err == nil {
		t.Fatal("want error")
	}
}

type countingReaderAt struct {
	r *os.File
	n int64
}

func (c *countingReaderAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += int64(n)
	return n, err
}

// Probing must not read through the clusters, or big libraries crawl.
func TestScanReadsLittle(t *testing.T) {
	in := sample(t, "-cluster_time_limit", "50")
	f, _ := os.Open(in)
	defer f.Close()
	st, _ := f.Stat()
	c := &countingReaderAt{r: f}
	l, err := scan(c, st.Size(), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.first(idTracks); !ok || c.n > 16<<10 {
		t.Fatalf("meta scan read %d bytes of %d", c.n, st.Size())
	}
	c.n = 0
	l, err = scan(c, st.Size(), false)
	if err != nil {
		t.Fatal(err)
	}
	if clusters := len(l.all(idCluster)); clusters < 20 || c.n > int64(clusters)*4096+16<<10 {
		t.Fatalf("full scan of %d clusters read %d bytes", clusters, c.n)
	}
}

func TestSetLanguage(t *testing.T) {
	in := sample(t, "-metadata:s:a:1", "language=und", "-metadata:s:s:0", "language=")
	src, err := Probe(in)
	if err != nil {
		t.Fatal(err)
	}
	if src.Tracks[2].Language != "und" {
		t.Fatalf("sample audio is %q", src.Tracks[2].RawLanguage)
	}
	plan := media.Plan{Tracks: []media.PlannedTrack{
		{Number: src.Tracks[0].Number},
		{Number: src.Tracks[2].Number, Default: true, Language: "eng"},
		{Number: src.Tracks[1].Number},
		{Number: src.Tracks[3].Number, Language: "ger"},
	}}
	out := filepath.Join(t.TempDir(), "out.mkv")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(src, out, plan, res); err != nil {
		t.Fatal(err)
	}
	b, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream_tags=language", "-of", "csv=p=0", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(b)); strings.Join(got, " ") != "eng fre ger" {
		t.Fatalf("ffprobe says %v", got)
	}
	if md5Of(t, in, "0:a:1") != md5Of(t, out, "0:a:0") {
		t.Fatal("audio differs")
	}
	// Verify must notice a language that was not written.
	plan.Tracks[1].Language = "fre"
	if Verify(src, out, plan, res) == nil {
		t.Fatal("wrong language passed Verify")
	}
}

// A BCP 47 tag overrides Language, so setting one must drop the other.
func TestSetLanguageDropsBCP47(t *testing.T) {
	in := sample(t)
	b, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	// Turn the French audio's Language (22 B5 9C 83 "fre") into LanguageBCP47.
	old, repl := []byte{0x22, 0xB5, 0x9C, 0x83, 'f', 'r', 'e'}, []byte{0x22, 0xB5, 0x9D, 0x83, 'f', 'r', 'e'}
	if !bytes.Contains(b, old) {
		t.Fatal("sample has no such element")
	}
	if err := os.WriteFile(in, bytes.Replace(b, old, repl, 1), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := Probe(in)
	if err != nil {
		t.Fatal(err)
	}
	plan := media.Plan{Tracks: []media.PlannedTrack{{Number: src.Tracks[0].Number}, {Number: src.Tracks[1].Number, Language: "eng"}}}
	out := filepath.Join(t.TempDir(), "out.mkv")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(src, out, plan, res); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(out); bytes.Contains(b, []byte{0x22, 0xB5, 0x9D}) {
		t.Fatal("the old BCP 47 tag is still there")
	}
}
