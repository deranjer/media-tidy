package media

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxName is the longest track name taken, in bytes.
const MaxName = 240

// ValidName says whether s can be written as a track name.
func ValidName(s string) bool {
	if len(s) > MaxName || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// CodecName is a codec's everyday name, or the container's own when it has none.
func CodecName(id string) string {
	// MP4/QuickTime sample entry codes.
	if name, ok := map[string]string{"mp4a": "AAC", "ac-3": "DD", "ec-3": "DD+", "mlpa": "TrueHD", "alac": "ALAC", "fLaC": "FLAC", "Opus": "Opus", "dtsc": "DTS", "dtsh": "DTS", "dtsl": "DTS", "dtse": "DTS", "lpcm": "PCM", "sowt": "PCM", "twos": "PCM", "tx3g": "Timed text", "wvtt": "WebVTT", "stpp": "TTML"}[id]; ok {
		return name
	}
	for _, c := range []struct{ prefix, name string }{
		{"A_EAC3", "DD+"}, {"A_AC3", "DD"}, {"A_DTS", "DTS"}, {"A_TRUEHD", "TrueHD"}, {"A_MLP", "MLP"}, {"A_AAC", "AAC"}, {"A_FLAC", "FLAC"},
		{"A_OPUS", "Opus"}, {"A_VORBIS", "Vorbis"}, {"A_PCM", "PCM"}, {"A_MPEG/L3", "MP3"}, {"A_MPEG/L2", "MP2"}, {"A_ALAC", "ALAC"},
		{"S_TEXT/UTF8", "SRT"}, {"S_TEXT/ASS", "ASS"}, {"S_TEXT/SSA", "SSA"}, {"S_TEXT/WEBVTT", "WebVTT"}, {"S_HDMV/PGS", "PGS"}, {"S_VOBSUB", "VobSub"},
	} {
		if strings.HasPrefix(id, c.prefix) {
			return c.name
		}
	}
	return id
}

// ChannelName is a channel count as people write it, "" when unsure.
func ChannelName(n int) string {
	return map[int]string{1: "1.0", 2: "2.0", 3: "2.1", 6: "5.1", 7: "6.1", 8: "7.1"}[n]
}

// What words in a track name say, in the languages releases are named in.
var (
	regionWords = map[string]string{
		"castellano": "Spain", "latino": "Latin America", "latinoamericano": "Latin America",
		"vff": "France", "truefrench": "France", "vfq": "Canada", "brazilian": "Brazil", "brasileiro": "Brazil", "brasileno": "Brazil",
	}
	sdhWords    = words("sdh cc hoh hearing impaired non udenti sordos sourds malentendants horgeschadigte horgeschadigten slechthorenden surdos")
	forcedWords = words("forced forzado forzados forzada forzadas force forces forcee forcees erzwungen forzati forzato gedwongen")
	signWords   = words("signs songs letreros carteles canciones chansons panneaux schilder lieder canzoni cartelli")
	commentary  = words("commentary comentario comentarios commentaire commentaires kommentar kommentare commento")
	// englishy are other names of languages that are English words already.
	englishy = words("mandarin cantonese flemish brazilian filipino farsi")
	// noise says nothing a tidy name needs, or is worked out from the track.
	noise = words(`ac eac ddp dd dts hd ma hr hra es ex truehd atmos aac he lc flac opus vorbis pcm lpcm mp dolby digital plus surround
		stereo mono multi kb kbps kbit kbits mbps hz khz bit bits srt subrip pgs sup ass ssa vobsub utf webvtt bluray bd web dl dvd
		audio subtitle subtitles sub subs full complete regular original track dialogue dialog and the of for
		completo completos completa completas complet complets complete completes vollstandig volledig completi plano planos
		subtitulo subtitulos legenda legendas soustitres sous titre titres untertitel sottotitoli sottotitolo ondertitels ondertiteling
		pista piste tonspur ton spur bande son estereo originale originaler originales version versione vo vf vost
		de del la el le les los las para pour per fur und et con mit avec por da do dos di voor en y`)
	// foreignNoise is the part of noise that marks a name as not English.
	foreignNoise = words(`completo completos completa completas complet complets completes vollstandig volledig completi plano planos
		subtitulo subtitulos legenda legendas soustitres titre titres untertitel sottotitoli sottotitolo ondertitels ondertiteling
		pista piste tonspur bande estereo originale originaler originales versione
		sordos sourds malentendants horgeschadigte horgeschadigten udenti slechthorenden surdos
		forzado forzados forzada forzadas forces forcee forcees erzwungen forzati forzato gedwongen
		letreros carteles canciones chansons panneaux schilder lieder canzoni cartelli
		comentario comentarios commentaire commentaires kommentar kommentare commento vf vff vfq vfi`)
)

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var plainLetters = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ú", "u", "ù", "u", "û", "u", "ü", "u",
	"ñ", "n", "ç", "c", "č", "c", "š", "s", "ž", "z", "ý", "y", "ß", "ss")

// plain is s in small letters without accents.
func plain(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f { // accents written as their own characters
			return -1
		}
		return r
	}, strings.ToLower(s))
	return plainLetters.Replace(s)
}

