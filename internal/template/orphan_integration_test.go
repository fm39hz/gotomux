package template

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fm39hz/gotomux/internal/config"
	"github.com/fm39hz/gotomux/internal/store"
	"github.com/fm39hz/gotomux/internal/tmux"
	"github.com/fm39hz/gotomux/internal/tmuxtest"
)

// recordingCtl is the real tmux adapter with the final interactive attach
// replaced by a record, so the test drives every mutation but never blocks on
// a client.
type recordingCtl struct {
	*tmux.Ctl
	attached []string
}

func (c *recordingCtl) ConnectObserved(_ context.Context, runtimeID, _ string) error {
	c.attached = append(c.attached, runtimeID)
	return nil
}

// The reported failure, end to end on a real store and tmux server: a session
// created from Zoxide/Create dies, and opening the project again must create a
// new instance instead of being refused by the baseline the first one left.
func TestConnectProjectRecreatesAfterSessionDied(t *testing.T) {
	if testing.Short() {
		t.Skip("live tmux")
	}
	root := tmuxtest.Isolate(t)
	st, err := store.OpenWithConfig(&config.Config{DataDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	real, err := tmux.New()
	if err != nil {
		t.Fatal(err)
	}
	ctl := &recordingCtl{Ctl: real}
	proj := filepath.Join(root, "notes")
	if err := os.MkdirAll(filepath.Join(proj, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := ConnectProject(ctl, st, "notes", proj); err != nil {
		t.Fatalf("first create: %v", err)
	}
	first, err := st.GetBaseline("notes")
	if err != nil || first == nil || first.LogicalID == "" {
		t.Fatalf("first instance left no identified baseline: %+v %v", first, err)
	}
	tmuxOut(t, "kill-session", "-t", "=notes")

	if err := ConnectProject(ctl, st, "notes", proj); err != nil {
		t.Fatalf("recreate after the session died: %v", err)
	}
	second, err := st.GetBaseline("notes")
	if err != nil || second == nil || second.LogicalID == "" || second.LogicalID == first.LogicalID {
		t.Fatalf("baseline not taken over by the new instance: first=%s second=%+v err=%v", first.LogicalID, second, err)
	}
	if len(ctl.attached) != 2 {
		t.Fatalf("attach count %d, want 2", len(ctl.attached))
	}
}
