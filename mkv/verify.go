package mkv

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/deranjer/media-tidy/ebml"
	"github.com/deranjer/media-tidy/media"
)

// Verify re-reads out and checks it holds exactly the planned tracks, with
// the planned flags, and every frame the remux wrote for each of them.
func Verify(src *media.File, out string, plan media.Plan, res *media.Result) error {
	got, err := Probe(out)
	if err != nil {
		return fmt.Errorf("verify: reading new file: %w", err)
	}
	if len(got.Tracks) != len(plan.Tracks) {
		return fmt.Errorf("verify: new file has %d tracks, plan has %d", len(got.Tracks), len(plan.Tracks))
	}
	for i, pt := range plan.Tracks {
		want, _ := src.Track(pt.Number)
		g := got.Tracks[i]
		name := want.Name
		if pt.Name != nil {
			name = *pt.Name
		}
		switch {
		case g.Name != name:
			return fmt.Errorf("verify: output track %d is named %q, expected %q", i+1, g.Name, name)
		case g.UID != want.UID || g.Type != want.Type || g.Codec != want.Codec:
			return fmt.Errorf("verify: output track %d is not source track %d", i+1, pt.Number)
		case g.Default != pt.Default || g.Forced != pt.Forced:
			return fmt.Errorf("verify: output track %d has the wrong default/forced flags", i+1)
		case pt.Language != "" && g.RawLanguage != pt.Language:
			return fmt.Errorf("verify: output track %d has language %q, expected %q", i+1, g.RawLanguage, pt.Language)
		case pt.Language == "" && g.RawLanguage != want.RawLanguage:
			return fmt.Errorf("verify: output track %d lost its language %q", i+1, want.RawLanguage)
		}
	}
	if err := sameChapters(src, got, plan.TidyChapters); err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	if res == nil {
		return nil
	}
	counts, err := countBlocks(out)
	if err != nil {
		return fmt.Errorf("verify: %w", err)
	}
	for i, pt := range plan.Tracks {
		if counts[uint64(i+1)] != res.Blocks[pt.Number] {
			return fmt.Errorf("verify: track %d has %d frames, expected %d", i+1, counts[uint64(i+1)], res.Blocks[pt.Number])
		}
	}
	return nil
}

// sameChapters checks that every chapter is there at its time, with its own
// name or, when tidied, no numbered name in another language.
func sameChapters(src, got *media.File, tidy bool) error {
	if len(src.Chapters) != len(got.Chapters) {
		return fmt.Errorf("new file has %d chapters, expected %d", len(got.Chapters), len(src.Chapters))
	}
	for i, w := range src.Chapters {
		g := got.Chapters[i]
		if g.UID != w.UID || g.Start != w.Start || g.End != w.End {
			return fmt.Errorf("chapter %d moved", i+1)
		}
		var names []string
		for _, n := range w.Names {
			if t, ok := media.TidyChapter(n); tidy && ok {
				n = t
			}
			if !tidy || !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
		have := g.Names
		if tidy { // twins are written once
			have = slices.Compact(slices.Clone(have))
		}
		if !slices.Equal(names, have) {
			return fmt.Errorf("chapter %d is named %q, expected %q", i+1, g.Names, names)
		}
	}
	return nil
}

// CountBlocks counts frames per track number in a file, reading only headers.
func countBlocks(path string) (map[uint64]int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	r := ebml.NewBufReaderAt(f, headerWindow)
	l, err := scan(f, st.Size(), false)
	if err != nil {
		return nil, err
	}
	rm := &remuxer{h: r}
	counts := map[uint64]int64{}
	for _, c := range l.all(idCluster) {
		for off := c.DataOffset(); off < c.End(); {
			h, err := ebml.ReadHeader(r, off)
			if err != nil {
				return nil, err
			}
			if h.Size == ebml.UnknownSize || h.End() > c.End() {
				return nil, fmt.Errorf("bad element in cluster at %d", c.Offset)
			}
			off = h.End()
			switch h.ID {
			case idSimpleBlock:
				t, _, _, _, err := rm.blockTrack(h.DataOffset(), h.Size)
				if err != nil {
					return nil, err
				}
				counts[t]++
			case idBlockGroup:
				for o := h.DataOffset(); o < h.End(); {
					b, err := ebml.ReadHeader(r, o)
					if err != nil {
						return nil, err
					}
					if b.ID == idBlock {
						t, _, _, _, err := rm.blockTrack(b.DataOffset(), b.Size)
						if err != nil {
							return nil, err
						}
						counts[t]++
					}
					o = b.End()
				}
			}
		}
	}
	return counts, nil
}

// Backend is the Matroska implementation of media.Backend.
type Backend struct{}

func (Backend) Probe(path string) (*media.File, error) { return Probe(path) }
func (Backend) Apply(ctx context.Context, in, out string, plan media.Plan) (*media.Result, error) {
	return Apply(ctx, in, out, plan)
}
func (Backend) Verify(src *media.File, out string, plan media.Plan, res *media.Result) error {
	return Verify(src, out, plan, res)
}
