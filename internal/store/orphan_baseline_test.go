package store

import (
	"testing"

	"github.com/fm39hz/gotomux/internal/model"
)

func startJournal(t *testing.T, st *Store, id string, baseline *model.Session) {
	t.Helper()
	journal := model.ReconcileJournal{ID: id, SessionKey: baseline.LogicalID, SessionLogicalID: baseline.LogicalID, SessionName: baseline.Name, Policy: "preserve", PlanJSON: `{}`}
	if err := st.StartReconcile(journal); err != nil {
		t.Fatal(err)
	}
}

func requireJournalStatus(t *testing.T, st *Store, id string, want model.ReconcileJournalStatus) {
	t.Helper()
	got, err := st.GetReconcile(id)
	if err != nil || got == nil || got.Status != want {
		t.Fatalf("journal %s: got %+v %v, want status %s", id, got, err, want)
	}
}

func TestDeletePresetRemovesItsBaselineAndAbortsJournal(t *testing.T) {
	st := isolatedStore(t)
	frozen := identifiedBaseline("deleted", 10)
	if _, _, err := st.SaveFreezeWithBaseline(frozen, frozen, "shape-del", "del-key", `{}`, false); err != nil {
		t.Fatal(err)
	}
	other := identifiedBaseline("kept", 20)
	if err := st.SaveBaseline(other); err != nil {
		t.Fatal(err)
	}
	startJournal(t, st, "deleted-plan", frozen)
	startJournal(t, st, "kept-plan", other)

	if err := st.Delete(frozen.Name); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetBaseline(frozen.Name); err != nil || got != nil {
		t.Fatalf("baseline outlived its preset: %+v %v", got, err)
	}
	if got, err := st.GetBaselineByLogicalID(frozen.LogicalID); err != nil || got != nil {
		t.Fatalf("baseline outlived its preset by logical ID: %+v %v", got, err)
	}
	requireJournalStatus(t, st, "deleted-plan", model.JournalAborted)
	if got, err := st.GetBaseline(other.Name); err != nil || got == nil {
		t.Fatalf("unrelated baseline removed: %+v %v", got, err)
	}
	requireJournalStatus(t, st, "kept-plan", model.JournalPlanned)
}

func TestDeletePresetFollowsRenamedBaselineByLogicalID(t *testing.T) {
	st := isolatedStore(t)
	frozen := identifiedBaseline("before", 30)
	if _, _, err := st.SaveFreezeWithBaseline(frozen, frozen, "shape-ren", "ren-key", `{}`, false); err != nil {
		t.Fatal(err)
	}
	renamed := identifiedBaseline("after", 30)
	if err := st.SaveBaseline(renamed); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(frozen.Name); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetBaselineByLogicalID(frozen.LogicalID); err != nil || got != nil {
		t.Fatalf("renamed baseline of a deleted preset survived: %+v %v", got, err)
	}
}

func TestSaveReplacementBaselineTakesOverOrphan(t *testing.T) {
	st := isolatedStore(t)
	orphan := identifiedBaseline("orphan", 40)
	if err := st.SaveBaseline(orphan); err != nil {
		t.Fatal(err)
	}
	startJournal(t, st, "orphan-plan", orphan)
	fresh := identifiedBaseline("orphan", 50)

	if err := st.SaveReplacementBaseline(fresh, orphan.LogicalID); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetBaseline("orphan")
	if err != nil || got == nil || got.LogicalID != fresh.LogicalID {
		t.Fatalf("orphan not replaced: %+v %v", got, err)
	}
	if old, err := st.GetBaselineByLogicalID(orphan.LogicalID); err != nil || old != nil {
		t.Fatalf("orphan identity still resolvable: %+v %v", old, err)
	}
	requireJournalStatus(t, st, "orphan-plan", model.JournalAborted)
}

func TestSaveReplacementBaselineRefusesOwnedOrChangedName(t *testing.T) {
	st := isolatedStore(t)
	owned := identifiedBaseline("owned", 60)
	if _, _, err := st.SaveFreezeWithBaseline(owned, owned, "shape-own", "own-key", `{}`, false); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveReplacementBaseline(identifiedBaseline("owned", 70), owned.LogicalID); err == nil {
		t.Fatal("replacement overwrote a baseline whose preset exists")
	}

	orphan := identifiedBaseline("raced", 80)
	if err := st.SaveBaseline(orphan); err != nil {
		t.Fatal(err)
	}
	stale := identifiedBaseline("stale", 90).LogicalID
	if err := st.SaveReplacementBaseline(identifiedBaseline("raced", 100), stale); err == nil {
		t.Fatal("replacement ignored a concurrently changed baseline")
	}
	if got, _ := st.GetBaseline("raced"); got == nil || got.LogicalID != orphan.LogicalID {
		t.Fatalf("refused replacement still changed the baseline: %+v", got)
	}
}
