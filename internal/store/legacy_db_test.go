package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/fm39hz/gotomux/internal/config"
	"github.com/fm39hz/gotomux/internal/model"
)

// plantLegacyDB puts a populated pre-Goose database where the removed legacy
// copy used to look for one.
func plantLegacyDB(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, ".local", "share", "tmux_project")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE session (name TEXT PRIMARY KEY, cwd TEXT NOT NULL, created_at INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0);
		INSERT INTO session(name, cwd, created_at) VALUES('legacy', '/old', 1);`); err != nil {
		t.Fatal(err)
	}
}

// Deleting the last preset used to make the next open overwrite the live
// state.db with a legacy database that Goose adoption always refuses.
func TestStoreIgnoresLegacyDatabasesAfterLastPresetDeleted(t *testing.T) {
	home := t.TempDir()
	plantLegacyDB(t, home)
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	cfg := &config.Config{DataDir: filepath.Join(home, "data")}

	st, err := OpenWithConfig(cfg)
	if err != nil {
		t.Fatalf("open beside a legacy database: %v", err)
	}
	if names, err := st.ListNames(); err != nil || len(names) != 0 {
		t.Fatalf("legacy presets leaked into a fresh store: %v %v", names, err)
	}
	p := &model.Session{Name: "only", Cwd: "/tmp", Windows: []model.Window{{Name: "shell", Cwd: "/tmp", Panes: []model.Pane{{Cwd: "/tmp"}}}}}
	if err := st.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSticky("shape-kept"); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete("only"); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()

	st, err = OpenWithConfig(cfg)
	if err != nil {
		t.Fatalf("reopen after deleting the last preset: %v", err)
	}
	defer st.Close()
	if got := st.StickyID(); got != "shape-kept" {
		t.Fatalf("store state replaced on reopen: sticky=%q", got)
	}
}
