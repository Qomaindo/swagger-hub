package service

import (
	"testing"

	"swagger-hub/internal/model"
)

func TestKeepEdited(t *testing.T) {
	existing := []model.Endpoint{
		{ID: 1, Method: "GET", Path: "/a", Summary: "old a", SourceKey: "GET /a"},
		// Edited, including its path; still matched through its source key.
		{ID: 2, Method: "GET", Path: "/b/v2", Summary: "my b", SourceKey: "GET /b", Edited: true},
		// Edited, but the file no longer has it: kept at the end.
		{ID: 3, Method: "DELETE", Path: "/gone", Summary: "my gone", SourceKey: "DELETE /gone", Edited: true},
		// Added by hand, and the file now has the same method and path: the hand-made one wins.
		{ID: 4, Method: "POST", Path: "/c", Summary: "my c", Edited: true},
		// Added by hand, unrelated to the file.
		{ID: 5, Method: "GET", Path: "/mine", Summary: "mine", Edited: true},
		// Unedited and missing from the file: dropped.
		{ID: 6, Method: "GET", Path: "/stale", SourceKey: "GET /stale"},
	}
	imported := []model.Endpoint{
		{Method: "GET", Path: "/a", Summary: "new a"},
		{Method: "GET", Path: "/b", Summary: "file b"},
		{Method: "POST", Path: "/c", Summary: "file c"},
		{Method: "GET", Path: "/d", Summary: "new d"},
	}

	got, kept := keepEdited(existing, imported)
	want := []string{"new a", "my b", "my c", "new d", "my gone", "mine"}
	if len(got) != len(want) {
		t.Fatalf("got %d endpoints: %+v", len(got), got)
	}
	for i, s := range want {
		if got[i].Summary != s || got[i].SortOrder != i || got[i].ID != 0 {
			t.Errorf("%d = %q (order %d, id %d), want %q", i, got[i].Summary, got[i].SortOrder, got[i].ID, s)
		}
	}
	if kept != 4 {
		t.Errorf("kept = %d, want 4", kept)
	}
	if got[2].SourceKey != "POST /c" {
		t.Errorf("hand-made endpoint matched by the file should take its key, got %q", got[2].SourceKey)
	}
	if got[1].SourceKey != "GET /b" || got[1].Path != "/b/v2" {
		t.Errorf("edited endpoint changed: %+v", got[1])
	}
}
