// Command devfolder builds the plugin into a folder that can be copied to
// HolyArrs' developer folder (config/plugins/_dev/media-tidy).
//
//	go run ./cmd/devfolder [-arch amd64|arm64|arm] [-out dev/media-tidy]
//
// HolyArrs ignores icon_file there, and the plugin store refuses an embedded
// icon, so the copy of the manifest written here gets the logo built in and
// holyarrs-plugin.json itself stays as the store wants it.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	arch := flag.String("arch", "amd64", "the server's processor: amd64, arm64 or arm (armv7)")
	out := flag.String("out", filepath.Join("dev", "media-tidy"), "folder to write")
	flag.Parse()
	if err := run(*arch, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(arch, out string) error {
	src, err := os.ReadFile("holyarrs-plugin.json")
	if err != nil {
		return fmt.Errorf("run this from the plugin's folder: %w", err)
	}
	icon, err := os.ReadFile("icon.svg")
	if err != nil {
		return err
	}
	manifest, err := withIcon(src, icon)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	build := exec.Command("go", "build", "-trimpath", "-mod=readonly", "-o", filepath.Join(out, "plugin"), ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch, "GOARM=7")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("building: %w", err)
	}
	return os.WriteFile(filepath.Join(out, "holyarrs-plugin.json"), manifest, 0o644)
}

// withIcon is the manifest with the logo in place of icon_file.
func withIcon(manifest, icon []byte) ([]byte, error) {
	field := []byte(`"icon_file": "icon.svg"`)
	if bytes.Count(manifest, field) != 1 {
		return nil, errors.New(`holyarrs-plugin.json has no "icon_file": "icon.svg"`)
	}
	url, err := json.Marshal("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(icon))
	if err != nil {
		return nil, err
	}
	return bytes.Replace(manifest, field, append([]byte(`"icon": `), url...), 1), nil
}
