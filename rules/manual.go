package rules

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/deranjer/media-tidy/media"
)

// Manual builds a plan from a selector list such as "a1*,a0,s2!".
//
// Each item names a track by type letter and index (v0, a1, s2: ffmpeg's
// 0:a:1 numbering). A trailing * marks it default, ! marks it forced.
// Audio and subtitle tracks not listed are dropped. Video and other tracks
// are kept in front and at the end unless the list names some of them.
// Within a type, when any item has *, only those items are default;
// otherwise default flags stay as they were.
func Manual(f *media.File, spec string) (media.Plan, error) {
	type item struct {
		t          media.Track
		star, bang bool
	}
	var items []item
	named := map[media.TrackType]bool{}
	starred := map[media.TrackType]bool{}
	for _, raw := range strings.Split(spec, ",") {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		it := item{}
		for strings.HasSuffix(s, "*") || strings.HasSuffix(s, "!") {
			if strings.HasSuffix(s, "*") {
				it.star = true
			} else {
				it.bang = true
			}
			s = s[:len(s)-1]
		}
		if len(s) < 2 {
			return media.Plan{}, fmt.Errorf("bad track %q: use v0, a1, s2 ...", raw)
		}
		idx, err := strconv.Atoi(s[1:])
		if err != nil {
			return media.Plan{}, fmt.Errorf("bad track %q: use v0, a1, s2 ...", raw)
		}
		found := false
		for _, t := range f.Tracks {
			if t.Type.Letter() == strings.ToLower(s[:1]) && t.TypeIndex == idx {
				it.t, found = t, true
			}
		}
		if !found {
			return media.Plan{}, fmt.Errorf("the file has no track %s", s)
		}
		named[it.t.Type] = true
		if it.star {
			starred[it.t.Type] = true
		}
		items = append(items, it)
	}
	var p media.Plan
	add := func(t media.Track, star, bang bool) {
		def := t.Default
		if starred[t.Type] {
			def = star
		}
		p.Tracks = append(p.Tracks, media.PlannedTrack{Number: t.Number, Default: def, Forced: t.Forced || bang})
	}
	if !named[media.Video] {
		for _, t := range f.Tracks {
			if t.Type == media.Video {
				add(t, false, false)
			}
		}
	}
	for _, it := range items {
		add(it.t, it.star, it.bang)
	}
	if !named[media.Other] {
		for _, t := range f.Tracks {
			if t.Type == media.Other {
				add(t, false, false)
			}
		}
	}
	return p, nil
}
