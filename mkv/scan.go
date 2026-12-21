package mkv

import (
	"errors"
	"fmt"
	"io"

	"github.com/deranjer/media-tidy/ebml"
)

var ErrNotMatroska = errors.New("not a Matroska/WebM file")

// layout is the top-level structure of a file.
type layout struct {
	ebmlHeader ebml.Header
	segment    ebml.Header
	segEnd     int64
	top        []ebml.Header // level-1 elements; unknown cluster sizes resolved
}

func (l *layout) first(id uint32) (ebml.Header, bool) {
	for _, h := range l.top {
		if h.ID == id {
			return h, true
		}
	}
	return ebml.Header{}, false
}

func (l *layout) all(id uint32) []ebml.Header {
	var out []ebml.Header
	for _, h := range l.top {
		if h.ID == id {
			out = append(out, h)
		}
	}
	return out
}

// scan reads the top-level layout. Headers are read through a small cache
// of their own, so walking thousands of clusters only reads their headers.
// With metaOnly it stops at the first cluster once Info and Tracks are
// known (looking them up through the SeekHead when they come later).
func scan(file io.ReaderAt, fileSize int64, metaOnly bool) (*layout, error) {
	r := ebml.NewBufReaderAt(file, 4096)
	h, err := ebml.ReadHeader(r, 0)
	if err != nil || h.ID != idEBML || h.Size == ebml.UnknownSize {
		return nil, ErrNotMatroska
	}
	l := &layout{ebmlHeader: h}
	off := h.End()
	for {
		s, err := ebml.ReadHeader(r, off)
		if err != nil {
			return nil, fmt.Errorf("finding segment: %w", err)
		}
		if s.ID == idSegment {
			l.segment = s
			break
		}
		if s.Size == ebml.UnknownSize {
			return nil, ErrNotMatroska
		}
		off = s.End()
	}
	l.segEnd = fileSize
	if l.segment.Size != ebml.UnknownSize && l.segment.End() < fileSize {
		l.segEnd = l.segment.End()
	}
	off = l.segment.DataOffset()
	for off < l.segEnd {
		if l.segEnd-off < 2 {
			break // trailing padding
		}
		e, err := ebml.ReadHeader(r, off)
		if err != nil {
			return nil, fmt.Errorf("reading segment at %d: %w", off, err)
		}
		if metaOnly && e.ID == idCluster {
			return l, l.seekMeta(r)
		}
		if e.Size == ebml.UnknownSize {
			if e.ID != idCluster {
				return nil, fmt.Errorf("element %X at %d has unknown size; only clusters may", e.ID, off)
			}
			end, err := clusterEnd(r, e, l.segEnd)
			if err != nil {
				return nil, err
			}
			e.Size = end - e.DataOffset()
		}
		if e.End() > l.segEnd {
			return nil, fmt.Errorf("element %X at %d runs past the end of the file (truncated?)", e.ID, off)
		}
		l.top = append(l.top, e)
		off = e.End()
	}
	return l, nil
}

// clusterEnd finds where an unknown-size cluster stops: at the next
// level-1 element or the end of the segment.
func clusterEnd(r io.ReaderAt, c ebml.Header, segEnd int64) (int64, error) {
	off := c.DataOffset()
	for off < segEnd {
		ch, err := ebml.ReadHeader(r, off)
		if err != nil {
			return 0, fmt.Errorf("cluster at %d: %w", c.Offset, err)
		}
		if isTopLevel(ch.ID) {
			return off, nil
		}
		if ch.Size == ebml.UnknownSize {
			return 0, fmt.Errorf("unknown-size element %X inside cluster at %d", ch.ID, c.Offset)
		}
		off = ch.End()
	}
	return segEnd, nil
}

func readData(r io.ReaderAt, h ebml.Header) ([]byte, error) {
	if h.Size > 64<<20 {
		return nil, fmt.Errorf("element %X is %d bytes, too large to load", h.ID, h.Size)
	}
	b := make([]byte, h.Size)
	if _, err := r.ReadAt(b, h.DataOffset()); err != nil && !(errors.Is(err, io.EOF) && len(b) == 0) {
		return nil, err
	}
	return b, nil
}

// seekMeta adds Info, Tracks and Chapters from the SeekHead when the scan stopped
// before reaching them.
func (l *layout) seekMeta(r io.ReaderAt) error {
	need := map[uint32]bool{}
	for _, id := range []uint32{idInfo, idTracks, idChapters} {
		if _, ok := l.first(id); !ok {
			need[id] = true
		}
	}
	if len(need) == 0 {
		return nil
	}
	for _, sh := range l.all(idSeekHead) {
		data, err := readData(r, sh)
		if err != nil {
			return err
		}
		seeks, err := ebml.Children(data)
		if err != nil {
			return fmt.Errorf("seek head: %w", err)
		}
		for _, s := range seeks {
			kids, err := ebml.Children(s.Data)
			if err != nil {
				continue
			}
			var id uint32
			var pos int64 = -1
			for _, k := range kids {
				switch k.ID {
				case idSeekID:
					id = uint32(ebml.Uint(k.Data))
				case idSeekPos:
					pos = int64(ebml.Uint(k.Data))
				}
			}
			if !need[id] || pos < 0 {
				continue
			}
			e, err := ebml.ReadHeader(r, l.segment.DataOffset()+pos)
			if err != nil || e.ID != id || e.Size == ebml.UnknownSize || e.End() > l.segEnd {
				continue
			}
			l.top = append(l.top, e)
			delete(need, id)
		}
	}
	if need[idTracks] {
		return fmt.Errorf("file has no Tracks element before its first cluster or in its SeekHead")
	}
	return nil
}
