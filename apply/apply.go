// Package apply runs a plan on a file: write a new copy, verify it, then
// move the original to a backup folder and put the copy in its place.
package apply

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/deranjer/media-tidy/media"
	"github.com/deranjer/media-tidy/mkv"
	"github.com/deranjer/media-tidy/mp4"
)

// DefaultBackupDir is the folder, next to the file, that originals move to.
const DefaultBackupDir = ".media-tidy-trash"

// BackendFor picks a backend by file extension.
func BackendFor(path string) (media.Backend, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mkv", ".mka", ".mks", ".mk3d", ".webm":
		return mkv.Backend{}, nil
	case ".mp4", ".m4v", ".mov":
		return mp4.Backend{}, nil
	}
	return nil, fmt.Errorf("%s: %w (Matroska, MP4, M4V and MOV are supported)", filepath.Base(path), media.ErrUnsupported)
}

// Options for InPlace.
type Options struct {
	BackupDir string // empty: DefaultBackupDir next to the file
	NoVerify  bool
}

// Outcome of an InPlace run.
type Outcome struct {
	Changed bool
	Backup  string // where the original went
	Result  *media.Result
}

// ToFile writes the planned copy to out and verifies it.
func ToFile(ctx context.Context, b media.Backend, src *media.File, out string, plan media.Plan, verify bool) (*media.Result, error) {
	res, err := b.Apply(ctx, src.Path, out, plan)
	if err != nil {
		return nil, err
	}
	if verify {
		if err := b.Verify(src, out, plan, res); err != nil {
			os.Remove(out)
			return nil, err
		}
	}
	return res, nil
}

// TempPath is the hidden copy InPlace writes beside path.
func TempPath(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	return filepath.Join(filepath.Dir(path), "."+strings.TrimSuffix(base, ext)+".mt-tmp"+ext)
}

// InPlace replaces path with a copy made from plan, keeping the original in
// the backup folder. Nothing changes unless the copy passed verification.
func InPlace(ctx context.Context, b media.Backend, src *media.File, plan media.Plan, opt Options) (*Outcome, error) {
	if plan.IsNoop(src) {
		return &Outcome{}, nil
	}
	path := src.Path
	dir, base := filepath.Dir(path), filepath.Base(path)
	ext := filepath.Ext(base)
	tmp := TempPath(path)
	if _, err := os.Stat(tmp); err == nil {
		return nil, fmt.Errorf("%s already exists: another run is working on this file, or one was stopped; delete it to retry", tmp)
	}
	res, err := ToFile(ctx, b, src, tmp, plan, !opt.NoVerify)
	if err != nil {
		return nil, err
	}
	// Keep the original's permissions, such as group write for other apps.
	if st, err := os.Stat(path); err == nil {
		os.Chmod(tmp, st.Mode().Perm())
	}
	backupDir := opt.BackupDir
	if backupDir == "" {
		backupDir = filepath.Join(dir, DefaultBackupDir)
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	backup := filepath.Join(backupDir, base)
	if _, err := os.Stat(backup); err == nil {
		backup = filepath.Join(backupDir, strings.TrimSuffix(base, ext)+"."+time.Now().Format("20060102-150405")+ext)
	}
	if err := os.Rename(path, backup); err != nil {
		os.Remove(tmp)
		return nil, fmt.Errorf("moving the original to %s (it must be on the same drive): %w", backupDir, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		if rerr := os.Rename(backup, path); rerr != nil {
			return nil, errors.Join(fmt.Errorf("putting the new file in place: %w", err),
				fmt.Errorf("the original is safe at %s, and the new file at %s", backup, tmp))
		}
		os.Remove(tmp)
		return nil, fmt.Errorf("putting the new file in place: %w (original restored)", err)
	}
	return &Outcome{Changed: true, Backup: backup, Result: res}, nil
}
