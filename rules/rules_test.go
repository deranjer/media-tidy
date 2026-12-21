package rules

import (
	"testing"

	"github.com/deranjer/media-tidy/media"
)

func file() *media.File {
	tr := func(n uint64, ty media.TrackType, idx int, lang, name string, def, forced bool) media.Track {
		return media.Track{Number: n, Type: ty, TypeIndex: idx, Language: lang, Name: name, Default: def, Forced: forced}
	}
	return &media.File{Tracks: []media.Track{
		tr(1, media.Video, 0, "und", "", true, false),
		tr(2, media.Audio, 0, "fr", "", true, false),
		tr(3, media.Audio, 1, "en", "", false, false),
		tr(4, media.Audio, 2, "en", "Commentary", false, false),
		tr(5, media.Subtitle, 0, "en", "", false, false),
		tr(6, media.Subtitle, 1, "fr", "", false, false),
		tr(7, media.Subtitle, 2, "en", "Forced", false, true),
		tr(8, media.Subtitle, 3, "en", "SDH", false, false),
	}}
}

func numbers(p media.Plan) []uint64 {
	var out []uint64
	for _, t := range p.Tracks {
		out = append(out, t.Number)
	}
	return out
}

func eq(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestBuild(t *testing.T) {
	r := Rules{
		Audio:     TrackRules{Keep: []string{"eng"}, DropCommentary: true, Default: "first"},
		Subtitles: TrackRules{Keep: []string{"en"}, DropHearingImpaired: true, Default: "forced"},
	}
	p := Build(file(), r)
	if want := []uint64{1, 3, 5, 7}; !eq(numbers(p), want) {
		t.Fatalf("got %v want %v", numbers(p), want)
	}
	if !p.Tracks[1].Default || p.Tracks[2].Default || !p.Tracks[3].Default {
		t.Fatalf("flags wrong: %+v", p.Tracks)
	}
}

func TestOrderOnly(t *testing.T) {
	r := Rules{Audio: TrackRules{Order: []string{"en", "fr"}, Default: "en"}, Subtitles: TrackRules{Default: "keep"}}
	p := Build(file(), r)
	if want := []uint64{1, 3, 4, 2, 5, 6, 7, 8}; !eq(numbers(p), want) {
		t.Fatalf("got %v want %v", numbers(p), want)
	}
	if !p.Tracks[1].Default || p.Tracks[3].Default {
		t.Fatalf("default should move to English: %+v", p.Tracks)
	}
}

func TestNeverSilent(t *testing.T) {
	p := Build(file(), Rules{Audio: TrackRules{Keep: []string{"de"}}})
	audio := 0
	for _, pt := range p.Tracks {
		if pt.Number >= 2 && pt.Number <= 4 {
			audio++
		}
	}
	if audio != 3 {
		t.Fatalf("all audio should be kept when none match, got %d", audio)
	}
}

func TestDefaultNoop(t *testing.T) {
	f := file()
	if p := Build(f, Default()); !p.IsNoop(f) {
		t.Fatalf("default rules should change nothing: %+v", p)
	}
}

func TestManual(t *testing.T) {
	p, err := Manual(file(), "a1*, a0, s2!")
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint64{1, 3, 2, 7}; !eq(numbers(p), want) {
		t.Fatalf("got %v want %v", numbers(p), want)
	}
	if !p.Tracks[1].Default || p.Tracks[2].Default || !p.Tracks[3].Forced {
		t.Fatalf("flags wrong: %+v", p.Tracks)
	}
	if _, err := Manual(file(), "a9"); err == nil {
		t.Fatal("a9 should fail")
	}
}

func TestExplicitRoundTrip(t *testing.T) {
	f := file()
	p, err := Explicit(f, "a1d.a0.s2f")
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint64{1, 3, 2, 7}; !eq(numbers(p), want) {
		t.Fatalf("got %v", numbers(p))
	}
	if !p.Tracks[1].Default || p.Tracks[2].Default || !p.Tracks[3].Forced || p.Tracks[3].Default {
		t.Fatalf("flags %+v", p.Tracks)
	}
	if s := Spec(f, p); s != "a1d.a0.s2f" {
		t.Fatalf("spec %q", s)
	}
	if _, err := Explicit(f, "s0"); err == nil {
		t.Fatal("no audio should be refused")
	}
	if _, err := Explicit(f, "a0.a0"); err == nil {
		t.Fatal("duplicate should be refused")
	}
	if _, err := Explicit(f, "a0<x"); err == nil {
		t.Fatal("junk should be refused")
	}
}

func TestExplicitLanguage(t *testing.T) {
	f := file()
	p, err := Explicit(f, "a1d:eng.a0.s2f:ger")
	if err != nil {
		t.Fatal(err)
	}
	if p.Tracks[1].Language != "eng" || !p.Tracks[1].Default || p.Tracks[2].Language != "" || p.Tracks[3].Language != "ger" || !p.Tracks[3].Forced {
		t.Fatalf("plan %+v", p.Tracks)
	}
	if s := Spec(f, p); s != "a1d:eng.a0.s2f:ger" {
		t.Fatalf("spec %q", s)
	}
	for _, bad := range []string{"a0:en", "a0:engl", "a0:", "a0:EN1", "a0:engd"} {
		if _, err := Explicit(f, bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestLanguageIsAChange(t *testing.T) {
	f := file()
	for i := range f.Tracks {
		f.Tracks[i].RawLanguage = f.Tracks[i].Language
	}
	p := Build(f, Default())
	p.Tracks[1].Language = "eng"
	if p.IsNoop(f) {
		t.Fatal("a new language is a change")
	}
	f.Tracks[1].RawLanguage = "eng"
	if !p.IsNoop(f) {
		t.Fatal("the language it already has is not")
	}
}

func TestNamesInSpec(t *testing.T) {
	f := &media.File{Tracks: []media.Track{
		{Number: 1, Type: media.Video},
		{Number: 2, Type: media.Audio, Name: "Inglés DD+ 5.1 @ 1024 kb/s", Codec: "A_EAC3", Channels: 6, Language: "en", RawLanguage: "eng"},
		{Number: 3, Type: media.Audio, TypeIndex: 1, Name: "Castellano", Codec: "A_AC3", Channels: 2, Language: "und", RawLanguage: "und"},
		{Number: 4, Type: media.Subtitle, Name: "Inglés SDH", Language: "en", RawLanguage: "eng"},
		{Number: 5, Type: media.Subtitle, TypeIndex: 1, Name: "Director's notes", Language: "en", RawLanguage: "eng"},
	}, Chapters: []media.Chapter{{Names: []string{"Capítulo 01"}}}}
	const spec = "a0dt.a1t:spa.s0~TWluw6k.s1~.c" // "Miné" typed in, and a name taken away
	p, err := Explicit(f, spec)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"English DD+ 5.1", "Spanish (Spain) DD 2.0", "Miné", ""}
	for i, w := range want {
		if n := p.Tracks[i+1].Name; n == nil || *n != w {
			t.Fatalf("track %d: %v, want %q", i, n, w)
		}
	}
	if !p.TidyChapters || Spec(f, p) != spec {
		t.Fatalf("spec %q", Spec(f, p))
	}
	for _, bad := range []string{"a0~!", "a0~A", "a0~CgoK/", "a0~AAA"} { // not base64, or control characters
		if _, err := Explicit(f, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := Explicit(f, "c"); err == nil {
		t.Error("no audio accepted")
	}

	r := Default()
	if p := Build(f, r); !p.IsNoop(f) {
		t.Error("names changed without being asked")
	}
	r.TidyNames, r.TidyChapters = true, true
	p = Build(f, r)
	if s := Spec(f, p); s != "a0t.a1.s0t.s1.c" {
		t.Errorf("rules made %q", s)
	}
	if p, err := Explicit(f, Spec(f, p)); err != nil || p.IsNoop(f) {
		t.Error("rules' spec doesn't hold", err)
	}
}
