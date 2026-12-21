package mp4

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/deranjer/media-tidy/media"
)

type movie struct {
	file   *media.File
	root   *box
	tracks []*track
	media  []extent
	prefix []extent
	size   int64
}

type track struct {
	info                                          media.Track
	atom, header, mdia, mdhd, handler, stbl, stsd *box
	entries                                       []*box
	chunks                                        []chunk
	samples                                       uint32
}

func unsupported(reason string) error {
	return fmt.Errorf("MP4/QuickTime: %s: %w", reason, media.ErrUnsupported)
}

func readMovie(f *os.File, readSamples bool) (*movie, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	m := &movie{file: &media.File{Path: f.Name(), Container: "mp4"}, size: st.Size()}
	for at := int64(0); at < st.Size(); {
		e, err := readExtent(f, at, st.Size())
		if err != nil {
			return nil, err
		}
		at = e.end
		switch e.name {
		case "moov":
			if m.root != nil || e.end-e.data > maxMovieSize {
				return nil, unsupported("multiple or oversized movie headers")
			}
			data := make([]byte, e.end-e.data)
			if _, err := f.ReadAt(data, e.data); err != nil {
				return nil, err
			}
			m.root = &box{name: "moov", data: data}
		case "mdat":
			m.media = append(m.media, e)
		case "ftyp":
			m.prefix = append(m.prefix, e)
			var brand [4]byte
			if e.end-e.data >= 4 {
				if _, err := f.ReadAt(brand[:], e.data); err != nil {
					return nil, err
				}
				if string(brand[:]) == "qt  " {
					m.file.Container = "mov"
				}
			}
		case "free", "skip", "wide": // padding can be discarded
		case "moof", "mfra", "sidx", "styp":
			return nil, unsupported("fragmented movies")
		default:
			return nil, unsupported("unrecognised top-level box " + e.name)
		}
	}
	if m.root == nil || len(m.media) == 0 {
		return nil, fmt.Errorf("not a self-contained MP4/QuickTime movie")
	}
	if len(m.prefix) == 0 && strings.EqualFold(filepath.Ext(f.Name()), ".mov") {
		m.file.Container = "mov"
	}
	if err := m.root.expand(); err != nil {
		return nil, err
	}
	if m.root.child("mvex") != nil || m.root.child("cmov") != nil {
		return nil, unsupported("fragmented or compressed movie header")
	}
	if b := m.root.child("mvhd"); b != nil {
		scale, duration, err := mediaTime(b.data)
		if err != nil {
			return nil, err
		}
		if scale != 0 {
			m.file.Duration = float64(duration) / float64(scale)
		}
	}
	// QuickTime chapter tracks are text tracks referenced by another track.
	chapters := map[uint64]bool{}
	for _, atom := range m.root.children {
		if atom.name != "trak" {
			continue
		}
		if err := atom.expand(); err != nil {
			return nil, err
		}
		if ref := atom.child("tref"); ref != nil {
			if err := ref.expand(); err != nil {
				return nil, err
			}
			if ch := ref.child("chap"); ch != nil {
				if len(ch.data)%4 != 0 {
					return nil, fmt.Errorf("invalid chapter track reference")
				}
				for i := 0; i < len(ch.data); i += 4 {
					chapters[uint64(be.Uint32(ch.data[i:]))] = true
				}
			}
		}
	}
	counts := map[media.TrackType]int{}
	seen := map[uint64]bool{}
	remainingChunks := maxChunks
	for _, atom := range m.root.children {
		if atom.name != "trak" {
			continue
		}
		t, err := readTrack(atom, m.file.Container == "mov", chapters)
		if err != nil {
			return nil, err
		}
		if seen[t.info.Number] {
			return nil, fmt.Errorf("duplicate track ID %d", t.info.Number)
		}
		seen[t.info.Number] = true
		t.info.TypeIndex = counts[t.info.Type]
		counts[t.info.Type]++
		if readSamples {
			if err := t.readChunks(m.media, remainingChunks); err != nil {
				return nil, fmt.Errorf("track %d: %w", t.info.Number, err)
			}
			remainingChunks -= len(t.chunks)
		}
		m.tracks = append(m.tracks, t)
		m.file.Tracks = append(m.file.Tracks, t.info)
	}
	if len(m.tracks) == 0 {
		return nil, fmt.Errorf("movie has no tracks")
	}
	return m, nil
}

func mediaTime(data []byte) (uint32, uint64, error) {
	if len(data) >= 20 && data[0] == 0 {
		return be.Uint32(data[12:]), uint64(be.Uint32(data[16:])), nil
	}
	if len(data) >= 32 && data[0] == 1 {
		return be.Uint32(data[20:]), be.Uint64(data[24:]), nil
	}
	return 0, 0, fmt.Errorf("invalid movie/media header")
}

