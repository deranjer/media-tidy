package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The store fills these in itself and refuses a manifest that has them; the
// developer folder's copy differs only in the icon.
func TestManifests(t *testing.T) {
	src, err := os.ReadFile("../../holyarrs-plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var store, dev map[string]any
	if err := json.Unmarshal(src, &store); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"icon", "sha256", "platforms", "size"} {
		if store[k] != nil {
			t.Errorf("holyarrs-plugin.json has %q", k)
		}
	}
	out, err := withIcon(src, []byte("<svg/>"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &dev); err != nil {
		t.Fatal(err)
	}
	if s, _ := dev["icon"].(string); !strings.HasPrefix(s, "data:image/svg+xml;base64,") || dev["icon_file"] != nil || len(dev) != len(store) {
		t.Errorf("developer manifest: icon %v, icon_file %v, %d keys of %d", dev["icon"], dev["icon_file"], len(dev), len(store))
	}
}
