package mkv

import (
	"fmt"
	"io"
	"os"

	"github.com/deranjer/media-tidy/ebml"
	"github.com/deranjer/media-tidy/media"
)

// Probe reads the tracks of a Matroska file.
func Probe(path string) (*media.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	r := ebml.NewBufReaderAt(f, 64<<10)
	l, err := scan(f, st.Size(), true)
	if err != nil {
		return nil, err
	}
	out := &media.File{Path: path, Container: "matroska"}
	if h, ok := l.first(idInfo); ok {
		data, err := readData(r, h)
		if err != nil {
			return nil, err
		}
		out.Duration, err = parseDuration(data)
		if err != nil {
			return nil, err
		}
	}
	entries, err := trackEntries(r, l)
	if err != nil {
		return nil, err
	}
	counts := map[media.TrackType]int{}
	for _, e := range entries {
		t, err := parseTrack(e.Data)
		if err != nil {
			return nil, err
		}
		t.TypeIndex = counts[t.Type]
		counts[t.Type]++
		out.Tracks = append(out.Tracks, t)
	}
	if h, ok := l.first(idChapters); ok {
		// Odd chapters are no reason to refuse the file: they are copied as is.
		if data, err := readData(r, h); err == nil {
			out.Chapters, _ = chapterList(data)
		}
	}
	return out, nil
}

func parseDuration(info []byte) (float64, error) {
	kids, err := ebml.Children(info)
	if err != nil {
		return 0, fmt.Errorf("segment info: %w", err)
	}
	scale, dur := uint64(1000000), 0.0
	for _, k := range kids {
		switch k.ID {
		case idTimestampSc:
			scale = ebml.Uint(k.Data)
		case idDuration:
			dur = ebml.Float(k.Data)
		}
	}
	return dur * float64(scale) / 1e9, nil
}

func trackEntries(r io.ReaderAt, l *layout) ([]ebml.Elem, error) {
	h, ok := l.first(idTracks)
	if !ok {
		return nil, fmt.Errorf("file has no Tracks element")
	}
	data, err := readData(r, h)
	if err != nil {
		return nil, err
	}
	kids, err := ebml.Children(data)
	if err != nil {
		return nil, fmt.Errorf("tracks: %w", err)
	}
	var out []ebml.Elem
	for _, k := range kids {
		if k.ID == idTrackEntry {
			out = append(out, k)
		}
	}
	return out, nil
}

func parseTrack(entry []byte) (media.Track, error) {
	kids, err := ebml.Children(entry)
	if err != nil {
		return media.Track{}, fmt.Errorf("track entry: %w", err)
	}
	// Spec defaults: enabled, default, not forced, language "eng".
	t := media.Track{Enabled: true, Default: true, RawLanguage: "eng", Untagged: true}
	bcp := ""
	for _, k := range kids {
		switch k.ID {
		case idTrackNumber:
			t.Number = ebml.Uint(k.Data)
		case idTrackUID:
			t.UID = ebml.Uint(k.Data)
		case idTrackType:
			switch ebml.Uint(k.Data) {
			case 1:
				t.Type = media.Video
			case 2:
				t.Type = media.Audio
			case 17:
				t.Type = media.Subtitle
			default:
				t.Type = media.Other
			}
		case idFlagEnabled:
			t.Enabled = ebml.Uint(k.Data) != 0
		case idFlagDefault:
			t.Default = ebml.Uint(k.Data) != 0
		case idFlagForced:
			t.Forced = ebml.Uint(k.Data) != 0
		case idFlagHI:
			t.HearingImpaired = ebml.Uint(k.Data) != 0
		case idFlagVI:
			t.VisualImpaired = ebml.Uint(k.Data) != 0
		case idFlagOrig:
			t.Original = ebml.Uint(k.Data) != 0
		case idFlagComment:
			t.Commentary = ebml.Uint(k.Data) != 0
		case idName:
			t.Name = ebml.String(k.Data)
		case idLanguage:
			t.RawLanguage, t.Untagged = ebml.String(k.Data), false
		case idLangBCP47:
			bcp = ebml.String(k.Data)
		case idCodecID:
			t.Codec = ebml.String(k.Data)
		case idAudio:
			if ak, err := ebml.Children(k.Data); err == nil {
				for _, a := range ak {
					if a.ID == idChannels {
						t.Channels = int(ebml.Uint(a.Data))
					}
				}
			}
		}
	}
	if t.Number == 0 {
		return t, fmt.Errorf("track entry without a track number")
	}
	if bcp != "" {
		t.RawLanguage, t.Untagged = bcp, false
	}
	t.Language = media.NormalizeLanguage(t.RawLanguage)
	t.TypeName = t.Type.String()
	return t, nil
}
