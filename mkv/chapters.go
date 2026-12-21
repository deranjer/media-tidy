package mkv

import (
	"fmt"

	"github.com/deranjer/media-tidy/ebml"
	"github.com/deranjer/media-tidy/media"
)

// chapterList reads the chapters of a Chapters element's payload.
func chapterList(data []byte) ([]media.Chapter, error) {
	var out []media.Chapter
	var walk func(b []byte) error
	walk = func(b []byte) error {
		kids, err := ebml.Children(b)
		if err != nil {
			return fmt.Errorf("chapters: %w", err)
		}
		for _, k := range kids {
			switch k.ID {
			case idEdition:
				if err := walk(k.Data); err != nil {
					return err
				}
			case idChapAtom:
				var c media.Chapter
				parts, err := ebml.Children(k.Data)
				if err != nil {
					return fmt.Errorf("chapters: %w", err)
				}
				for _, p := range parts {
					switch p.ID {
					case idChapUID:
						c.UID = ebml.Uint(p.Data)
					case idChapStart:
						c.Start = ebml.Uint(p.Data)
					case idChapEnd:
						c.End = ebml.Uint(p.Data)
					case idChapDisplay:
						show, err := ebml.Children(p.Data)
						if err != nil {
							return fmt.Errorf("chapters: %w", err)
						}
						for _, s := range show {
							if s.ID == idChapString {
								c.Names = append(c.Names, ebml.String(s.Data))
							}
						}
					}
				}
				out = append(out, c)
				if err := walk(k.Data); err != nil { // chapters inside it
					return err
				}
			}
		}
		return nil
	}
	return out, walk(data)
}

// tidyChapters rewrites the payload of a Chapters element, or of an edition
// or chapter inside it, with numbered names in English. Everything else is
// copied byte for byte.
func tidyChapters(data []byte) ([]byte, error) {
	kids, err := ebml.Children(data)
	if err != nil {
		return nil, fmt.Errorf("chapters: %w", err)
	}
	var out []byte
	seen := map[string]bool{} // names written, so two languages don't become twins
	for _, k := range kids {
		switch k.ID {
		case idEdition, idChapAtom:
			in, err := tidyChapters(k.Data)
			if err != nil {
				return nil, err
			}
			out = append(out, ebml.Element(k.ID, in)...)
		case idChapDisplay:
			d, name, err := tidyDisplay(k)
			if err != nil {
				return nil, err
			}
			if name != "" && seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, d...)
		case idCRC32, idVoid: // a checksum would no longer hold
		default:
			out = append(out, k.Raw...)
		}
	}
	return out, nil
}

// tidyDisplay is one name of a chapter, and the name when it is a numbered one.
func tidyDisplay(k ebml.Elem) ([]byte, string, error) {
	parts, err := ebml.Children(k.Data)
	if err != nil {
		return nil, "", fmt.Errorf("chapters: %w", err)
	}
	for _, p := range parts {
		if p.ID != idChapString {
			continue
		}
		name, ok := media.TidyChapter(ebml.String(p.Data))
		if !ok {
			return k.Raw, ebml.String(p.Data), nil
		}
		in := append(ebml.Element(idChapString, []byte(name)), ebml.Element(idChapLang, []byte("eng"))...)
		return ebml.Element(idChapDisplay, in), name, nil
	}
	return k.Raw, "", nil
}
