package ebml

import (
	"bytes"
	"io"
	"math/rand"
	"testing"
)

type counted struct {
	r io.ReaderAt
	n int64
}

func (c *counted) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.n += int64(n)
	return n, err
}

func TestBufReaderAt(t *testing.T) {
	data := make([]byte, 100_000)
	rand.New(rand.NewSource(1)).Read(data)
	src := &counted{r: bytes.NewReader(data)}
	b := NewBufReaderAt(src, 4096)
	// Anywhere, any size, also past the end: the same as the source.
	rnd := rand.New(rand.NewSource(2))
	for i := 0; i < 20000; i++ {
		off, n := rnd.Int63n(101_000), rnd.Intn(5000)
		got, want := make([]byte, n), make([]byte, n)
		gn, gerr := b.ReadAt(got, off)
		wn, _ := bytes.NewReader(data).ReadAt(want, off)
		if n > 0 && (gn != wn || !bytes.Equal(got, want) || (gerr == nil) != (gn == n)) {
			t.Fatalf("ReadAt(%d bytes at %d) = %d, %v; want %d", n, off, gn, gerr, wn)
		}
		s, err := b.Slice(off, int64(n))
		if n <= 4096 && (err == nil) != (wn == n) || err == nil && !bytes.Equal(s, want) {
			t.Fatalf("Slice(%d bytes at %d): %v", n, off, err)
		}
	}
	// Reading forward reads every byte once.
	src.n, b = 0, NewBufReaderAt(src, 4096)
	for off := int64(0); off+700 <= int64(len(data)); off += 700 {
		if s, err := b.Slice(off, 700); err != nil || !bytes.Equal(s, data[off:off+700]) {
			t.Fatal(off, err)
		}
	}
	if src.n > int64(len(data)) {
		t.Fatalf("read %d bytes of %d", src.n, len(data))
	}
}
