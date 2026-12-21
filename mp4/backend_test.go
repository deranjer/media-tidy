package mp4

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deranjer/media-tidy/media"
)

func fixture(t *testing.T, ext string, extra ...string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub.srt")
	if err := os.WriteFile(sub, []byte("1\n00:00:00,200 --> 00:00:01,200\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "source"+ext)
	format := "mp4"
	if ext == ".mov" {
		format = "mov"
	}
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc=d=2:s=96x64:r=12", "-f", "lavfi", "-i", "sine=f=440:d=2", "-f", "lavfi", "-i", "sine=f=660:d=2", "-f", "lavfi", "-i", "sine=f=880:d=2", "-i", sub, "-i", sub, "-map", "0:v", "-map", "1:a", "-map", "2:a", "-map", "3:a", "-map", "4:s", "-map", "5:s", "-c:v", "mpeg4", "-g", "12", "-c:a", "aac", "-c:s", "mov_text", "-metadata:s:a:0", "language=fre", "-metadata:s:a:1", "language=eng", "-metadata:s:a:2", "language=spa", "-metadata:s:a:1", "handler_name=English stereo", "-metadata:s:s:0", "language=eng", "-metadata:s:s:1", "language=fre", "-disposition:a:0", "default", "-disposition:a:1", "0", "-disposition:a:2", "0", "-movflags", "+faststart"}
	if format == "mov" {
		args = append(args, "-metadata:s:a:0", "language=fra", "-metadata:s:s:1", "language=fra")
	}
	args = append(args, extra...)
	args = append(args, "-f", format, path)
	if b, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("make %s: %v: %s", ext, err, b)
	}
	return path
}

func packetHash(t *testing.T, path, stream string) string {
	t.Helper()
	b, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", stream, "-c", "copy", "-f", "streamhash", "-hash", "sha256", "-").CombinedOutput()
	if err != nil {
		t.Fatalf("hash %s: %v: %s", path, err, b)
	}
	return strings.TrimSpace(string(b))
}

func TestLosslessRewrite(t *testing.T) {
	for _, ext := range []string{".mp4", ".m4v", ".mov"} {
		t.Run(ext, func(t *testing.T) {
			in := fixture(t, ext)
			src, err := Probe(in)
			if err != nil {
				t.Fatal(err)
			}
			if len(src.Tracks) != 6 || src.Tracks[2].Language != "en" || src.Tracks[1].Language != "fr" || !src.Tracks[1].Default || src.Tracks[2].Default || src.Tracks[2].Name != "English stereo" {
				t.Fatalf("source tracks: %+v", src.Tracks)
			}
			name := "English main"
			plan := media.Plan{Tracks: []media.PlannedTrack{{Number: src.Tracks[0].Number, Default: src.Tracks[0].Default}, {Number: src.Tracks[2].Number, Default: true, Name: &name}, {Number: src.Tracks[1].Number, Language: "ger"}, {Number: src.Tracks[4].Number, Forced: !src.Tracks[4].ForcedReadOnly}}}
			out := filepath.Join(t.TempDir(), "out"+ext)
			res, err := Apply(context.Background(), in, out, plan)
			if err != nil {
				t.Fatal(err)
			}
			if err := Verify(src, out, plan, res); err != nil {
				t.Fatal(err)
			}
			if res.BytesOut >= res.BytesIn {
				t.Fatalf("dropping tracks did not reduce file: %+v", res)
			}
			for from, to := range map[string]string{"0:v:0": "0:v:0", "0:a:1": "0:a:0", "0:a:0": "0:a:1", "0:s:0": "0:s:0"} {
				if packetHash(t, in, from) != packetHash(t, out, to) {
					t.Fatalf("changed stream %s", from)
				}
			}
			if b, err := exec.Command("ffmpeg", "-v", "error", "-ss", "1.5", "-i", out, "-frames:v", "1", "-f", "null", "-").CombinedOutput(); err != nil {
				t.Fatalf("seek: %v: %s", err, b)
			}
		})
	}
}

func TestFragmentedRefused(t *testing.T) {
	in := fixture(t, ".mp4", "-movflags", "+frag_keyframe+empty_moov")
	if _, err := Probe(in); err == nil {
		t.Fatal("fragmented file accepted")
	}
}

func TestQuickTimePCM(t *testing.T) {
	in := fixture(t, ".mov", "-c:a", "pcm_s16le")
	src, err := Probe(in)
	if err != nil {
		t.Fatal(err)
	}
	plan := media.Plan{Tracks: []media.PlannedTrack{
		{Number: src.Tracks[0].Number, Default: true},
		{Number: src.Tracks[3].Number, Default: true},
	}}
	out := filepath.Join(t.TempDir(), "pcm.mov")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(src, out, plan, res); err != nil {
		t.Fatal(err)
	}
	if packetHash(t, in, "0:a:2") != packetHash(t, out, "0:a:0") {
		t.Fatal("PCM payload changed")
	}
}

func TestChapterTracksPreserved(t *testing.T) {
	path := fixture(t, ".mp4")
	dir := t.TempDir()
	meta := filepath.Join(dir, "chapters.txt")
	if err := os.WriteFile(meta, []byte(";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=1000\ntitle=Opening\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=1000\nEND=2000\ntitle=Ending\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(dir, "chapters.mp4")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-i", meta, "-map", "0", "-map_chapters", "1", "-c", "copy", in).CombinedOutput(); err != nil {
		t.Fatalf("chapters: %v: %s", err, b)
	}
	src, err := Probe(in)
	if err != nil {
		t.Fatal(err)
	}
	var plan media.Plan
	for _, track := range src.Tracks {
		if track.Type == media.Audio && track.TypeIndex != 0 {
			continue
		}
		plan.Tracks = append(plan.Tracks, media.PlannedTrack{Number: track.Number, Default: track.Default, Forced: track.Forced})
	}
	out := filepath.Join(dir, "out.mp4")
	res, err := Apply(context.Background(), in, out, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(src, out, plan, res); err != nil {
		t.Fatal(err)
	}
	get := func(path string) string {
		b, err := exec.Command("ffprobe", "-v", "error", "-show_chapters", "-of", "json", path).CombinedOutput()
		if err != nil {
			t.Fatalf("ffprobe chapters: %v: %s", err, b)
		}
		return string(b)
	}
	if before, after := get(in), get(out); before != after || !strings.Contains(after, "Opening") {
		t.Fatalf("chapters changed: %s -> %s", before, after)
	}
}
