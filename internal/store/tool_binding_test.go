package store

import "testing"

const day = int64(86400)

func TestPreferredToolPerProjectThenGlobal(t *testing.T) {
	st := isolatedStore(t)
	base := 1_800_000_000 - 1_800_000_000%day
	use := func(root, tool string, at int64) {
		t.Helper()
		if err := st.RecordToolUse(root, "agent", tool, at); err != nil {
			t.Fatal(err)
		}
	}
	use("/p/a", "claude", base+10)
	use("/p/a", "claude", base+20)
	use("/p/b", "codex", base+30)
	use("/p/d", "omp", base+40)

	for root, want := range map[string]string{"/p/a": "claude", "/p/b": "codex", "/p/d": "omp", "/p/a/": "claude"} {
		if got, ok := st.PreferredTool(root, "agent"); !ok || got != want {
			t.Errorf("%s: %q %v, want %q", root, got, ok, want)
		}
	}
	// A project with no history takes the agent used most recently anywhere.
	if got, ok := st.PreferredTool("/p/new", "agent"); !ok || got != "omp" {
		t.Errorf("global fallback: %q %v", got, ok)
	}
	if _, ok := st.PreferredTool("/p/a", "editor"); ok {
		t.Error("nothing learned for editor")
	}

	// Same day: the more used tool wins; a later day beats hits.
	use("/p/a", "codex", base+50)
	if got, _ := st.PreferredTool("/p/a", "agent"); got != "claude" {
		t.Errorf("same day, fewer hits must not win: %q", got)
	}
	use("/p/a", "codex", base+day+1)
	if got, _ := st.PreferredTool("/p/a", "agent"); got != "codex" {
		t.Errorf("a newer day must win: %q", got)
	}
}

func TestPreferredToolTiesResolveTheSameWay(t *testing.T) {
	st := isolatedStore(t)
	at := int64(1_800_000_000)
	for _, tool := range []string{"zed-agent", "aider", "codex"} {
		if err := st.RecordToolUse("/p/x", "agent", tool, at); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 20; i++ {
		if got, _ := st.PreferredTool("/p/x", "agent"); got != "aider" {
			t.Fatalf("tie must break by name, got %q", got)
		}
	}
}

func TestPruneKeepsTheToolBindingInUse(t *testing.T) {
	st := isolatedStore(t)
	if err := st.RecordToolUse("/p/a", "agent", "claude", 1_000); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordToolUse("/p/b", "agent", "codex", 1_000); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordToolUse("/p/b", "agent", "omp", 2_000); err != nil {
		t.Fatal(err)
	}
	st.Prune()
	if got, ok := st.PreferredTool("/p/a", "agent"); !ok || got != "claude" {
		t.Fatalf("old but only binding was pruned: %q %v", got, ok)
	}
	var n int
	if err := st.db.QueryRow(`SELECT count(*) FROM tool_binding WHERE root = '/p/b'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("superseded row kept: n=%d %v", n, err)
	}
}
