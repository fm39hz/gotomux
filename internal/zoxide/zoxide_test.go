package zoxide

import "testing"

// Paths under a non-existent prefix: FindProjectRoot returns its argument when
// it walks up without finding a project marker, so these are deterministic
// regardless of where the test runs.
const pfx = "/dev/shm/gotomux-zoxide-test-nonexistent"

func TestRowsRecencyIsListOrder(t *testing.T) {
	rows := Rows([]string{pfx + "/alpha", pfx + "/beta", pfx + "/gamma"})
	if len(rows) != 3 {
		t.Fatalf("Rows = %d rows, want 3", len(rows))
	}
	// Recency must be derived from position, not from a clock. A timestamp here
	// puts every zoxide directory ahead of every live tmux session, because the
	// ranking tuple compares recency before kind.
	for i := 1; i < len(rows); i++ {
		if rows[i-1].Recency <= rows[i].Recency {
			t.Errorf("recency not strictly descending at %d: %d <= %d",
				i, rows[i-1].Recency, rows[i].Recency)
		}
	}
	if rows[0].Recency != 3 || rows[2].Recency != 1 {
		t.Errorf("recency = %d..%d, want 3..1 (len-index)", rows[0].Recency, rows[2].Recency)
	}
	if rows[0].Recency > 1_000_000 {
		t.Errorf("recency %d looks like a timestamp, want a list index", rows[0].Recency)
	}
}

func TestRowsDedupByRootNotName(t *testing.T) {
	// Same leaf under two parents: two projects that happen to share a session
	// name. Both stay; the picker resolves the name collision at connect time.
	rows := Rows([]string{pfx + "/one/proj", pfx + "/two/proj", pfx + "/one/proj"})
	if len(rows) != 2 {
		t.Fatalf("Rows = %d rows, want 2 (one per root)", len(rows))
	}
	if rows[0].Path != pfx+"/one/proj" || rows[1].Path != pfx+"/two/proj" {
		t.Errorf("paths = %q, %q", rows[0].Path, rows[1].Path)
	}
}

func TestRowsDedupByPath(t *testing.T) {
	rows := Rows([]string{pfx + "/dup", pfx + "/dup/", pfx + "/./dup"})
	if len(rows) != 1 {
		t.Fatalf("Rows = %d rows, want 1 (cleaned-path dedup)", len(rows))
	}
}

func TestRowsShape(t *testing.T) {
	rows := Rows([]string{pfx + "/alpha"})
	if len(rows) != 1 {
		t.Fatalf("Rows = %d rows, want 1", len(rows))
	}
	r := rows[0]
	if r.Name != "alpha" {
		t.Errorf("Name = %q, want alpha", r.Name)
	}
	if r.Title != "[Zoxide] alpha" {
		t.Errorf("Title = %q, want [Zoxide] alpha", r.Title)
	}
	if r.Path != pfx+"/alpha" {
		t.Errorf("Path = %q, want the project root", r.Path)
	}
}

func TestRowsEmpty(t *testing.T) {
	if got := Rows(nil); len(got) != 0 {
		t.Errorf("Rows(nil) = %d rows, want 0", len(got))
	}
}

func TestSplitLines(t *testing.T) {
	got := SplitLines("  /a  \n\n/b\n\t/c\t\n")
	want := []string{"/a", "/b", "/c"}
	if len(got) != len(want) {
		t.Fatalf("SplitLines = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SplitLines[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestSignature(t *testing.T) {
	a := []string{"/x", "/y", "/z"}
	if Signature(a) != Signature([]string{"/x", "/y", "/z"}) {
		t.Error("same list gave different signatures")
	}
	// Order is part of the identity: Rows derives Recency from position, so a
	// reordered list is a genuinely different result.
	if Signature(a) == Signature([]string{"/y", "/x", "/z"}) {
		t.Error("reordered list gave the same signature")
	}
	if Signature(a) == Signature([]string{"/x", "/y"}) {
		t.Error("shorter list gave the same signature")
	}
	if Signature(nil) != Signature([]string{}) {
		t.Error("nil and empty disagree")
	}
	// Must not be confusable by concatenation ("/a"+"/b" vs "/a/b").
	if Signature([]string{"/a", "/b"}) == Signature([]string{"/a/b"}) {
		t.Error("delimiter collision")
	}
}
