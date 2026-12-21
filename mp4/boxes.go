// Package mp4 rewrites self-contained, non-fragmented MP4 and QuickTime files.
// Sample data is copied directly, without decoding or encoding it.
package mp4

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
)

var be = binary.BigEndian

const maxMovieSize = 64 << 20

type extent struct {
	name             string
	start, data, end int64
}

// readExtent understands ordinary, extended-size, and end-of-file boxes.
func readExtent(r io.ReaderAt, at, limit int64) (extent, error) {
	var buf [16]byte
	if limit-at < 8 {
		return extent{}, fmt.Errorf("incomplete box at %d", at)
	}
	if _, err := r.ReadAt(buf[:8], at); err != nil {
		return extent{}, err
	}
	e := extent{name: string(buf[4:8]), start: at, data: at + 8}
	size := uint64(be.Uint32(buf[:4]))
	switch size {
	case 0:
		size = uint64(limit - at)
	case 1:
		if limit-at < 16 {
			return extent{}, fmt.Errorf("incomplete large box at %d", at)
		}
		if _, err := r.ReadAt(buf[8:16], at+8); err != nil {
			return extent{}, err
		}
		size, e.data = be.Uint64(buf[8:]), at+16
	}
	if size < uint64(e.data-at) || size > uint64(limit-at) {
		return extent{}, fmt.Errorf("invalid %s box size at %d", e.name, at)
	}
	e.end = at + int64(size)
	return e, nil
}

type box struct {
	name     string
	data     []byte
	children []*box
}

func parseBoxes(data []byte) ([]*box, error) {
	var boxes []*box
	for len(data) > 0 {
		// QuickTime sometimes terminates a user-data atom with four zero bytes.
		if len(data) == 4 && be.Uint32(data) == 0 {
			break
		}
		if len(data) < 8 {
			return nil, fmt.Errorf("incomplete movie box")
		}
		size, header := uint64(be.Uint32(data)), uint64(8)
		if size == 1 {
			if len(data) < 16 {
				return nil, fmt.Errorf("incomplete large movie box")
			}
			size, header = be.Uint64(data[8:]), 16
		} else if size == 0 {
			size = uint64(len(data))
		}
		if size < header || size > uint64(len(data)) {
			return nil, fmt.Errorf("invalid %s box size", data[4:8])
		}
		b := &box{name: string(data[4:8]), data: data[header:size]}
		boxes = append(boxes, b)
		data = data[size:]
	}
	return boxes, nil
}

func (b *box) expand() error {
	if b.children != nil {
		return nil
	}
	x, err := parseBoxes(b.data)
	if err != nil {
		return fmt.Errorf("%s: %w", b.name, err)
	}
	if x == nil {
		x = []*box{}
	}
	b.children = x
	return nil
}

func (b *box) child(name string) *box {
	for _, c := range b.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

func (b *box) require(name string) (*box, error) {
	x := b.child(name)
	if x == nil {
		return nil, fmt.Errorf("%s has no %s box", b.name, name)
	}
	return x, nil
}

func (b *box) remove(name string) {
	for i := 0; i < len(b.children); {
		if b.children[i].name == name {
			b.children = append(b.children[:i], b.children[i+1:]...)
		} else {
			i++
		}
	}
}

func (b *box) size() int {
	if b.children == nil {
		return 8 + len(b.data)
	}
	n := 8
	for _, child := range b.children {
		n += child.size()
	}
	return n
}

func (b *box) appendTo(dst []byte) []byte {
	dst = be.AppendUint32(dst, uint32(b.size()))
	dst = append(dst, b.name...)
	if b.children == nil {
		return append(dst, b.data...)
	}
	for _, c := range b.children {
		dst = c.appendTo(dst)
	}
	return dst
}

func (b *box) bytes() []byte { return b.appendTo(make([]byte, 0, b.size())) }

func dataHeader(size int64) []byte {
	if size <= math.MaxUint32-8 {
		return append(be.AppendUint32(nil, uint32(size+8)), "mdat"...)
	}
	h := append(be.AppendUint32(nil, 1), "mdat"...)
	return be.AppendUint64(h, uint64(size)+16)
}
