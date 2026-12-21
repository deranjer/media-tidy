package mkv

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/deranjer/media-tidy/ebml"
)

// sparse is a file that is mostly zeros: parts by offset.
type sparse struct {
	parts map[int64][]byte
	size  int64
}

func (s sparse) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= s.size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), s.size-off))
	clear(p[:n])
	for at, b := range s.parts {
		lo, hi := max(at, off), min(at+int64(len(b)), off+int64(n))
		if lo < hi {
			copy(p[lo-off:hi-off], b[lo-at:hi-at])
		}
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// header is an element header for size bytes that are not there.
func header(id uint32, size int64) []byte {
	return append(ebml.EncodeID(id), ebml.EncodeVintN(uint64(size), 8)...)
}

func block(track byte, data ...byte) []byte {
	return ebml.Element(idSimpleBlock, append([]byte{0x80 | track, 0, 0, 0x80}, data...))
}

// Offsets and sizes past 4 GB must hold where an int has 32 bits (armv7).
// Run with GOARCH=386 or arm to see it matter.
func TestPast4GB(t *testing.T) {
	const gap = int64(5) << 30
	head := ebml.Element(idEBML, nil)
	tracks := ebml.Element(idTracks, ebml.Element(idTrackEntry, ebml.UintElement(idTrackNumber, 1)))
	cluster := ebml.Element(idCluster, append(ebml.UintElement(idTimestamp, 7), block(1, 1, 2, 3)...))

	// EBML header, segment, tracks, a 5 GB filler, a cluster.
	void := header(idVoid, gap)
	seg := int64(len(tracks)) + int64(len(void)) + gap + int64(len(cluster))
	front := bytes.Join([][]byte{head, header(idSegment, seg), tracks, void}, nil)
	at := int64(len(front)) + gap
	f := sparse{map[int64][]byte{0: front, at: cluster}, at + int64(len(cluster))}

	l, err := scan(f, f.size, false)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := l.first(idCluster)
	if !ok || c.Offset != at || l.segEnd != f.size {
		t.Fatalf("cluster at %d, segment ends at %d; want %d and %d", c.Offset, l.segEnd, at, f.size)
	}

	// Rewrite that cluster as if 5 GB had been written already.
	var out bytes.Buffer
	rm := &remuxer{ctx: context.Background(), src: f, r: ebml.NewBufReaderAt(f, 4096),
		w:      &countingWriter{w: bufio.NewWriter(&out), n: gap},
		newNum: map[uint64]uint64{1: 1}, blocks: map[uint64]int64{}, cueOn: 1}
	if err := rm.cluster(c); err != nil {
		t.Fatal(err)
	}
	rm.w.w.Flush()
	if !bytes.HasSuffix(out.Bytes(), block(1, 1, 2, 3)) || rm.blocks[1] != 1 {
		t.Fatalf("the block did not survive: %x", out.Bytes())
	}
	if len(rm.cues) != 1 || rm.cues[0].clusterPos != uint64(gap) || rm.w.n != gap+int64(out.Len()) {
		t.Fatalf("cue %+v, written %d", rm.cues, rm.w.n)
	}
}

// A damaged size is an error, not a huge allocation (a crash with 32 bits).
func TestHugeSizes(t *testing.T) {
	const huge = int64(3) << 30
	inner := header(idTimestamp, huge)
	h := header(idCluster, int64(len(inner))+huge)
	f := sparse{map[int64][]byte{0: append(h, inner...)}, int64(len(h)+len(inner)) + huge}
	c, err := ebml.ReadHeader(f, 0)
	if err != nil {
		t.Fatal(err)
	}
	rm := &remuxer{src: f, r: ebml.NewBufReaderAt(f, 4096), w: &countingWriter{w: bufio.NewWriter(io.Discard)}}
	if err := rm.cluster(c); err == nil || !strings.Contains(err.Error(), "bad timestamp") {
		t.Errorf("cluster: %v", err)
	}
	if _, err := readData(f, ebml.Header{ID: idTracks, Size: huge}); err == nil {
		t.Error("a 3 GB Tracks element was loaded")
	}
	if _, err := ebml.Children(header(idTracks, huge)); err == nil {
		t.Error("a child larger than its parent was accepted")
	}
}
