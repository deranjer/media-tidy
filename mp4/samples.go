package mp4

import (
	"fmt"
	"math"
)

type chunk struct {
	offset, size int64
	output       int64
}

// Bound the in-memory index independently of the movie size; a single MP4
// can describe millions of tiny chunks using a relatively small header.
const maxChunks = 4_000_000

type sampleSizes struct {
	count, fixed uint32
	data         []byte
	bits         byte
}

func readSizes(stbl *box) (sampleSizes, error) {
	if b := stbl.child("stsz"); b != nil {
		if len(b.data) < 12 {
			return sampleSizes{}, fmt.Errorf("invalid stsz")
		}
		s := sampleSizes{count: be.Uint32(b.data[8:]), fixed: be.Uint32(b.data[4:]), data: b.data[12:], bits: 32}
		if s.fixed == 0 && uint64(s.count)*4 != uint64(len(s.data)) {
			return s, fmt.Errorf("invalid sample size table")
		}
		return s, nil
	}
	b := stbl.child("stz2")
	if b == nil || len(b.data) < 12 {
		return sampleSizes{}, fmt.Errorf("missing or invalid sample sizes")
	}
	s := sampleSizes{count: be.Uint32(b.data[8:]), data: b.data[12:], bits: b.data[7]}
	if s.bits != 4 && s.bits != 8 && s.bits != 16 {
		return s, fmt.Errorf("invalid compact sample size width")
	}
	if (uint64(s.count)*uint64(s.bits)+7)/8 != uint64(len(s.data)) {
		return s, fmt.Errorf("invalid compact sample size table")
	}
	return s, nil
}

func (s sampleSizes) bytes(start, count uint32) (int64, error) {
	if start > s.count || count > s.count-start {
		return 0, fmt.Errorf("chunk exceeds sample count")
	}
	if s.fixed != 0 {
		n := uint64(s.fixed) * uint64(count)
		if n > math.MaxInt64 {
			return 0, fmt.Errorf("chunk too large")
		}
		return int64(n), nil
	}
	var n int64
	for i := start; i < start+count; i++ {
		switch s.bits {
		case 4:
			v := s.data[i/2]
			if i%2 == 0 {
				v >>= 4
			}
			n += int64(v & 15)
		case 8:
			n += int64(s.data[i])
		case 16:
			n += int64(be.Uint16(s.data[int(i)*2:]))
		case 32:
			n += int64(be.Uint32(s.data[int(i)*4:]))
		}
	}
	return n, nil
}

type chunkRun struct{ first, samples, description uint32 }

func (t *track) readChunks(mdats []extent, limit int) error {
	// Auxiliary offsets can refer to data outside the regular chunk tables.
	if t.stbl.child("saio") != nil || t.stbl.child("senc") != nil || t.stbl.child("saiz") != nil {
		return unsupported("auxiliary sample offsets or encryption")
	}
	sizes, err := readSizes(t.stbl)
	if err != nil {
		return err
	}
	t.samples = sizes.count
	offsets := t.stbl.child("stco")
	width := 4
	if b := t.stbl.child("co64"); b != nil {
		if offsets != nil {
			return fmt.Errorf("multiple chunk offset tables")
		}
		offsets, width = b, 8
	}
	if offsets == nil || len(offsets.data) < 8 {
		return fmt.Errorf("missing chunk offsets")
	}
	count := be.Uint32(offsets.data[4:])
	if uint64(count)*uint64(width) != uint64(len(offsets.data)-8) {
		return fmt.Errorf("invalid chunk offset table")
	}
	if uint64(count) > uint64(limit) {
		return unsupported("movie has too many sample chunks")
	}
	stsc := t.stbl.child("stsc")
	if stsc == nil || len(stsc.data) < 8 || uint64(be.Uint32(stsc.data[4:]))*12 != uint64(len(stsc.data)-8) {
		return fmt.Errorf("invalid sample-to-chunk table")
	}
	var runs []chunkRun
	for i := 8; i < len(stsc.data); i += 12 {
		r := chunkRun{be.Uint32(stsc.data[i:]), be.Uint32(stsc.data[i+4:]), be.Uint32(stsc.data[i+8:])}
		if r.first == 0 || r.first > count || r.samples == 0 || r.description == 0 || uint64(r.description) > uint64(len(t.entries)) || (len(runs) > 0 && r.first <= runs[len(runs)-1].first) {
			return fmt.Errorf("invalid sample-to-chunk run")
		}
		runs = append(runs, r)
	}
	if count == 0 {
		if sizes.count == 0 && len(runs) == 0 {
			return nil
		}
		return fmt.Errorf("samples without chunks")
	}
	if len(runs) == 0 || runs[0].first != 1 {
		return fmt.Errorf("first chunk has no sample description")
	}
	var sample uint32
	run := 0
	t.chunks = make([]chunk, 0, count)
	for i := uint32(0); i < count; i++ {
		if run+1 < len(runs) && runs[run+1].first == i+1 {
			run++
		}
		p := offsets.data[8+int(i)*width:]
		off := uint64(be.Uint32(p))
		if width == 8 {
			off = be.Uint64(p)
		}
		if off > math.MaxInt64 {
			return fmt.Errorf("chunk offset too large")
		}
		size, err := sizes.bytes(sample, runs[run].samples)
		if err != nil {
			return err
		}
		sample += runs[run].samples
		c := chunk{offset: int64(off), size: size}
		found := false
		for _, m := range mdats {
			if c.offset >= m.data && c.offset <= m.end && c.size <= m.end-c.offset {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("chunk %d lies outside media data", i+1)
		}
		t.chunks = append(t.chunks, c)
	}
	if sample != sizes.count {
		return fmt.Errorf("chunk sample total %d differs from sample size table %d", sample, sizes.count)
	}
	return nil
}

func (t *track) prepareOffsets(wide bool) {
	b := t.stbl.child("stco")
	if b == nil {
		b = t.stbl.child("co64")
	}
	b.name = "stco"
	width := 4
	if wide {
		b.name = "co64"
		width = 8
	}
	b.data = make([]byte, 8+width*len(t.chunks))
	be.PutUint32(b.data[4:], uint32(len(t.chunks)))
}

func (t *track) writeOffsets() {
	b := t.stbl.child("stco")
	if b != nil {
		for i, c := range t.chunks {
			be.PutUint32(b.data[8+i*4:], uint32(c.output))
		}
		return
	}
	b = t.stbl.child("co64")
	for i, c := range t.chunks {
		be.PutUint64(b.data[8+i*8:], uint64(c.output))
	}
}