// nameWords splits a name into plain words; numbers and signs fall away.
func nameWords(name string) []string {
	return strings.FieldsFunc(plain(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) })
}

// languageWord finds the language a plain word names, and whether the word is
// an English one.
func languageWord(w string) (code string, english bool) {
	for _, l := range Languages {
		if w == plain(l.Name) {
			return l.Code, true
		}
		if w == l.Code && l.Code != "may" && l.Code != "per" && l.Code != "mar" { // codes, but not everyday words
			return l.Code, true
		}
		for _, o := range l.other {
			if w == plain(o) {
				return l.Code, englishy[w]
			}
		}
	}
	return "", false
}

// TidyName builds a clean English name for t, such as "English DD+ 5.1" or
// "English SDH". lang is the language the track will have. It answers false
// when the name should stay: it has none, it is about another language, or it
// says something in English that a built name would lose. careful, for changes
// nobody looks at first, also leaves a foreign name alone when a word in it
// isn't understood.
func TidyName(t Track, lang string, careful bool) (string, bool) {
	if (t.Type != Audio && t.Type != Subtitle) || strings.TrimSpace(t.Name) == "" || lang == "" || NormalizeLanguage(lang) == "und" {
		return "", false
	}
	language := ""
	for _, l := range Languages {
		if SameLanguage(l.Code, lang) {
			language = l.Name
		}
	}
	if language == "" {
		return "", false
	}
	foreign, unknown := false, false
	region := ""
	var sdh, forced, signs, comment, atmos, dtsMA, dtsX bool
	lower := plain(t.Name)
	for _, w := range nameWords(t.Name) {
		known := noise[w] || len(w) == 1
		if code, english := languageWord(w); code != "" && !noise[w] {
			if !SameLanguage(code, lang) {
				return "", false
			}
			if englishy[w] && regionWords[w] == "" {
				unknown = true // Mandarin, Flemish ...: more than the language says
			}
			known, foreign = true, foreign || !english
		}
		if r := regionWords[w]; r != "" {
			region, known = r, true
		}
		switch {
		case sdhWords[w]:
			sdh, known = true, true
		case forcedWords[w]:
			forced, known = true, true
		case signWords[w]:
			signs, known = true, true
		case commentary[w]:
			comment, known = true, true
		case w == "atmos":
			atmos = true
		}
		foreign = foreign || foreignNoise[w]
		unknown = unknown || !known
	}
	if unknown && (careful || !foreign) {
		return "", false
	}
	if careful && !foreign {
		return "", false // already English
	}
	dtsMA = strings.Contains(lower, "hd ma") || strings.Contains(lower, "hd-ma") || strings.Contains(lower, "hdma")
	dtsX = strings.Contains(lower, "dts:x") || strings.Contains(lower, "dts-x") || strings.Contains(lower, "dts x")

	out := []string{language}
	if region != "" {
		out = append(out, "("+region+")")
	}
	if t.Type == Audio {
		if c := CodecName(t.Codec); c != t.Codec {
			if c == "DTS" && dtsX {
				c = "DTS:X"
			} else if c == "DTS" && dtsMA {
				c = "DTS-HD MA"
			}
			out = append(out, c)
		}
		if c := ChannelName(t.Channels); c != "" {
			out = append(out, c)
		}
		if atmos {
			out = append(out, "Atmos")
		}
	} else {
		if sdh || t.HearingImpaired {
			out = append(out, "SDH")
		}
		if forced || t.Forced {
			out = append(out, "Forced")
		}
		if signs {
			out = append(out, "Signs & Songs")
		}
	}
	if comment || t.Commentary {
		out = append(out, "Commentary")
	}
	return strings.Join(out, " "), true
}

// Chapter is one chapter mark; nested ones follow their parent.
type Chapter struct {
	UID   uint64   `json:"uid"`
	Start uint64   `json:"start"`
	End   uint64   `json:"end"`
	Names []string `json:"names"`
}

var chapterRe = regexp.MustCompile(`^\s*(?:(?:capitulo|capitol|capitolo|capitolul|chapitre|kapitel|kapittel|kapitola|hoofdstuk|rozdział|rozdzial|poglavlje|fejezet|bolum|bölüm|luku|глава|розділ|κεφάλαιο|κεφαλαιο|チャプター|章节|챕터|chuong)[\s.:#№-]*0*(\d{1,4})|第\s*0*(\d{1,4})\s*章)\s*$`)

// TidyChapter turns a numbered chapter name in another language, such as
// "Capítulo 01", into "Chapter 1". Real chapter titles are left alone.
func TidyChapter(name string) (string, bool) {
	m := chapterRe.FindStringSubmatch(plain(name))
	if m == nil {
		return "", false
	}
	n, _ := strconv.Atoi(m[1] + m[2])
	return "Chapter " + strconv.Itoa(n), true
}

// ForeignChapter is the first chapter name TidyChapter would change, or "".
func (f *File) ForeignChapter() string {
	for _, c := range f.Chapters {
		for _, n := range c.Names {
			if _, ok := TidyChapter(n); ok {
				return n
			}
		}
	}
	return ""
}
