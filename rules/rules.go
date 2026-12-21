// Package rules turns a file's tracks plus the owner's preferences into a Plan.
package rules

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/deranjer/media-tidy/media"
)

// Rules are the owner's preferences. Video and other tracks are always kept.
type Rules struct {
	Audio     TrackRules `json:"audio"`
	Subtitles TrackRules `json:"subtitles"`
	// TidyNames gives audio and subtitle tracks named in another language a
	// clean English name; TidyChapters does so for numbered chapters.
	TidyNames    bool `json:"tidy_names"`
	TidyChapters bool `json:"tidy_chapters"`
}

// TrackRules apply to one kind of track (audio or subtitles).
type TrackRules struct {
	// Keep lists the languages to keep. Empty keeps every language.
	Keep []string `json:"keep"`
	// Order lists languages in the order they should appear. Defaults to Keep.
	// Languages not listed follow, in their original order.
	Order []string `json:"order"`
	// KeepUnknown keeps tracks with no language (und) even when Keep is set.
	KeepUnknown bool `json:"keep_unknown"`
	// DropCommentary drops tracks flagged or named as commentary.
	DropCommentary bool `json:"drop_commentary"`
	// DropHearingImpaired drops SDH / hearing-impaired tracks.
	DropHearingImpaired bool `json:"drop_hearing_impaired"`
	// DropForced drops forced tracks; otherwise they follow the language rules.
	DropForced bool `json:"drop_forced"`
	// Default picks the default track: "keep" (leave flags as they are),
	// "first" (first kept track), "none", "forced" (first forced track, for
	// subtitles), or a language code (first track in it, else none changes).
	Default string `json:"default"`
}

// Default rules: keep everything, change nothing.
func Default() Rules {
	return Rules{Audio: TrackRules{Default: "keep"}, Subtitles: TrackRules{Default: "keep"}}
}

// Load reads rules from a JSON file.
func Load(path string) (Rules, error) {
	r := Default()
	b, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

func isCommentary(t media.Track) bool {
	return t.Commentary || strings.Contains(strings.ToLower(t.Name), "commentary")
}

func isSDH(t media.Track) bool {
	n := strings.ToLower(t.Name)
	return t.HearingImpaired || strings.Contains(n, "sdh") || strings.Contains(n, "hearing")
}

func contains(list []string, lang string) bool {
	for _, l := range list {
		if media.SameLanguage(l, lang) {
			return true
		}
	}
	return false
}

// pick filters and orders the tracks of one type and sets their flags.
func (tr TrackRules) pick(tracks []media.Track, audio bool) []media.PlannedTrack {
	var kept []media.Track
	for _, t := range tracks {
		switch {
		case tr.DropCommentary && isCommentary(t):
		case tr.DropHearingImpaired && isSDH(t):
		case tr.DropForced && t.Forced:
		case len(tr.Keep) > 0 && !contains(tr.Keep, t.Language) && !(tr.KeepUnknown && t.Language == "und"):
		default:
			kept = append(kept, t)
		}
	}
	// Never leave a file silent: with no audio left, keep it all.
	if audio && len(kept) == 0 {
		kept = append(kept, tracks...)
	}
	order := tr.Order
	if len(order) == 0 {
		order = tr.Keep
	}
	rank := func(t media.Track) int {
		for i, l := range order {
			if media.SameLanguage(l, t.Language) {
				return i
			}
		}
		return len(order)
	}
	sort.SliceStable(kept, func(i, j int) bool { return rank(kept[i]) < rank(kept[j]) })

	out := make([]media.PlannedTrack, len(kept))
	for i, t := range kept {
		out[i] = media.PlannedTrack{Number: t.Number, Default: t.Default, Forced: t.Forced}
	}
	def := -1
	switch d := strings.ToLower(tr.Default); d {
	case "", "keep":
		return out
	case "none":
	case "first":
		if len(out) > 0 {
			def = 0
		}
	case "forced":
		for i, t := range kept {
			if t.Forced {
				def = i
				break
			}
		}
	default:
		for i, t := range kept {
			if media.SameLanguage(d, t.Language) && !t.Forced {
				def = i
				break
			}
		}
		if def < 0 {
			return out // language not present: leave flags alone
		}
	}
	for i := range out {
		out[i].Default = i == def
	}
	return out
}

// Build makes a plan: video first, then audio, subtitles and other tracks.
func Build(f *media.File, r Rules) media.Plan {
	by := map[media.TrackType][]media.Track{}
	for _, t := range f.Tracks {
		by[t.Type] = append(by[t.Type], t)
	}
	var p media.Plan
	for _, t := range by[media.Video] {
		p.Tracks = append(p.Tracks, media.PlannedTrack{Number: t.Number, Default: t.Default, Forced: t.Forced})
	}
	p.Tracks = append(p.Tracks, r.Audio.pick(by[media.Audio], true)...)
	p.Tracks = append(p.Tracks, r.Subtitles.pick(by[media.Subtitle], false)...)
	for _, t := range by[media.Other] {
		p.Tracks = append(p.Tracks, media.PlannedTrack{Number: t.Number, Default: t.Default, Forced: t.Forced})
	}
	if r.TidyNames {
		for i, pt := range p.Tracks {
			t, _ := f.Track(pt.Number)
			if t.Untagged {
				continue // its language is only a guess
			}
			if n, ok := media.TidyName(t, t.Language, true); ok && n != t.Name {
				p.Tracks[i].Name = &n
			}
		}
	}
	p.TidyChapters = r.TidyChapters && f.ForeignChapter() != ""
	return p
}
