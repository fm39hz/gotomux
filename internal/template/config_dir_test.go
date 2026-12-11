package template

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fm39hz/gotomux/internal/config"
	"github.com/fm39hz/gotomux/internal/store"
)

// The shape mirror must follow config_dir; it used to resolve XDG on its own
// and write to the default directory whatever config.toml said.
func TestShapeMirrorHonorsConfiguredDir(t *testing.T) {
	root := t.TempDir()
	xdg := filepath.Join(root, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	cfg := &config.Config{DataDir: filepath.Join(root, "data"), ConfigDir: filepath.Join(root, "conf")}
	st, err := store.OpenWithConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	writeConfigMirror(st, "shape-0123456789abcdef", `{"id":"shape-0123456789abcdef","label":"nvim","windows":[{"panes":[{"cmd":"nvim"}]}]}`)

	got, _ := filepath.Glob(filepath.Join(cfg.ResolveConfigDir(), "shapes", "*.json"))
	if len(got) != 1 {
		t.Fatalf("mirror in config_dir: %v", got)
	}
	if _, err := os.Stat(filepath.Join(xdg, "gotomux", "shapes")); !os.IsNotExist(err) {
		t.Fatalf("mirror leaked into XDG default dir: %v", err)
	}
}