func readTrack(atom *box, quicktime bool, chapters map[uint64]bool) (*track, error) {
	t := &track{atom: atom}
	var err error
	if t.header, err = atom.require("tkhd"); err != nil {
		return nil, err
	}
	if t.mdia, err = atom.require("mdia"); err != nil {
		return nil, err
	}
	if err = t.mdia.expand(); err != nil {
		return nil, err
	}
	if t.mdhd, err = t.mdia.require("mdhd"); err != nil {
		return nil, err
	}
	if t.handler, err = t.mdia.require("hdlr"); err != nil {
		return nil, err
	}
	minf, err := t.mdia.require("minf")
	if err != nil {
		return nil, err
	}
	if err = minf.expand(); err != nil {
		return nil, err
	}
	if t.stbl, err = minf.require("stbl"); err != nil {
		return nil, err
	}
	if err = t.stbl.expand(); err != nil {
		return nil, err
	}
	if t.stsd, err = t.stbl.require("stsd"); err != nil {
		return nil, err
	}
	if len(t.stsd.data) < 8 {
		return nil, fmt.Errorf("invalid sample descriptions")
	}
	t.entries, err = parseBoxes(t.stsd.data[8:])
	if err != nil || len(t.entries) == 0 || uint32(len(t.entries)) != be.Uint32(t.stsd.data[4:]) {
		return nil, fmt.Errorf("invalid sample descriptions")
	}
	if err = checkLocalRefs(minf, t.entries); err != nil {
		return nil, err
	}
	if len(t.header.data) < 32 || len(t.handler.data) < 24 {
		return nil, fmt.Errorf("invalid track header")
	}
	idOffset := 12
	if t.header.data[0] == 1 {
		idOffset = 20
	} else if t.header.data[0] != 0 {
		return nil, fmt.Errorf("unknown track header version")
	}
	id := uint64(be.Uint32(t.header.data[idOffset:]))
	if id == 0 {
		return nil, fmt.Errorf("zero track ID")
	}
	t.info.Number, t.info.UID = id, id
	t.info.Enabled = t.header.data[3]&1 != 0
	t.info.Default = t.info.Enabled
	t.info.Type = media.Other
	switch string(t.handler.data[8:12]) {
	case "vide":
		t.info.Type = media.Video
	case "soun":
		t.info.Type = media.Audio
	case "subt", "sbtl", "text", "clcp":
		t.info.Type = media.Subtitle
	}
	if chapters[id] {
		t.info.Type = media.Other
	}
	t.info.TypeName = t.info.Type.String()
	t.info.Name = handlerName(t.handler.data)
	if udta := atom.child("udta"); udta != nil {
		if err := udta.expand(); err != nil {
			return nil, err
		}
		if n := udta.child("name"); n != nil {
			t.info.Name = strings.TrimRight(string(n.data), "\x00")
		}
	}
	langOffset, err := languageOffset(t.mdhd.data)
	if err != nil {
		return nil, err
	}
	t.info.RawLanguage = decodeLanguage(be.Uint16(t.mdhd.data[langOffset:]), quicktime)
	if elng := t.mdia.child("elng"); elng != nil && len(elng.data) > 4 {
		if lang := strings.TrimRight(string(elng.data[4:]), "\x00"); lang != "" {
			t.info.RawLanguage = lang
		}
	}
	t.info.Language = media.NormalizeLanguage(t.info.RawLanguage)
	t.info.Untagged = t.info.Language == "und"
	t.info.Codec = t.entries[0].name
	for _, entry := range t.entries {
		if entry.name == "encv" || entry.name == "enca" || entry.name == "enct" || entry.name == "drms" || entry.name == "drmi" {
			return nil, unsupported("encrypted tracks")
		}
	}
	if t.info.Type == media.Audio && len(t.entries[0].data) >= 20 {
		t.info.Channels = int(be.Uint16(t.entries[0].data[16:]))
	}
	if t.info.Type == media.Subtitle {
		t.info.Forced = true
		for _, entry := range t.entries {
			if entry.name != "tx3g" || len(entry.data) < 12 {
				t.info.ForcedReadOnly = true
				t.info.Forced = false
			} else if be.Uint32(entry.data[8:])&0x80000000 == 0 {
				t.info.Forced = false
			}
		}
	}
	return t, nil
}

func handlerName(data []byte) string {
	n := data[24:]
	if len(n) > 0 && (string(data[4:8]) == "mhlr" || int(n[0]) == len(n)-1) && int(n[0]) < len(n) {
		return string(n[1 : 1+int(n[0])])
	}
	return strings.TrimRight(string(n), "\x00")
}

func languageOffset(data []byte) (int, error) {
	if len(data) >= 24 && data[0] == 0 {
		return 20, nil
	}
	if len(data) >= 36 && data[0] == 1 {
		return 32, nil
	}
	return 0, fmt.Errorf("invalid media language header")
}

