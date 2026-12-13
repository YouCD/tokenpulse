package database

import (
	"testing"
	"time"
)

// TestDeleteRunCascadeStripsGroupRefs pins the group-reference cleanup:
// deleting a run must also remove its id from every run_groups.run_ids list.
// Left behind, the id is a dangling reference that renders as an invisible
// member in the group filter / manager (the orphan-group symptom).
func TestDeleteRunCascadeStripsGroupRefs(t *testing.T) {
	if _, err := InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}

	if err := DB.Create(&BenchmarkRun{
		RunID:     "r1",
		StartedAt: time.Now(),
		Status:    "completed",
	}).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}
	if err := DB.Create(&RunGroup{
		ID:     "g1",
		Name:   "AA",
		RunIDs: `["r1","r2"]`,
	}).Error; err != nil {
		t.Fatalf("create group: %v", err)
	}

	if err := DeleteRunCascade("r1"); err != nil {
		t.Fatalf("delete cascade: %v", err)
	}

	var got RunGroup
	if err := DB.First(&got, "id = ?", "g1").Error; err != nil {
		t.Fatalf("reload group: %v", err)
	}
	ids := parseJSONStringArray(got.RunIDs)
	if len(ids) != 1 || ids[0] != "r2" {
		t.Fatalf("want group to keep only r2, got %v", ids)
	}

	var runs int64
	DB.Model(&BenchmarkRun{}).Where("run_id = ?", "r1").Count(&runs)
	if runs != 0 {
		t.Fatalf("want run r1 gone, got %d", runs)
	}
}
