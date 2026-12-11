package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fm39hz/gotomux/internal/tmux"
)

// The daemon learns a project's agent from live panes, counting each tool
// start once rather than once per poll.
func TestLearnToolsCountsEachStartOnce(t *testing.T) {
	d := newBare(t, nil)
	saved := paneToolOf
	paneToolOf = func(cur, start string, pid int32) string {
		if cur == "node" {
			return "pi" // what tmux.PaneTool resolves for the pi agent
		}
		return tmux.PaneTool(cur, start, pid)
	}
	t.Cleanup(func() { paneToolOf = saved })

	a, b := t.TempDir(), t.TempDir()
	for _, dir := range []string{a, b} {
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	live := func(codexPID int32) []tmux.LiveSession {
		return []tmux.LiveSession{
			{ID: "$1", ServerKey: "k", Name: "a", Path: filepath.Join(a, "sub"), Panes: []tmux.LivePane{
				{Cmd: "claude", PID: 10}, {Cmd: "fish", PID: 11}, {Cmd: "nvim", PID: 12},
			}},
			{ID: "$2", ServerKey: "k", Name: "b", Path: b, Panes: []tmux.LivePane{
				{Cmd: "codex", PID: codexPID}, {Cmd: "node", PID: 21, Start: "fish"},
			}},
		}
	}
	for i := 0; i < 5; i++ { // five polls of the same panes
		d.learnTools(d.st, live(20), 1_800_000_000+int64(i))
	}
	if got, ok := d.st.PreferredTool(a, "agent"); !ok || got != "claude" {
		t.Fatalf("project a agent: %q %v", got, ok)
	}
	if got, ok := d.st.PreferredTool(a, "editor"); !ok || got != "nvim" {
		t.Fatalf("project a editor: %q %v", got, ok)
	}
	// b runs codex and pi; each counted once, so the name breaks the tie.
	if got, _ := d.st.PreferredTool(b, "agent"); got != "codex" {
		t.Fatalf("project b agent after polls: %q", got)
	}
	// pi restarted twice in b (new pane processes) now outweighs codex.
	d.learnTools(d.st, []tmux.LiveSession{{ID: "$2", ServerKey: "k", Path: b, Panes: []tmux.LivePane{{Cmd: "node", PID: 30}}}}, 1_800_000_100)
	d.learnTools(d.st, []tmux.LiveSession{{ID: "$2", ServerKey: "k", Path: b, Panes: []tmux.LivePane{{Cmd: "node", PID: 31}}}}, 1_800_000_200)
	if got, _ := d.st.PreferredTool(b, "agent"); got != "pi" {
		t.Fatalf("project b agent after pi restarts: %q", got)
	}
}
