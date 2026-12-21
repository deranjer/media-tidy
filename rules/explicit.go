package rules

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/deranjer/media-tidy/media"
)

var specItem = regexp.MustCompile(`^([as])(\d{1,3})([dft]*)(?::([a-z]{3}))?(?:~([A-Za-z0-9_-]{0,400}))?$`)

// Explicit builds a plan from the page's compact form, such as "a1d.a0.s2f":
// the audio and subtitle tracks to keep, in order, by type and index, each
// with d (default) and f (forced), then an optional new language, as in
// "a1d:eng", and t (a tidy name, see
// media.TidyName), or an optional new name after ~, in URL-safe base64 ("a1d~" takes
// the name away). An item "c" gives chapters English numbers. Flags are exactly as given. Video and
// other tracks are kept as they are, in front and at the end.
func Explicit(f *media.File, spec string) (media.Plan, error) {
	var p media.Plan
	for _, t := range f.Tracks {
		if t.Type == media.Video {
			p.Tracks = append(p.Tracks, media.PlannedTrack{Number: t.Number, Default: t.Default, Forced: t.Forced})
		}
	}
	audio := 0
	if spec != "" && spec != "-" {
		for _, item := range strings.Split(spec, ".") {
			if item == "c" {
				p.TidyChapters = true
				continue
			}
			m := specItem.FindStringSubmatch(item)
			if m == nil {
				return media.Plan{}, fmt.Errorf("bad track %q", item)
			}
			idx, _ := strconv.Atoi(m[2])
			var found *media.Track
			for i, t := range f.Tracks {
				if t.Type.Letter() == m[1] && t.TypeIndex == idx {
					found = &f.Tracks[i]
				}
			}
			if found == nil {
				return media.Plan{}, fmt.Errorf("the file has no track %s%d", m[1], idx)
			}
			if found.Type == media.Audio {
				audio++
			}
			pt := media.PlannedTrack{Number: found.Number, Default: strings.Contains(m[3], "d"), Forced: strings.Contains(m[3], "f"), Language: m[4]}
			if strings.Contains(item, "~") {
				b, err := base64.RawURLEncoding.DecodeString(m[5])
				if err != nil {
					return media.Plan{}, fmt.Errorf("bad name for track %s%d", m[1], idx)
				}
				name := strings.TrimSpace(string(b))
				pt.Name = &name
			}
			if strings.Contains(m[3], "t") {
				if name, ok := tidyName(*found, pt.Language); ok && pt.Name == nil {
					pt.Name = &name
				}
			}
			p.Tracks = append(p.Tracks, pt)
		}
	}
	for _, t := range f.Tracks {
		if t.Type == media.Audio && audio == 0 {
			return media.Plan{}, fmt.Errorf("keep at least one audio track")
		}
		if t.Type == media.Other {
			p.Tracks = append(p.Tracks, media.PlannedTrack{Number: t.Number, Default: t.Default, Forced: t.Forced})
		}
	}
	return p, p.Validate(f)
}

// Spec writes a plan in Explicit's form (video and other tracks left out).
func Spec(f *media.File, p media.Plan) string {
	var items []string
	for _, pt := range p.Tracks {
		t, ok := f.Track(pt.Number)
		if !ok || (t.Type != media.Audio && t.Type != media.Subtitle) {
			continue
		}
		s := t.Selector()
		if pt.Default {
			s += "d"
		}
		if pt.Forced {
			s += "f"
		}
		tidy, ok := tidyName(t, pt.Language)
		tidied := ok && pt.Name != nil && *pt.Name == tidy
		if tidied {
			s += "t"
		}
		if pt.Language != "" {
			s += ":" + pt.Language
		}
		if pt.Name != nil && !tidied {
			s += "~" + base64.RawURLEncoding.EncodeToString([]byte(*pt.Name))
		}
		items = append(items, s)
	}
	if p.TidyChapters {
		items = append(items, "c")
	}
	if len(items) == 0 {
		return "-"
	}
	return strings.Join(items, ".")
}

// tidyName is media.TidyName for a track that gets language lang, "" for the
// one it has.
func tidyName(t media.Track, lang string) (string, bool) {
	if lang == "" {
		lang = t.Language
		if t.Untagged {
			return "", false
		}
	}
	return media.TidyName(t, lang, false)
}
