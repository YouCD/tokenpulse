package server

import (
	"encoding/json"
	"testing"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// TestRecheckMergeArchivesArtifactRefs pins the forensic-audit trail across a
// re-measure merge: the old request rows are deleted when the recheck's rows
// are reparented onto the source point, so the revision archive must carry
// their artifact references — otherwise the pre-recheck payload blobs and
// response records survive on disk with no DB trail pointing at them.
func TestRecheckMergeArchivesArtifactRefs(t *testing.T) {
	server := setupTestServer(t)
	if err := database.DB.AutoMigrate(
		&database.BenchmarkPoint{},
		&database.BenchmarkRequest{},
		&database.PointRevision{},
		&database.BenchmarkPayload{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Original run: one point with one request carrying artifact refs.
	if err := database.DB.Create(&database.BenchmarkRun{RunID: "merge-orig", Status: "done"}).Error; err != nil {
		t.Fatal(err)
	}
	origPoint := database.BenchmarkPoint{
		RunID: "merge-orig", Model: "m", Scenario: "code", Ctx: 4096, Conc: 1, Rep: 0, PromptTokens: 100,
	}
	if err := database.SavePoint(&origPoint); err != nil {
		t.Fatal(err)
	}
	oldReq := database.BenchmarkRequest{
		PointID: origPoint.ID, RunID: "merge-orig", ReqI: 0,
		PayloadSHA256: "old-sha-aaa", ResponsePath: "responses/merge-orig/code_4096_c1_rep0_r0.json.zst",
	}
	if err := database.SaveRequest(&oldReq); err != nil {
		t.Fatal(err)
	}

	// Recheck run: same tier, new measurement + new artifact refs.
	if err := database.DB.Create(&database.BenchmarkRun{RunID: "merge-rc", Status: "done"}).Error; err != nil {
		t.Fatal(err)
	}
	rcPoint := database.BenchmarkPoint{
		RunID: "merge-rc", Model: "m", Scenario: "code", Ctx: 4096, Conc: 1, Rep: 0, PromptTokens: 200,
	}
	if err := database.SavePoint(&rcPoint); err != nil {
		t.Fatal(err)
	}
	rcReq := database.BenchmarkRequest{
		PointID: rcPoint.ID, RunID: "merge-rc", ReqI: 0,
		PayloadSHA256: "new-sha-bbb", ResponsePath: "responses/merge-rc/code_4096_c1_rep0_r0.json.zst",
	}
	if err := database.SaveRequest(&rcReq); err != nil {
		t.Fatal(err)
	}

	server.mergeRecheckIntoOriginal(&bench.RecheckMeta{
		RunID:   "merge-orig",
		Targets: []bench.RecheckTarget{{Scenario: "code", Ctx: 4096}},
	}, "merge-rc")

	// 1) The revision archive carries the old artifact refs.
	var rev database.PointRevision
	if err := database.DB.Where("run_id = ? AND point_id = ?", "merge-orig", origPoint.ID).
		First(&rev).Error; err != nil {
		t.Fatalf("revision not archived: %v", err)
	}
	if rev.Note != "merge-rc" {
		t.Errorf("revision note = %q, want merge-rc", rev.Note)
	}
	var prev map[string]any
	if err := json.Unmarshal([]byte(rev.PrevJSON), &prev); err != nil {
		t.Fatal(err)
	}
	prevReqs, ok := prev["prev_reqs"].([]any)
	if !ok || len(prevReqs) != 1 {
		t.Fatalf("prev_reqs missing/wrong: %v", prev["prev_reqs"])
	}
	r0, _ := prevReqs[0].(map[string]any)
	if r0["payload_sha256"] != "old-sha-aaa" ||
		r0["response_path"] != "responses/merge-orig/code_4096_c1_rep0_r0.json.zst" {
		t.Errorf("archived refs = %v", r0)
	}

	// 2) Old request rows are gone; the recheck's rows reparented under the orig run.
	got, err := database.GetRequests(origPoint.ID)
	if err != nil || len(got) != 1 {
		t.Fatalf("requests after merge = %d (err %v), want 1", len(got), err)
	}
	if got[0].PayloadSHA256 != "new-sha-bbb" ||
		got[0].ResponsePath != "responses/merge-rc/code_4096_c1_rep0_r0.json.zst" {
		t.Errorf("reparented refs = %q / %q", got[0].PayloadSHA256, got[0].ResponsePath)
	}
	if got[0].RunID != "merge-orig" {
		t.Errorf("reparented run_id = %q, want merge-orig", got[0].RunID)
	}

	// 3) The point itself took the recheck's measurement.
	var p database.BenchmarkPoint
	if err := database.DB.First(&p, origPoint.ID).Error; err != nil {
		t.Fatal(err)
	}
	if p.PromptTokens != 200 || p.Revision != 1 {
		t.Errorf("merged point = %+v", p)
	}
}
