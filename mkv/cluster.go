package mkv

import (
	"encoding/binary"
	"fmt"

	"github.com/deranjer/media-tidy/ebml"
)

// blockTrack reads the track number at the start of a Block or SimpleBlock
// payload, plus its relative timestamp and flags byte.
func (rm *remuxer) blockTrack(dataOff, size int64) (track uint64, vlen int, rel int16, flags byte, err error) {
	var b [11]byte
	n := int64(len(b))
	if size < n {
		n = size
	}
	if _, err = rm.h.ReadAt(b[:n], dataOff); err != nil {
		return
	}
	track, vlen, _, err = ebml.ReadVint(b[:n])
	if err != nil {
		return
	}
	if int64(vlen+3) > size {
		err = fmt.Errorf("block at %d is too short", dataOff)
		return
	}
	rel = int16(binary.BigEndian.Uint16(b[vlen:]))
	flags = b[vlen+2]
	return
}

// rewriteBlock returns the pieces of a block element with its track number
// changed to newTrack.
func rewriteBlock(id uint32, h ebml.Header, vlen int, newTrack uint64) []piece {
	tv := ebml.EncodeVint(newTrack)
	size := h.Size - int64(vlen) + int64(len(tv))
	head := append(ebml.EncodeID(id), ebml.EncodeVint(uint64(size))...)
	head = append(head, tv...)
	return []piece{{lit: head}, {off: h.DataOffset() + int64(vlen), n: h.Size - int64(vlen)}}
}

func (rm *remuxer) cluster(c ebml.Header) error {
	var (
		ps       []piece
		clusterT uint64
		cueTime  int64
		haveCue  bool
	)
	// The headers are read first and the frames after, so the whole cluster
	// has to fit in the window or it would be read twice.
	rm.h = rm.r
	if size := c.End() - c.Offset; size > rm.r.Size() {
		rm.h = ebml.NewBufReaderAt(rm.src, headerWindow)
	} else if _, err := rm.r.Slice(c.Offset, size); err != nil {
		return fmt.Errorf("cluster at %d: %w", c.Offset, err)
	}
	for off := c.DataOffset(); off < c.End(); {
		h, err := ebml.ReadHeader(rm.h, off)
		if err != nil {
			return fmt.Errorf("cluster at %d: %w", c.Offset, err)
		}
		if h.Size == ebml.UnknownSize || h.End() > c.End() {
			return fmt.Errorf("bad element %X in cluster at %d", h.ID, c.Offset)
		}
		off = h.End()
		switch h.ID {
		case idTimestamp:
			if h.Size > 8 { // a damaged size must not be asked of memory
				return fmt.Errorf("bad timestamp in cluster at %d", c.Offset)
			}
			b := make([]byte, h.Size)
			if _, err := rm.h.ReadAt(b, h.DataOffset()); err != nil {
				return err
			}
			clusterT = ebml.Uint(b)
			ps = append(ps, piece{off: h.Offset, n: h.End() - h.Offset})
		case idPosition, idPrevSize, idCRC32, idVoid, idSilent:
			// Stale after a rewrite (or names old track numbers); drop.
		case idSimpleBlock:
			track, vlen, rel, flags, err := rm.blockTrack(h.DataOffset(), h.Size)
			if err != nil {
				return err
			}
			nt, keep := rm.newNum[track]
			if !keep {
				continue
			}
			rm.blocks[track]++
			if nt == rm.cueOn && flags&0x80 != 0 && !haveCue {
				cueTime, haveCue = int64(clusterT)+int64(rel), true
			}
			ps = append(ps, rewriteBlock(idSimpleBlock, h, vlen, nt)...)
		case idBlockGroup:
			gp, track, rel, key, err := rm.blockGroup(h)
			if err != nil {
				return err
			}
			if gp == nil {
				continue
			}
			rm.blocks[track]++
			if rm.newNum[track] == rm.cueOn && key && !haveCue {
				cueTime, haveCue = int64(clusterT)+int64(rel), true
			}
			ps = append(ps, gp...)
		case idEncBlock:
			return fmt.Errorf("cluster at %d has encrypted blocks: %w", c.Offset, errEncrypted)
		default:
			ps = append(ps, piece{off: h.Offset, n: h.End() - h.Offset})
		}
	}
	if haveCue {
		if cueTime < 0 {
			cueTime = 0
		}
		rm.cues = append(rm.cues, cuePoint{time: uint64(cueTime), track: rm.cueOn, clusterPos: uint64(rm.w.n - rm.segData)})
	}
	head := append(ebml.EncodeID(idCluster), ebml.EncodeVintN(uint64(piecesSize(ps)), 8)...)
	if _, err := rm.w.Write(head); err != nil {
		return err
	}
	return rm.writePieces(ps)
}

// blockGroup rewrites a BlockGroup, or returns nil pieces when its track is dropped.
func (rm *remuxer) blockGroup(g ebml.Header) (ps []piece, track uint64, rel int16, key bool, err error) {
	key = true
	var inner []piece
	found := false
	for off := g.DataOffset(); off < g.End(); {
		h, err := ebml.ReadHeader(rm.h, off)
		if err != nil {
			return nil, 0, 0, false, err
		}
		if h.Size == ebml.UnknownSize || h.End() > g.End() {
			return nil, 0, 0, false, fmt.Errorf("bad element in block group at %d", g.Offset)
		}
		off = h.End()
		switch h.ID {
		case idBlock:
			t, vlen, r, _, err := rm.blockTrack(h.DataOffset(), h.Size)
			if err != nil {
				return nil, 0, 0, false, err
			}
			nt, keep := rm.newNum[t]
			if !keep {
				return nil, t, 0, false, nil
			}
			track, rel, found = t, r, true
			inner = append(inner, rewriteBlock(idBlock, h, vlen, nt)...)
		case idRefBlock:
			key = false
			inner = append(inner, piece{off: h.Offset, n: h.End() - h.Offset})
		case idVoid, idCRC32:
		default:
			inner = append(inner, piece{off: h.Offset, n: h.End() - h.Offset})
		}
	}
	if !found {
		return nil, 0, 0, false, fmt.Errorf("block group at %d has no block", g.Offset)
	}
	head := append(ebml.EncodeID(idBlockGroup), ebml.EncodeVint(uint64(piecesSize(inner)))...)
	return append([]piece{{lit: head}}, inner...), track, rel, key, nil
}

func (rm *remuxer) buildCues() []byte {
	var out []byte
	for _, c := range rm.cues {
		pos := append(ebml.UintElement(idCueTrack, c.track), ebml.UintElement(idCueClusPos, c.clusterPos)...)
		pt := append(ebml.UintElement(idCueTime, c.time), ebml.Element(idCueTrackPos, pos)...)
		out = append(out, ebml.Element(idCuePoint, pt)...)
	}
	return ebml.Element(idCues, out)
}

var errEncrypted = fmt.Errorf("encrypted Matroska is not supported")
