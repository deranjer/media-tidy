package apply

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestProbes(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	p := filepath.Join(t.TempDir(), "a.mkv")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=d=1", "-c:a", "aac", p).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, b)
	}
	var c Probes
	first, err := c.Probe(p)
	if err != nil || len(first.Tracks) != 1 {
		t.Fatal(first, err)
	}
	if again, err := c.Probe(p); err != nil || again != first {
		t.Fatal("an unchanged file was read again", err)
	}
	if err := os.Chtimes(p, time.Now(), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if again, err := c.Probe(p); err != nil || again == first {
		t.Fatal("a changed file was not read again", err)
	}
	os.Remove(p)
	if _, err := c.Probe(p); err == nil {
		t.Fatal("a file that is gone was remembered")
	}
}
