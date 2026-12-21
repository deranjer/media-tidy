// Package ebml reads and writes the EBML primitives Matroska is built on:
// variable-length integers, element headers and simple element values.
package ebml

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

// UnknownSize marks an element whose size field is all ones.
const UnknownSize int64 = -1

var ErrInvalidVint = errors.New("ebml: invalid variable-length integer")

// vintLen returns the encoded length of a vint from its first byte.
func vintLen(b byte) int {
	for i := 0; i < 8; i++ {
		if b&(0x80>>i) != 0 {
			return i + 1
		}
	}
	return 0
}

// ReadVint decodes a size-style vint (marker bit removed).
// unknown reports an all-ones value.
func ReadVint(b []byte) (val uint64, n int, unknown bool, err error) {
	if len(b) == 0 {
		return 0, 0, false, io.ErrUnexpectedEOF
	}
	n = vintLen(b[0])
	if n == 0 {
		return 0, 0, false, ErrInvalidVint
	}
	if len(b) < n {
		return 0, 0, false, io.ErrUnexpectedEOF
	}
	val = uint64(b[0]) & (0xFF >> n)
	for i := 1; i < n; i++ {
		val = val<<8 | uint64(b[i])
	}
	return val, n, val == (uint64(1)<<(7*n))-1, nil
}

// ReadID decodes an element ID (marker bit kept). IDs are 1 to 4 bytes.
func ReadID(b []byte) (id uint32, n int, err error) {
	if len(b) == 0 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	n = vintLen(b[0])
	if n == 0 || n > 4 {
		return 0, 0, ErrInvalidVint
	}
	if len(b) < n {
		return 0, 0, io.ErrUnexpectedEOF
	}
	for i := 0; i < n; i++ {
		id = id<<8 | uint32(b[i])
	}
	return id, n, nil
}

// EncodeID writes an element ID.
func EncodeID(id uint32) []byte {
	switch {
	case id <= 0xFF:
		return []byte{byte(id)}
	case id <= 0xFFFF:
		return []byte{byte(id >> 8), byte(id)}
	case id <= 0xFFFFFF:
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	default:
		return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	}
}

// EncodeVint writes v in the shortest vint that does not read as unknown.
func EncodeVint(v uint64) []byte {
	for n := 1; n <= 8; n++ {
		if v < (uint64(1)<<(7*n))-1 {
			return EncodeVintN(v, n)
		}
	}
	panic("ebml: value too large for vint")
}

// EncodeVintN writes v as a vint of exactly n bytes.
func EncodeVintN(v uint64, n int) []byte {
	b := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		b[i] = byte(v)
		v >>= 8
	}
	b[0] |= 0x80 >> (n - 1)
	return b
}

// Header is one element header as found in a file.
type Header struct {
	ID        uint32
	Size      int64 // UnknownSize when the size field is all ones
	Offset    int64 // position of the first ID byte
	HeaderLen int
}

func (h Header) DataOffset() int64 { return h.Offset + int64(h.HeaderLen) }
func (h Header) End() int64        { return h.DataOffset() + h.Size }

// ReadHeader reads the element header at off.
func ReadHeader(r io.ReaderAt, off int64) (Header, error) {
	var buf [12]byte
	n, err := r.ReadAt(buf[:], off)
	if n == 0 && err != nil {
		return Header{}, err
	}
	id, idn, err := ReadID(buf[:n])
	if err != nil {
		return Header{}, fmt.Errorf("element at %d: %w", off, err)
	}
	size, sn, unknown, err := ReadVint(buf[idn:n])
	if err != nil {
		return Header{}, fmt.Errorf("element size at %d: %w", off, err)
	}
	h := Header{ID: id, Size: int64(size), Offset: off, HeaderLen: idn + sn}
	if unknown {
		h.Size = UnknownSize
	}
	return h, nil
}

// Elem is a child element parsed from an in-memory master element.
type Elem struct {
	ID   uint32
	Data []byte
	Raw  []byte // header and data, as in the source
}

// Children splits the payload of a master element into its children.
func Children(b []byte) ([]Elem, error) {
	var out []Elem
	for len(b) > 0 {
		id, idn, err := ReadID(b)
		if err != nil {
			return nil, err
		}
		size, sn, unknown, err := ReadVint(b[idn:])
		if err != nil {
			return nil, err
		}
		if unknown {
			return nil, errors.New("ebml: unknown-size child inside a sized master")
		}
		start := idn + sn
		if uint64(len(b)-start) < size {
			return nil, io.ErrUnexpectedEOF
		}
		end := start + int(size)
		out = append(out, Elem{ID: id, Data: b[start:end], Raw: b[:end]})
		b = b[end:]
	}
	return out, nil
}

// Uint decodes an unsigned integer element value.
func Uint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v
}

// Float decodes a float element value.
func Float(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}

// String decodes a string element value, dropping trailing zero padding.
func String(b []byte) string {
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	return string(b)
}

// Element builds a whole element from an ID and payload.
func Element(id uint32, data []byte) []byte {
	out := EncodeID(id)
	out = append(out, EncodeVint(uint64(len(data)))...)
	return append(out, data...)
}

// UintElement builds an unsigned integer element in the fewest bytes.
func UintElement(id uint32, v uint64) []byte {
	n := 1
	for x := v >> 8; x > 0; x >>= 8 {
		n++
	}
	b := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		b[i] = byte(v)
		v >>= 8
	}
	return Element(id, b)
}
