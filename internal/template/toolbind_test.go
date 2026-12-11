package template

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fm39hz/gotomux/internal/config"
	"github.com/fm39hz/gotomux/internal/model"
	"github.com/fm39hz/gotomux/internal/store"
)

func toolStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.OpenWithConfig(&config.Config{DataDir: filepath.Join(t.TempDir(), "data")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	saved := lookPath
	lookPath = func(name string) (string, error) {
		if name == "not-a-command" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
	t.Cleanup(func() { lookPath = saved })
	return st
}

func agentShape(tools ...string) *model.Session {
	w := model.Window{Name: "agent"}
	for _, tool := range tools {
		w.Panes = append(w.Panes, model.Pane{Cmd: tool})
	}
	return &model.Session{Name: "shape-x", Windows: []model.Window{{Name: "editor", Panes: []model.Pane{{Cmd: "nvim"}}}, w}}
}

func paneCmds(p *model.Session) [][]string {
	var out [][]string
	for _, w := range p.Windows {
		var cmds []string
		for _, pn := range w.Panes {
			cmds = append(cmds, pn.Cmd)
		}
		out = append(out, cmds)
	}
	return out
}

// One shape, keyed by class, bakes each project's own agent.
func TestBakeUsesEachProjectsAgent(t *testing.T) {
	st := toolStore(t)
	for root, tool := range map[string]string{"/p/a": "claude", "/p/b": "codex", "/p/d": "omp"} {
		if err := st.RecordToolUse(root, "agent", tool, 1_800_000_000); err != nil {
			t.Fatal(err)
		}
	}
	tmpl := agentShape("claude", "claude")
	for root, want := range map[string]string{"/p/a": "claude", "/p/b": "codex", "/p/d": "omp"} {
		got := bakeShape(st, tmpl, "s", root, "")
		if cmds := paneCmds(got); cmds[1][0] != want || cmds[1][1] != want || cmds[0][0] != "nvim" {
			t.Errorf("%s: %v, want both agent panes %s", root, cmds, want)
		}
	}
}

// The same inputs bake the same session, every time.
func TestBakeIsDeterministic(t *testing.T) {
	st := toolStore(t)
	for _, tool := range []string{"codex", "claude", "omp"} {
		if err := st.RecordToolUse("/p/a", "agent", tool, 1_800_000_000); err != nil {
			t.Fatal(err)
		}
	}
	first := paneCmds(bakeShape(st, agentShape("claude"), "s", "/p/a", ""))
	for i := 0; i < 20; i++ {
		if got := paneCmds(bakeShape(st, agentShape("claude"), "s", "/p/a", "")); !reflect.DeepEqual(got, first) {
			t.Fatalf("bake %d differs: %v vs %v", i, got, first)
		}
	}
}

// Two different agents side by side are a deliberate choice, not a slot.
func TestBakeKeepsDeliberatelyMixedAgents(t *testing.T) {
	st := toolStore(t)
	if err := st.RecordToolUse("/p/a", "agent", "omp", 1_800_000_000); err != nil {
		t.Fatal(err)
	}
	got := paneCmds(bakeShape(st, agentShape("claude", "codex"), "s", "/p/a", ""))
	if got[1][0] != "claude" || got[1][1] != "codex" {
		t.Fatalf("mixed agents rewritten: %v", got)
	}
}

// A learned name that is not a command (a package name) never replaces a
// command that works.
func TestBakeSkipsToolsThatDoNotLaunch(t *testing.T) {
	st := toolStore(t)
	if err := st.RecordToolUse("/p/a", "agent", "not-a-command", 1_800_000_000); err != nil {
		t.Fatal(err)
	}
	if got := paneCmds(bakeShape(st, agentShape("claude"), "s", "/p/a", "")); got[1][0] != "claude" {
		t.Fatalf("unlaunchable tool baked: %v", got)
	}
}

// Freeze teaches the project its tools; a baked session keeps the tool it was
// baked with even after the project's binding changes.
func TestFrozenToolsBindAndBakedSessionStaysFixed(t *testing.T) {
	st := toolStore(t)
	root := t.TempDir()
	frozen := &model.Session{Name: "proj", Cwd: root, Windows: []model.Window{{Panes: []model.Pane{{Cmd: "codex"}, {Cmd: "codex"}, {Cmd: "nvim"}}}}}
	ObserveTools(st, frozen)
	if got, ok := st.PreferredTool(root, "agent"); !ok || got != "codex" {
		t.Fatalf("freeze did not bind: %q %v", got, ok)
	}
	baked := bakeShape(st, agentShape("claude"), "proj", root, "")
	if err := st.Save(baked); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := st.RecordToolUse(root, "agent", "omp", 1_900_000_000+int64(i)*86400); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := st.Get("proj")
	if err != nil {
		t.Fatal(err)
	}
	if got := paneCmds(saved); got[1][0] != "codex" {
		t.Fatalf("saved session changed tool after relearning: %v", got)
	}
}
