package ebml

import "io"

// BufReaderAt caches one window of an io.ReaderAt, so the many small,
// mostly sequential reads of a remux don't each cost a system call.
type BufReaderAt struct {
	r   io.ReaderAt
	buf []byte
	off int64
	n   int
}

func NewBufReaderAt(r io.ReaderAt, size int) *BufReaderAt {
	return &BufReaderAt{r: r, buf: make([]byte, size)}
}

// Size is how much the window holds.
func (b *BufReaderAt) Size() int64 { return int64(len(b.buf)) }

func (b *BufReaderAt) has(off, n int64) bool {
	return off >= b.off && off+n <= b.off+int64(b.n)
}

// fill moves the window to off. What it already holds from there on is kept,
// so reading forward never reads the same bytes twice.
func (b *BufReaderAt) fill(off int64) error {
	keep := 0
	if off >= b.off && off < b.off+int64(b.n) {
		keep = copy(b.buf, b.buf[off-b.off:b.n])
	}
	n, err := b.r.ReadAt(b.buf[keep:], off+int64(keep))
	b.off, b.n = off, keep+n
	return err
}

func (b *BufReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if !b.has(off, int64(len(p))) {
		if len(p) > len(b.buf)/2 {
			return b.r.ReadAt(p, off)
		}
		if err := b.fill(off); err != nil && b.n < len(p) {
			return copy(p, b.buf[:b.n]), err
		}
	}
	return copy(p, b.buf[off-b.off:b.n]), nil
}

// Slice is the n bytes at off, n at most Size, without copying them. It is
// only good until the next call.
func (b *BufReaderAt) Slice(off, n int64) ([]byte, error) {
	if !b.has(off, n) {
		if n > b.Size() {
			return nil, io.ErrShortBuffer
		}
		if err := b.fill(off); err != nil && int64(b.n) < n {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	return b.buf[off-b.off:][:n], nil
}
