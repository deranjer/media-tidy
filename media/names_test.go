package media

import "testing"

func TestTidyName(t *testing.T) {
	a := func(name, codec string, ch int) Track {
		return Track{Type: Audio, Name: name, Codec: codec, Channels: ch}
	}
	s := func(name string) Track { return Track{Type: Subtitle, Name: name, Codec: "S_TEXT/UTF8"} }
	for _, c := range []struct {
		t       Track
		lang    string
		button  string // what Tidy names makes, "" for left alone
		careful string // and what cleaning by itself makes
	}{
		{a("Inglés DD+ 5.1 @ 1024 kb/s", "A_EAC3", 6), "en", "English DD+ 5.1", "English DD+ 5.1"},
		{s("Inglés SDH [Completos Planos]"), "en", "English SDH", "English SDH"},
		{a("Ingle\u0301s 5.1", "A_AC3", 6), "en", "English DD 5.1", "English DD 5.1"},
		{a("VFF TrueHD Atmos 7.1", "A_TRUEHD", 8), "fr", "French (France) TrueHD 7.1 Atmos", "French (France) TrueHD 7.1 Atmos"},
		{a("VFQ AC3 2.0", "A_AC3", 2), "fr", "French (Canada) DD 2.0", "French (Canada) DD 2.0"},
		{a("Castellano DTS-HD MA 5.1", "A_DTS", 6), "es", "Spanish (Spain) DTS-HD MA 5.1", "Spanish (Spain) DTS-HD MA 5.1"},
		{s("Español (Latino) Forzados"), "es", "Spanish (Latin America) Forced", "Spanish (Latin America) Forced"},
		{s("Inglés letreros y canciones"), "en", "English Signs & Songs", "English Signs & Songs"},
		{a("Comentario en inglés", "A_AC3", 2), "en", "English DD 2.0 Commentary", "English DD 2.0 Commentary"},
		{s("Sous-titres français pour malentendants"), "fr", "French SDH", "French SDH"},
		// a word it doesn't know: the person looks first
		{a("Inglés [HDO]", "A_AC3", 6), "en", "English DD 5.1", ""},
		// English already
		{a("English DD+ 5.1 @ 1024 kb/s", "A_EAC3", 6), "en", "English DD+ 5.1", ""},
		{a("Director's Commentary with Tom", "A_AC3", 2), "en", "", ""},
		{s("Mandarin (Simplified)"), "zh", "", ""},
		// says another language than the tag, no name, no language
		{a("Inglés", "A_AC3", 6), "fr", "", ""},
		{a("", "A_AC3", 6), "en", "", ""},
		{a("Inglés", "A_AC3", 6), "und", "", ""},
		{Track{Type: Video, Name: "Inglés"}, "en", "", ""},
	} {
		if got, _ := TidyName(c.t, c.lang, false); got != c.button {
			t.Errorf("%q: %q, want %q", c.t.Name, got, c.button)
		}
		if got, _ := TidyName(c.t, c.lang, true); got != c.careful {
			t.Errorf("%q careful: %q, want %q", c.t.Name, got, c.careful)
		}
	}
}

func TestTidyChapter(t *testing.T) {
	for in, want := range map[string]string{"Capítulo 01": "Chapter 1", "CAPITULO 12": "Chapter 12", "Capi\u0301tulo 3": "Chapter 3", "Chapitre 7": "Chapter 7",
		"Kapitel 10": "Chapter 10", "Глава 4": "Chapter 4", "Rozdział 2": "Chapter 2", "第05章": "Chapter 5", "Hoofdstuk: 9": "Chapter 9",
		"Chapter 1": "", "Capítulo final": "", "Capítulo 1: La huida": "", "The Escape": "", "": ""} {
		if got, _ := TidyChapter(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
