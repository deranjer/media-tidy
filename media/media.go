// Package media holds the container-neutral model: the tracks of a file and
// a Plan saying which tracks the output keeps, in what order, with which flags.
package media

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type TrackType int

const (
	Video TrackType = iota
	Audio
	Subtitle
	Other
)

func (t TrackType) String() string {
	switch t {
	case Video:
		return "video"
	case Audio:
		return "audio"
	case Subtitle:
		return "subtitle"
	}
	return "other"
}

// Letter is the selector prefix used by the CLI and ffmpeg (v, a, s, o).
func (t TrackType) Letter() string { return t.String()[:1] }

// Track is one track of a media file.
type Track struct {
	Number          uint64    `json:"number"` // container track number
	UID             uint64    `json:"uid"`
	Type            TrackType `json:"-"`
	TypeName        string    `json:"type"`
	TypeIndex       int       `json:"type_index"` // position among tracks of its type, from 0 (ffmpeg's 0:a:N)
	Codec           string    `json:"codec"`
	Language        string    `json:"language"`           // normalised: two-letter where known, "und" when unknown
	RawLanguage     string    `json:"raw_language"`       // as written in the file
	Untagged        bool      `json:"untagged,omitempty"` // the file names no language, so Matroska's default (eng) holds
	Name            string    `json:"name,omitempty"`
	Default         bool      `json:"default"`
	Forced          bool      `json:"forced"`
	ForcedReadOnly  bool      `json:"forced_read_only,omitempty"` // the container has no editable whole-track forced flag
	Enabled         bool      `json:"enabled"`
	HearingImpaired bool      `json:"hearing_impaired,omitempty"`
	VisualImpaired  bool      `json:"visual_impaired,omitempty"`
	Commentary      bool      `json:"commentary,omitempty"`
	Original        bool      `json:"original,omitempty"`
	Channels        int       `json:"channels,omitempty"`
}

// Selector names a track as v0, a1, s2 ...
func (t Track) Selector() string { return fmt.Sprintf("%s%d", t.Type.Letter(), t.TypeIndex) }

// File is a probed media file.
type File struct {
	Path      string    `json:"path"`
	Container string    `json:"container"`
	Duration  float64   `json:"duration_seconds"`
	Tracks    []Track   `json:"tracks"`
	Chapters  []Chapter `json:"chapters,omitempty"`
}

func (f *File) Track(number uint64) (Track, bool) {
	for _, t := range f.Tracks {
		if t.Number == number {
			return t, true
		}
	}
	return Track{}, false
}

// Conversion asks for a track to be re-encoded. No backend supports it yet;
// it exists so a later ffmpeg backend can be added without changing plans.
type Conversion struct {
	Codec   string `json:"codec"`
	Bitrate int    `json:"bitrate,omitempty"`
}

// PlannedTrack is one track of the output.
type PlannedTrack struct {
	Number  uint64 `json:"number"` // source track number
	Default bool   `json:"default"`
	Forced  bool   `json:"forced"`
	// Language, when set, is the three-letter ISO 639-2 code to write in the
	// file. Empty keeps the language as it is.
	Language string      `json:"language,omitempty"`
	Convert  *Conversion `json:"convert,omitempty"`
	// Name, when set, is the name to write; "" removes it. nil keeps it.
	Name *string `json:"name,omitempty"`
}

// Plan lists the output tracks in output order. Tracks left out are dropped.
type Plan struct {
	Tracks []PlannedTrack `json:"tracks"`
	// TidyChapters gives numbered chapter names in other languages English ones.
	TidyChapters bool `json:"tidy_chapters,omitempty"`
}

// Validate checks the plan against the source file.
func (p Plan) Validate(f *File) error {
	if len(p.Tracks) == 0 {
		return errors.New("plan keeps no tracks")
	}
	seen := map[uint64]bool{}
	for _, pt := range p.Tracks {
		if _, ok := f.Track(pt.Number); !ok {
			return fmt.Errorf("plan names track %d, which the file does not have", pt.Number)
		}
		if seen[pt.Number] {
			return fmt.Errorf("plan names track %d twice", pt.Number)
		}
		seen[pt.Number] = true
		if pt.Name != nil && !ValidName(*pt.Name) {
			return fmt.Errorf("track %d: that name is too long or has odd characters", pt.Number)
		}
		if pt.Language != "" && !ValidLanguage(pt.Language) {
			return fmt.Errorf("track %d: %q is not a three-letter language code", pt.Number, pt.Language)
		}
	}
	return nil
}

// IsNoop reports whether applying the plan would leave the file as it is.
func (p Plan) IsNoop(f *File) bool {
	if len(p.Tracks) != len(f.Tracks) || p.TidyChapters && f.ForeignChapter() != "" {
		return false
	}
	for i, pt := range p.Tracks {
		t := f.Tracks[i]
		if pt.Number != t.Number || pt.Default != t.Default || pt.Forced != t.Forced || pt.Convert != nil || pt.Name != nil && *pt.Name != t.Name ||
			(pt.Language != "" && (t.Untagged || !strings.EqualFold(pt.Language, t.RawLanguage))) {
			return false
		}
	}
	return true
}

// Result describes a finished apply.
type Result struct {
	BytesIn  int64 `json:"bytes_in"`
	BytesOut int64 `json:"bytes_out"`
	// Blocks counts written frames per source track number, for verification.
	Blocks map[uint64]int64 `json:"blocks"`
}

// Backend applies plans for one container format.
type Backend interface {
	Probe(path string) (*File, error)
	// Apply writes a new file at out. It never changes in.
	Apply(ctx context.Context, in, out string, plan Plan) (*Result, error)
	// Verify checks that out holds what plan asked for.
	Verify(src *File, out string, plan Plan, res *Result) error
}

var ErrUnsupported = errors.New("not supported by this backend")