// QuickTime's legacy language numbering predates packed ISO 639 codes.
var legacyLanguages = map[uint16]string{
	0: "eng", 1: "fre", 2: "ger", 3: "ita", 4: "dut", 5: "swe", 6: "spa", 7: "dan", 8: "por", 9: "nor",
	10: "heb", 11: "jpn", 12: "ara", 13: "fin", 14: "gre", 15: "ice", 16: "mlt", 17: "tur", 18: "hrv", 19: "chi",
	20: "urd", 21: "hin", 22: "tha", 23: "kor", 24: "lit", 25: "pol", 26: "hun", 27: "est", 28: "lav", 29: "smi",
	30: "fao", 31: "per", 32: "rus", 33: "chi", 34: "dut", 35: "gle", 36: "alb", 37: "rum", 38: "cze", 39: "slo",
	40: "slv", 41: "yid", 42: "srp", 43: "mac", 44: "bul", 45: "ukr", 46: "bel", 47: "uzb", 48: "kaz", 49: "aze",
	50: "aze", 51: "arm", 52: "geo", 53: "rum", 54: "kir", 55: "tgk", 56: "tuk", 57: "mon", 58: "mon", 59: "pus",
	60: "kur", 61: "kas", 62: "snd", 63: "tib", 64: "nep", 65: "san", 66: "mar", 67: "ben", 68: "asm", 69: "guj",
	70: "pan", 71: "ori", 72: "mal", 73: "kan", 74: "tam", 75: "tel", 76: "sin", 77: "bur", 78: "khm", 79: "lao",
	80: "vie", 81: "ind", 82: "tgl", 83: "may", 84: "may", 85: "amh", 86: "tir", 87: "orm", 88: "som", 89: "swa",
	90: "kin", 91: "run", 92: "nya", 93: "mlg", 94: "epo", 128: "wel", 129: "baq", 130: "cat", 131: "lat",
	132: "que", 133: "grn", 134: "aym", 135: "tat", 136: "uig", 137: "dzo", 138: "jav", 140: "glg",
}

func decodeLanguage(n uint16, quicktime bool) string {
	if n < 0x400 {
		if quicktime || n != 0 {
			if lang := legacyLanguages[n]; lang != "" {
				return lang
			}
		}
		return "und"
	}
	s := string([]byte{byte(n>>10&31) + 96, byte(n>>5&31) + 96, byte(n&31) + 96})
	if n&0x8000 != 0 || !media.ValidLanguage(s) {
		return "und"
	}
	return s
}

func encodeLanguage(s string) uint16 {
	s = terminologyLanguage(s)
	return uint16(s[0]-96)<<10 | uint16(s[1]-96)<<5 | uint16(s[2]-96)
}

// ISO Base Media stores terminology-form three-letter language codes. The
// rest of Media Tidy also accepts the equivalent bibliographic forms.
func terminologyLanguage(s string) string {
	if lang := map[string]string{
		"alb": "sqi", "arm": "hye", "baq": "eus", "bur": "mya", "chi": "zho", "cze": "ces", "dut": "nld", "fre": "fra", "geo": "kat", "ger": "deu", "gre": "ell", "ice": "isl", "mac": "mkd", "mao": "mri", "may": "msa", "per": "fas", "rum": "ron", "slo": "slk", "tib": "bod", "wel": "cym",
	}[s]; lang != "" {
		return lang
	}
	return s
}

func checkLocalRefs(minf *box, entries []*box) error {
	dinf, err := minf.require("dinf")
	if err != nil {
		return err
	}
	if err = dinf.expand(); err != nil {
		return err
	}
	dref, err := dinf.require("dref")
	if err != nil || len(dref.data) < 8 {
		return fmt.Errorf("invalid data references")
	}
	refs, err := parseBoxes(dref.data[8:])
	if err != nil || uint32(len(refs)) != be.Uint32(dref.data[4:]) {
		return fmt.Errorf("invalid data references")
	}
	for _, entry := range entries {
		if len(entry.data) < 8 {
			return fmt.Errorf("invalid sample description")
		}
		i := int(be.Uint16(entry.data[6:])) - 1
		if i < 0 || i >= len(refs) || len(refs[i].data) < 4 || refs[i].data[3]&1 == 0 {
			return unsupported("external sample data")
		}
	}
	return nil
}

func Probe(path string) (*media.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m, err := readMovie(f, false)
	if err != nil {
		return nil, err
	}
	return m.file, nil
}

func copyExtent(w io.Writer, r io.ReaderAt, start, size int64) error {
	n, err := io.Copy(w, io.NewSectionReader(r, start, size))
	if err == nil && n != size {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (t *track) setName(name string) {
	old := t.handler.data
	data := bytes.Clone(old[:24])
	if string(old[4:8]) == "mhlr" || (len(old) > 24 && int(old[24]) == len(old)-25) {
		data = append(data, byte(len(name)))
		data = append(data, name...)
	} else {
		data = append(data, name...)
		data = append(data, 0)
	}
	t.handler.data = data
	if udta := t.atom.child("udta"); udta != nil {
		if n := udta.child("name"); n != nil {
			n.data = []byte(name)
		}
	}
}
