package mp4

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"sort"

	"github.com/deranjer/media-tidy/media"
)

// Backend implements the same probe, apply, and verify interface as Matroska.
type Backend struct{}

func (Backend) Probe(path string) (*media.File, error) { return Probe(path) }

func (Backend) Apply(ctx context.Context, in, out string, plan media.Plan) (*media.Result, error) {
	return Apply(ctx, in, out, plan)
}

func (Backend) Verify(src *media.File, out string, plan media.Plan, res *media.Result) error {
	return Verify(src, out, plan, res)
}

func (t *track) edit(pt media.PlannedTrack) error {
	if pt.Convert != nil {
		return unsupported("codec conversion")
	}
	if pt.Default != t.info.Default {
		// MP4 marks the default alternate track as enabled in tkhd.
		if pt.Default {
			t.header.data[3] |= 1
		} else {
			t.header.data[3] &^= 1
		}
	}
	if pt.Language != "" {
		off, err := languageOffset(t.mdhd.data)
		if err != nil {
			return err
		}
		be.PutUint16(t.mdhd.data[off:], encodeLanguage(pt.Language))
		t.mdia.remove("elng") // extended language otherwise overrides mdhd
	}
	if pt.Name != nil {
		t.setName(*pt.Name)
	}
	if pt.Forced != t.info.Forced {
		if t.info.Type != media.Subtitle {
			return unsupported("forced flag on non-subtitle track")
		}
		for _, entry := range t.entries {
			if entry.name != "tx3g" || len(entry.data) < 12 {
				return unsupported("forced flag on non-timed-text subtitle track")
			}
			flags := be.Uint32(entry.data[8:])
			if pt.Forced {
				flags |= 0xc0000000
			} else {
				flags &^= 0x80000000
			}
			be.PutUint32(entry.data[8:], flags)
		}
		data := append([]byte(nil), t.stsd.data[:8]...)
		for _, entry := range t.entries {
			data = entry.appendTo(data)
		}
		t.stsd.data = data
	}
	return nil
}

func (m *movie) selectTracks(plan media.Plan) ([]*track, error) {
	if err := plan.Validate(m.file); err != nil {
		return nil, err
	}
	byID := map[uint64]*track{}
	for _, t := range m.tracks {
		byID[t.info.Number] = t
	}
	keep := map[uint64]bool{}
	var selected []*track
	for _, pt := range plan.Tracks {
		t := byID[pt.Number]
		if err := t.edit(pt); err != nil {
			return nil, fmt.Errorf("track %d: %w", pt.Number, err)
		}
		selected = append(selected, t)
		keep[pt.Number] = true
	}
	// A kept track may depend on another track, e.g. subtitles, chapters or
	// an auxiliary video track. Do not leave dangling references.
	for _, t := range selected {
		if refs := t.atom.child("tref"); refs != nil {
			for _, ref := range refs.children {
				if len(ref.data)%4 != 0 {
					return nil, fmt.Errorf("invalid track reference")
				}
				for i := 0; i < len(ref.data); i += 4 {
					if id := be.Uint32(ref.data[i:]); id != 0 && !keep[uint64(id)] {
						return nil, unsupported(fmt.Sprintf("track %d references removed track %d", t.info.Number, id))
					}
				}
			}
		}
	}
	// Keep non-track metadata, in its original order, and insert tracks in
	// the plan's requested order at the first track position.
	var children []*box
	added := false
	for _, b := range m.root.children {
		if b.name != "trak" {
			children = append(children, b)
			continue
		}
		if !added {
			for _, t := range selected {
				children = append(children, t.atom)
			}
			added = true
		}
	}
	m.root.children = children
	return selected, nil
}

