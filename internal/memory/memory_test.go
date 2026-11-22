package memory

import (
	"path/filepath"
	"testing"
)

func TestMemoryStoreAddAndSearch(t *testing.T) {
	st := New(filepath.Join(t.TempDir(), "memory.json"))
	n, err := st.Add("Go style", "Prefer table-driven tests", []string{"go", "testing"})
	if err != nil {
		t.Fatalf("Add failed: %v", err)
	}
	if n.ID == "" {
		t.Fatalf("expected non-empty ID")
	}

	hits, err := st.Search("table-driven")
	if err != nil || len(hits) != 1 {
		t.Fatalf("Search failed: hits=%d err=%v", len(hits), err)
	}
	tagHits, err := st.Search("testing")
	if err != nil || len(tagHits) != 1 {
		t.Fatalf("tag Search failed: hits=%d err=%v", len(tagHits), err)
	}
}
