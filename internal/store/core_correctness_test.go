package store

import (
	"testing"

	"github.com/fm39hz/gotomux/internal/model"
)

// An edit that renames a preset and moves its cwd keeps the logical and slot
// identities, which are unique across presets; the old row used to be deleted
// only after the insert, so the save failed on the unique index.
func TestRecipeRevisionRenamesAcrossCwd(t *testing.T) {
	st := isolatedStore(t)
	p := identifiedBaseline("before", 200)
	if err := st.Save(p); err != nil {
		t.Fatal(err)
	}
	revised := model.RecipeFromSession(*p)
	revised.Name, revised.Cwd = "after", "/elsewhere"
	if err := st.SaveRecipeRevision(revised, "before"); err != nil {
		t.Fatalf("rename with cwd change: %v", err)
	}
	if got, err := st.GetRecipe("after"); err != nil || got.LogicalID != p.LogicalID || got.Cwd != "/elsewhere" {
		t.Fatalf("renamed recipe: %+v %v", got, err)
	}
	if names, _ := st.ListNames(); len(names) != 1 {
		t.Fatalf("old row survived the rename: %v", names)
	}
}

// Merging a duplicate shape id into the row that owns its key must repoint
// sticky and remove the duplicate together.
func TestUpsertShapeByIDMergesDuplicateAndRepointsSticky(t *testing.T) {
	st := isolatedStore(t)
	if err := st.UpsertShapeByID("shape-owner", "key-1", `{"v":1}`); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertShapeByID("shape-dup", "key-2", `{"v":0}`); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSticky("shape-dup"); err != nil {
		t.Fatal(err)
	}
	// The duplicate is re-keyed to the owner's essence: it must fold into it.
	if err := st.UpsertShapeByID("shape-dup", "key-1", `{"v":2}`); err != nil {
		t.Fatal(err)
	}
	if got := st.StickyID(); got != "shape-owner" {
		t.Fatalf("sticky not repointed: %q", got)
	}
	if _, ok := st.GetShape("shape-dup"); ok {
		t.Fatal("duplicate shape survived the merge")
	}
	if body, ok := st.GetShape("shape-owner"); !ok || body != `{"v":2}` {
		t.Fatalf("owner body not updated: %q %v", body, ok)
	}
}