// Apply makes one new mdat in source-file order with only the selected
// chunks. The movie header comes before the media for quick playback startup.
func Apply(ctx context.Context, in, out string, plan media.Plan) (*media.Result, error) {
	f, err := os.Open(in)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m, err := readMovie(f, true)
	if err != nil {
		return nil, err
	}
	if plan.TidyChapters {
		return nil, unsupported("renaming MP4/QuickTime chapters")
	}
	selected, err := m.selectTracks(plan)
	if err != nil {
		return nil, err
	}
	var chunks []*chunk
	var total int64
	for _, t := range selected {
		for i := range t.chunks {
			c := &t.chunks[i]
			if c.size > math.MaxInt64-total {
				return nil, fmt.Errorf("media data too large")
			}
			total += c.size
			chunks = append(chunks, c)
		}
	}
	sort.SliceStable(chunks, func(i, j int) bool { return chunks[i].offset < chunks[j].offset })
	end := int64(0)
	for _, c := range chunks {
		if c.size > 0 && c.offset < end {
			return nil, unsupported("overlapping sample chunks")
		}
		if c.size > 0 {
			end = c.offset + c.size
		}
	}
	var at int64
	for _, e := range m.prefix {
		at += e.end - e.start
	}
	header := dataHeader(total)
	at += int64(len(header))
	// Reserve the offset table widths before calculating where media starts.
	// Files that might exceed the 32-bit range use co64 for every track.
	wide := uint64(total)+uint64(at)+maxMovieSize > math.MaxUint32
	for _, t := range selected {
		t.prepareOffsets(wide)
	}
	if m.root.size() > maxMovieSize {
		return nil, unsupported("oversized output movie header")
	}
	at += int64(m.root.size())
	if total > math.MaxInt64-at {
		return nil, fmt.Errorf("media data too large")
	}
	for _, c := range chunks {
		c.output = at
		at += c.size
	}
	for _, t := range selected {
		t.writeOffsets()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	output, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return nil, err
	}
	done := false
	defer func() {
		output.Close()
		if !done {
			os.Remove(out)
		}
	}()
	for _, e := range m.prefix {
		if err := copyExtent(output, f, e.start, e.end-e.start); err != nil {
			return nil, err
		}
	}
	if _, err := output.Write(m.root.bytes()); err != nil {
		return nil, err
	}
	if _, err := output.Write(header); err != nil {
		return nil, err
	}
	if err := copyChunks(ctx, output, f, chunks, total); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := output.Close(); err != nil {
		return nil, err
	}
	done = true
	res := &media.Result{BytesIn: m.size, BytesOut: at, Blocks: map[uint64]int64{}}
	for _, t := range selected {
		res.Blocks[t.info.Number] = int64(t.samples)
	}
	return res, nil
}

// Coalesce adjacent chunks, so interleaved files with mostly retained tracks
// need a large read and write instead of two I/O calls for every small chunk.
func copyChunks(ctx context.Context, w io.Writer, r io.ReaderAt, chunks []*chunk, total int64) error {
	buf := make([]byte, 1<<20)
	var copied int64
	for i := 0; i < len(chunks); {
		off := chunks[i].offset
		end := off + chunks[i].size
		i++
		for i < len(chunks) && chunks[i].offset == end {
			end += chunks[i].size
			i++
		}
		for off < end {
			if err := ctx.Err(); err != nil {
				return err
			}
			p := buf[:min(int64(len(buf)), end-off)]
			if _, err := r.ReadAt(p, off); err != nil {
				return err
			}
			n, err := w.Write(p)
			if err != nil {
				return err
			}
			if n != len(p) {
				return io.ErrShortWrite
			}
			off += int64(n)
			copied += int64(n)
			media.Progress(ctx, copied, total)
		}
	}
	return nil
}

// Verify checks the resulting movie's track order, metadata, sample counts
// and the bounds of every sample chunk before the original can be replaced.
func Verify(src *media.File, out string, plan media.Plan, res *media.Result) error {
	f, err := os.Open(out)
	if err != nil {
		return err
	}
	defer f.Close()
	m, err := readMovie(f, true)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if len(m.tracks) != len(plan.Tracks) {
		return fmt.Errorf("verify: wrong number of tracks")
	}
	for i, pt := range plan.Tracks {
		want, ok := src.Track(pt.Number)
		if !ok {
			return fmt.Errorf("verify: unknown source track %d", pt.Number)
		}
		got := m.tracks[i]
		name, lang := want.Name, want.RawLanguage
		if pt.Name != nil {
			name = *pt.Name
		}
		if pt.Language != "" {
			lang = terminologyLanguage(pt.Language)
		}
		if got.info.Number != want.Number || got.info.Type != want.Type || got.info.Codec != want.Codec || got.info.Name != name || got.info.RawLanguage != lang || got.info.Default != pt.Default || got.info.Forced != pt.Forced {
			return fmt.Errorf("verify: track %d metadata differs from plan", pt.Number)
		}
		if res != nil && int64(got.samples) != res.Blocks[pt.Number] {
			return fmt.Errorf("verify: track %d sample count differs", pt.Number)
		}
	}
	return nil
}
