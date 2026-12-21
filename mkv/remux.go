package mkv

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"

	"github.com/deranjer/media-tidy/ebml"
	"github.com/deranjer/media-tidy/media"
)

// piece is part of an output element: literal bytes, or a run copied from the input.
type piece struct {
	lit []byte
	off int64
	n   int64
}

func (p piece) size() int64 {
	if p.lit != nil {
		return int64(len(p.lit))
	}
	return p.n
}

func piecesSize(ps []piece) int64 {
	var n int64
	for _, p := range ps {
		n += p.size()
	}
	return n
}

type countingWriter struct {
	w *bufio.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

type cuePoint struct {
	time, track, clusterPos uint64
}

// headerWindow suits reading headers alone: frames larger than it are skipped.
const headerWindow = 64 << 10

type remuxer struct {
	ctx      context.Context
	src      io.ReaderAt
	r        *ebml.BufReaderAt
	h        *ebml.BufReaderAt // what cluster headers are read through
	w        *countingWriter
	segData  int64             // output offset of the segment payload
	newNum   map[uint64]uint64 // source track number -> output track number
	srcNum   map[uint64]uint64 // output -> source
	cueOn    uint64            // output track number that gets cue points
	cues     []cuePoint
	blocks   map[uint64]int64 // by source track number
	keptUIDs map[uint64]bool
	out      *os.File
}

// Apply writes out with the tracks plan asks for. in is never changed.
func Apply(ctx context.Context, in, out string, plan media.Plan) (*media.Result, error) {
	src, err := Probe(in)
	if err != nil {
		return nil, err
	}
	if err := plan.Validate(src); err != nil {
		return nil, err
	}
	for _, pt := range plan.Tracks {
		if pt.Convert != nil {
			return nil, fmt.Errorf("track %d: converting codecs: %w", pt.Number, media.ErrUnsupported)
		}
	}

	f, err := os.Open(in)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	r := ebml.NewBufReaderAt(f, 8<<20)
	l, err := scan(f, st.Size(), false)
	if err != nil {
		return nil, err
	}

	of, err := os.OpenFile(out, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		of.Close()
		if !ok {
			os.Remove(out)
		}
	}()

	rm := &remuxer{ctx: ctx, src: f, r: r, w: &countingWriter{w: bufio.NewWriterSize(of, 4<<20)},
		newNum: map[uint64]uint64{}, srcNum: map[uint64]uint64{}, blocks: map[uint64]int64{},
		keptUIDs: map[uint64]bool{}, out: of}
	for i, pt := range plan.Tracks {
		rm.newNum[pt.Number] = uint64(i + 1)
		rm.srcNum[uint64(i+1)] = pt.Number
		if t, _ := src.Track(pt.Number); t.UID != 0 {
			rm.keptUIDs[t.UID] = true
		}
	}
	// Cue points go on the first kept video track, or else the first kept track.
	for _, pt := range plan.Tracks {
		if t, _ := src.Track(pt.Number); t.Type == media.Video {
			rm.cueOn = rm.newNum[pt.Number]
			break
		}
	}
	if rm.cueOn == 0 {
		rm.cueOn = 1
	}

	if err := rm.write(l, plan); err != nil {
		return nil, err
	}
	if err := of.Sync(); err != nil {
		return nil, err
	}
	ok = true
	return &media.Result{BytesIn: st.Size(), BytesOut: rm.w.n, Blocks: rm.blocks}, nil
}

func (rm *remuxer) copyRange(off, n int64) error {
	for n > 0 {
		b, err := rm.r.Slice(off, min(n, 1<<20))
		if err != nil {
			return err
		}
		if _, err := rm.w.Write(b); err != nil {
			return err
		}
		off, n = off+int64(len(b)), n-int64(len(b))
	}
	return nil
}

func (rm *remuxer) writePieces(ps []piece) error {
	for _, p := range ps {
		if p.lit != nil {
			if _, err := rm.w.Write(p.lit); err != nil {
				return err
			}
		} else if err := rm.copyRange(p.off, p.n); err != nil {
			return err
		}
	}
	return nil
}

const seekEntrySize = 21 // Seek(2+1) + SeekID(2+1+4) + SeekPosition(2+1+8)

func (rm *remuxer) write(l *layout, plan media.Plan) error {
	// EBML header, as it was.
	if err := rm.copyRange(l.ebmlHeader.Offset, l.ebmlHeader.End()-l.ebmlHeader.Offset); err != nil {
		return err
	}
	// Segment with an 8-byte size, patched at the end.
	segSizeAt := rm.w.n + 4
	if _, err := rm.w.Write(append(ebml.EncodeID(idSegment), ebml.EncodeVintN(0, 8)...)); err != nil {
		return err
	}
	rm.segData = rm.w.n

	// Metadata to write before the clusters.
	tracks, err := rm.buildTracks(l, plan)
	if err != nil {
		return err
	}
	type meta struct {
		id   uint32
		data []byte      // rebuilt element, or
		raw  ebml.Header // copied as it was
	}
	var metas []meta
	if h, ok := l.first(idInfo); ok {
		metas = append(metas, meta{id: idInfo, raw: h})
	}
	metas = append(metas, meta{id: idTracks, data: tracks})
	if h, ok := l.first(idChapters); ok {
		m := meta{id: idChapters, raw: h}
		if plan.TidyChapters {
			data, err := readData(rm.r, h)
			if err != nil {
				return err
			}
			if data, err = tidyChapters(data); err != nil {
				return err
			}
			m.data = ebml.Element(idChapters, data)
		}
		metas = append(metas, m)
	}
	for _, h := range l.all(idAttachments) {
		metas = append(metas, meta{id: idAttachments, raw: h})
	}
	for _, h := range l.all(idTags) {
		tags, err := rm.filterTags(h)
		if err != nil {
			return err
		}
		if tags != nil {
			metas = append(metas, meta{id: idTags, data: tags})
		}
	}

	// Reserve the SeekHead: one entry per metadata element plus Cues.
	slots := len(metas) + 1
	seekHeadAt := rm.w.n
	seekHeadLen := int64(4 + 8 + seekEntrySize*slots)
	if _, err := rm.w.Write(make([]byte, seekHeadLen)); err != nil {
		return err
	}
	type seek struct {
		id  uint32
		pos uint64
	}
	var seeks []seek
	for _, m := range metas {
		seeks = append(seeks, seek{m.id, uint64(rm.w.n - rm.segData)})
		if m.data != nil {
			if _, err := rm.w.Write(m.data); err != nil {
				return err
			}
		} else if err := rm.copyRange(m.raw.Offset, m.raw.End()-m.raw.Offset); err != nil {
			return err
		}
	}

	for _, h := range l.all(idCluster) {
		if err := rm.ctx.Err(); err != nil {
			return err
		}
		if err := rm.cluster(h); err != nil {
			return err
		}
		media.Progress(rm.ctx, h.End(), l.segEnd)
	}

	if len(rm.cues) > 0 {
		seeks = append(seeks, seek{idCues, uint64(rm.w.n - rm.segData)})
		if _, err := rm.w.Write(rm.buildCues()); err != nil {
			return err
		}
	}
	if err := rm.w.w.Flush(); err != nil {
		return err
	}

	// Patch the segment size and SeekHead in place.
	file := rm.out
	if _, err := file.WriteAt(ebml.EncodeVintN(uint64(rm.w.n-rm.segData), 8), segSizeAt); err != nil {
		return err
	}
	var sh []byte
	for _, s := range seeks {
		var pos [8]byte
		binary.BigEndian.PutUint64(pos[:], s.pos)
		entry := append(ebml.Element(idSeekID, ebml.EncodeID(s.id)), ebml.Element(idSeekPos, pos[:])...)
		sh = append(sh, ebml.Element(idSeek, entry)...)
	}
	head := append(ebml.EncodeID(idSeekHead), ebml.EncodeVintN(uint64(len(sh)), 8)...)
	head = append(head, sh...)
	if pad := seekHeadLen - int64(len(head)); pad > 0 {
		// Fill the unused slot with a Void element.
		head = append(head, ebml.EncodeID(idVoid)...)
		head = append(head, ebml.EncodeVintN(uint64(pad-9), 8)...)
		head = append(head, make([]byte, pad-9)...)
	}
	_, err = file.WriteAt(head, seekHeadAt)
	return err
}

// buildTracks writes the new Tracks element.
func (rm *remuxer) buildTracks(l *layout, plan media.Plan) ([]byte, error) {
	entries, err := trackEntries(rm.r, l)
	if err != nil {
		return nil, err
	}
	byNum := map[uint64]ebml.Elem{}
	for _, e := range entries {
		kids, err := ebml.Children(e.Data)
		if err != nil {
			return nil, err
		}
		for _, k := range kids {
			if k.ID == idTrackNumber {
				byNum[ebml.Uint(k.Data)] = e
			}
		}
	}
	var out []byte
	for _, pt := range plan.Tracks {
		kids, err := ebml.Children(byNum[pt.Number].Data)
		if err != nil {
			return nil, err
		}
		entry := ebml.UintElement(idTrackNumber, rm.newNum[pt.Number])
		for _, k := range kids {
			switch k.ID {
			case idTrackNumber, idFlagDefault, idFlagForced, idVoid, idCRC32:
				continue
			case idName:
				if pt.Name != nil {
					continue
				}
			case idLanguage, idLangBCP47:
				// A BCP 47 tag wins over Language, so an old one must go too.
				if pt.Language != "" {
					continue
				}
			}
			entry = append(entry, k.Raw...)
		}
		entry = append(entry, ebml.UintElement(idFlagDefault, b2u(pt.Default))...)
		entry = append(entry, ebml.UintElement(idFlagForced, b2u(pt.Forced))...)
		if pt.Language != "" {
			entry = append(entry, ebml.Element(idLanguage, []byte(pt.Language))...)
		}
		if pt.Name != nil && *pt.Name != "" {
			entry = append(entry, ebml.Element(idName, []byte(*pt.Name))...)
		}
		out = append(out, ebml.Element(idTrackEntry, entry)...)
	}
	return ebml.Element(idTracks, out), nil
}

func b2u(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

// filterTags drops tags that only describe removed tracks. nil means drop all.
func (rm *remuxer) filterTags(h ebml.Header) ([]byte, error) {
	data, err := readData(rm.r, h)
	if err != nil {
		return nil, err
	}
	kept := rm.keptUIDs
	tags, err := ebml.Children(data)
	if err != nil {
		return nil, fmt.Errorf("tags: %w", err)
	}
	var out []byte
	for _, tag := range tags {
		if tag.ID != idTag {
			continue
		}
		kids, err := ebml.Children(tag.Data)
		if err != nil {
			return nil, err
		}
		var rebuilt []byte
		drop := false
		for _, k := range kids {
			if k.ID != idTargets {
				rebuilt = append(rebuilt, k.Raw...)
				continue
			}
			tk, err := ebml.Children(k.Data)
			if err != nil {
				return nil, err
			}
			var targets []byte
			named, live := 0, 0
			for _, t := range tk {
				if t.ID == idTagTrackUID {
					uid := ebml.Uint(t.Data)
					if uid == 0 { // 0 means every track
						targets = append(targets, t.Raw...)
						continue
					}
					named++
					if !kept[uid] {
						continue
					}
					live++
				}
				targets = append(targets, t.Raw...)
			}
			if named > 0 && live == 0 {
				drop = true
			}
			rebuilt = append(rebuilt, ebml.Element(idTargets, targets)...)
		}
		if !drop {
			out = append(out, ebml.Element(idTag, rebuilt)...)
		}
	}
	if out == nil {
		return nil, nil
	}
	return ebml.Element(idTags, out), nil
}
