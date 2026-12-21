// Package library finds a title's video files through the HolyArrs API and
// maps them to paths inside the folders the plugin was given.
package library

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/deranjer/media-tidy/holyarrs"
)

// File is one video file of a title.
type File struct {
	ID       int64
	Name     string // path inside the title's Library folder, for showing
	Path     string // full path; empty when outside the plugin's folders
	Root     string // the plugin folder that holds it
	Size     int64
	LookOnly bool
}

type apiFile struct {
	ID           int64
	VersionID    int64
	RelativePath string
	Size         int64
	State        string
	Protected    bool
}

type apiVersion struct {
	ID              int64  `json:"id"`
	LibraryFolderID int64  `json:"library_folder_id"`
	LookOnly        bool   `json:"look_only"`
	Label           string `json:"label"`
}

type apiFolder struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
}

// Library looks titles up. Grants are the plugin's folders (name -> path).
type Library struct {
	API    *holyarrs.Client
	Grants map[string]string

	mu      sync.Mutex
	folders map[int64]string
	fetched time.Time
}

func (l *Library) libraryFolders(ctx context.Context) (map[int64]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.folders != nil && time.Since(l.fetched) < 5*time.Minute {
		return l.folders, nil
	}
	var out struct {
		Folders []apiFolder `json:"library_folders"`
	}
	if err := l.API.Get(ctx, "/api/v1/library-folders", &out); err != nil {
		return nil, fmt.Errorf("reading Library folders: %w", err)
	}
	l.folders = map[int64]string{}
	for _, f := range out.Folders {
		l.folders[f.ID] = f.Path
	}
	l.fetched = time.Now()
	return l.folders, nil
}

// within returns the grant root holding p, or "".
func (l *Library) within(p string) string {
	best := ""
	for _, root := range l.Grants {
		if root == "" {
			continue
		}
		rel, err := filepath.Rel(root, p)
		if err == nil && rel != "." && filepath.IsLocal(rel) && len(root) > len(best) {
			best = root
		}
	}
	return best
}

// Files lists a title's present main video files.
func (l *Library) Files(ctx context.Context, titleID int64) ([]File, error) {
	var out struct {
		Files    []apiFile    `json:"files"`
		Versions []apiVersion `json:"versions"`
	}
	if err := l.API.Get(ctx, fmt.Sprintf("/api/v1/titles/%d/copies", titleID), &out); err != nil {
		return nil, fmt.Errorf("reading the title's files: %w", err)
	}
	folders, err := l.libraryFolders(ctx)
	if err != nil {
		return nil, err
	}
	versions := map[int64]apiVersion{}
	for _, v := range out.Versions {
		versions[v.ID] = v
	}
	var files []File
	for _, f := range out.Files {
		if f.State != "present" {
			continue
		}
		v := versions[f.VersionID]
		root := folders[v.LibraryFolderID]
		file := File{ID: f.ID, Name: f.RelativePath, Size: f.Size, LookOnly: v.LookOnly || f.Protected}
		if root != "" {
			full := filepath.Join(root, filepath.FromSlash(f.RelativePath))
			if g := l.within(full); g != "" {
				file.Path, file.Root = full, g
			}
		}
		files = append(files, file)
	}
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
	return files, nil
}

// Rescan asks HolyArrs to read the title's files again.
func (l *Library) Rescan(ctx context.Context, titleID int64) error {
	_, err := l.API.Send(ctx, "POST", fmt.Sprintf("/api/v1/titles/%d/rescan", titleID), map[string]any{}, nil)
	return err
}

// Folder is the path of Library folder id when the plugin may write in it,
// else "".
func (l *Library) Folder(ctx context.Context, id int64) (string, error) {
	folders, err := l.libraryFolders(ctx)
	if err != nil {
		return "", err
	}
	p := folders[id]
	if p == "" || l.within(filepath.Join(p, "x")) == "" {
		return "", nil
	}
	return p, nil
}
