package media

import (
	"strings"
	"unicode"
)

// iso639 maps three-letter codes (both B and T forms) to two-letter ones.
var iso639 = map[string]string{
	"eng": "en", "fre": "fr", "fra": "fr", "ger": "de", "deu": "de", "spa": "es", "ita": "it",
	"por": "pt", "jpn": "ja", "kor": "ko", "chi": "zh", "zho": "zh", "rus": "ru", "ara": "ar",
	"hin": "hi", "dut": "nl", "nld": "nl", "swe": "sv", "nor": "no", "nob": "nb", "nno": "nn",
	"dan": "da", "fin": "fi", "pol": "pl", "cze": "cs", "ces": "cs", "slo": "sk", "slk": "sk",
	"hun": "hu", "rum": "ro", "ron": "ro", "gre": "el", "ell": "el", "tur": "tr", "heb": "he",
	"tha": "th", "vie": "vi", "ind": "id", "may": "ms", "msa": "ms", "ukr": "uk", "bul": "bg",
	"hrv": "hr", "srp": "sr", "slv": "sl", "est": "et", "lav": "lv", "lit": "lt", "ice": "is",
	"isl": "is", "per": "fa", "fas": "fa", "tam": "ta", "tel": "te", "ben": "bn", "urd": "ur",
	"cat": "ca", "baq": "eu", "eus": "eu", "glg": "gl", "wel": "cy", "cym": "cy", "gle": "ga",
	"fil": "tl", "tgl": "tl", "mal": "ml", "kan": "kn", "mar": "mr", "afr": "af", "alb": "sq",
	"sqi": "sq", "arm": "hy", "hye": "hy", "geo": "ka", "kat": "ka", "mac": "mk", "mkd": "mk",
	"bos": "bs", "lat": "la",
}

// NormalizeLanguage turns a Matroska or BCP 47 language into a two-letter code
// where one exists (any region or script part is dropped),
// and returns "und" for empty or undetermined values.
func NormalizeLanguage(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.IndexAny(s, "-_"); i > 0 {
		s = s[:i]
	}
	switch s {
	case "", "und", "mis", "mul", "zxx", "unk":
		return "und"
	}
	if two, ok := iso639[s]; ok {
		return two
	}
	return s
}

// SameLanguage compares two language codes after normalising both.
func SameLanguage(a, b string) bool { return NormalizeLanguage(a) == NormalizeLanguage(b) }

// ValidLanguage says whether s has the form of an ISO 639-2 code, such as eng.
func ValidLanguage(s string) bool {
	if len(s) != 3 {
		return false
	}
	for _, r := range s {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

// Language is one language a person can pick for a track.
type Language struct {
	Code  string // ISO 639-2, as written in the file
	Name  string
	other []string // more words that name it in a track's title
}

// Languages are the ones offered, most common first.
var Languages = []Language{
	{"eng", "English", []string{"anglais", "inglés", "inglês", "ingles", "englisch", "inglese", "engels", "engelska", "engelsk", "angielski", "angol", "английский"}},
	{"fre", "French", []string{"français", "francais", "française", "francaise", "vf", "vff", "vfq", "vfi", "truefrench", "francés", "francês", "französisch", "franzosisch", "francese"}},
	{"ger", "German", []string{"deutsch", "allemand", "alemán", "alemão", "aleman", "tedesco", "duits"}},
	{"spa", "Spanish", []string{"español", "espanol", "castellano", "latino", "espagnol", "spanisch", "spagnolo", "spaans", "espanhol"}},
	{"ita", "Italian", []string{"italiano", "italien", "italienisch", "italiaans"}},
	{"por", "Portuguese", []string{"português", "portugues", "portugués", "portugais", "portugiesisch", "portoghese", "brazilian", "brasileiro"}},
	{"jpn", "Japanese", []string{"日本語", "japonais", "japonés", "japonês", "japones", "japanisch", "giapponese", "japans"}},
	{"kor", "Korean", []string{"한국어", "coréen", "coreen", "coreano", "koreanisch"}},
	{"chi", "Chinese", []string{"mandarin", "cantonese", "中文", "chinois", "chino", "chinês", "chinesisch", "cinese"}},
	{"rus", "Russian", []string{"русский", "russe", "ruso", "russisch", "russo"}},
	{"ara", "Arabic", []string{"arabe", "árabe", "arabisch", "arabo"}},
	{"hin", "Hindi", nil},
	{"dut", "Dutch", []string{"nederlands", "flemish", "néerlandais", "neerlandais", "holandés", "niederländisch", "olandese"}},
	{"swe", "Swedish", []string{"svenska"}},
	{"nor", "Norwegian", []string{"norsk"}},
	{"dan", "Danish", []string{"dansk"}},
	{"fin", "Finnish", []string{"suomi"}},
	{"ice", "Icelandic", nil},
	{"pol", "Polish", []string{"polski", "polonais", "polaco", "polnisch", "polacco"}},
	{"cze", "Czech", []string{"čeština", "cesky"}},
	{"slo", "Slovak", nil},
	{"hun", "Hungarian", []string{"magyar"}},
	{"rum", "Romanian", nil},
	{"gre", "Greek", nil},
	{"tur", "Turkish", []string{"türkçe", "turkce"}},
	{"heb", "Hebrew", nil},
	{"tha", "Thai", nil},
	{"vie", "Vietnamese", nil},
	{"ind", "Indonesian", nil},
	{"may", "Malay", nil},
	{"tgl", "Tagalog", []string{"filipino"}},
	{"ukr", "Ukrainian", []string{"українська"}},
	{"bul", "Bulgarian", nil},
	{"hrv", "Croatian", []string{"hrvatski"}},
	{"srp", "Serbian", []string{"srpski"}},
	{"slv", "Slovenian", nil},
	{"est", "Estonian", nil},
	{"lav", "Latvian", nil},
	{"lit", "Lithuanian", nil},
	{"per", "Persian", []string{"farsi"}},
	{"tam", "Tamil", nil},
	{"tel", "Telugu", nil},
	{"mal", "Malayalam", nil},
	{"kan", "Kannada", nil},
	{"mar", "Marathi", nil},
	{"ben", "Bengali", nil},
	{"urd", "Urdu", nil},
	{"cat", "Catalan", []string{"català"}},
	{"baq", "Basque", nil},
	{"glg", "Galician", nil},
	{"lat", "Latin", nil},
}

// LanguageName is a language's name for showing, or its code when unknown.
func LanguageName(code string) string {
	n := NormalizeLanguage(code)
	for _, l := range Languages {
		if NormalizeLanguage(l.Code) == n {
			return l.Name
		}
	}
	return code
}

// GuessLanguage reads the language out of a track's title, such as "English
// 5.1". It answers a code only when the title names exactly one language.
func GuessLanguage(title string) string {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) }) {
		words[w] = true
	}
	found := ""
	for _, l := range Languages {
		hit := words[strings.ToLower(l.Name)] || words[l.Code]
		for _, o := range l.other {
			hit = hit || words[o]
		}
		// Short codes that are also English words say nothing.
		if hit && !words[strings.ToLower(l.Name)] && (l.Code == "may" || l.Code == "per" || l.Code == "mar" || l.Code == "cat" || l.Code == "ice" || l.Code == "lat" || l.Code == "est" || l.Code == "slo" || l.Code == "ind" || l.Code == "mal" || l.Code == "kan" || l.Code == "lit") {
			ok := false
			for _, o := range l.other {
				ok = ok || words[o]
			}
			hit = ok
		}
		if hit {
			if found != "" {
				return ""
			}
			found = l.Code
		}
	}
	return found
}
