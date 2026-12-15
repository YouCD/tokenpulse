package database

import "testing"

// TestRequestArtifactColumnsRoundTrip pins the forensic-artifact references:
// the two columns on benchmark_requests must survive a save/load cycle, and
// the payload index must be idempotent (first writer wins — the blob is
// immutable and shared across runs).
func TestRequestArtifactColumnsRoundTrip(t *testing.T) {
	if _, err := InitDB(t.TempDir(), "info"); err != nil {
		t.Fatalf("init db: %v", err)
	}

	if err := DB.Create(&BenchmarkRun{RunID: "art-rt", Status: "done"}).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}
	point := BenchmarkPoint{
		RunID:    "art-rt",
		Model:    "m",
		Scenario: "code",
		Ctx:      4096,
		Conc:     1,
		Rep:      0,
	}
	if err := SavePoint(&point); err != nil {
		t.Fatalf("save point: %v", err)
	}

	req := BenchmarkRequest{
		PointID:       point.ID,
		RunID:         "art-rt",
		ReqI:          0,
		FinishReason:  "stop",
		Preview:       "const int64_t nb = k / QK_K; …",
		PayloadSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		ResponsePath:  "responses/art-rt/code_4096_c1_rep0_r0.json.zst",
	}
	if err := SaveRequest(&req); err != nil {
		t.Fatalf("save request: %v", err)
	}

	got, err := GetRequests(point.ID)
	if err != nil {
		t.Fatalf("get requests: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("requests = %d, want 1", len(got))
	}
	if got[0].PayloadSHA256 != req.PayloadSHA256 {
		t.Errorf("payload_sha256 = %q, want %q", got[0].PayloadSHA256, req.PayloadSHA256)
	}
	if got[0].ResponsePath != req.ResponsePath {
		t.Errorf("response_path = %q, want %q", got[0].ResponsePath, req.ResponsePath)
	}
	if got[0].Preview != req.Preview {
		t.Errorf("preview = %q, want %q", got[0].Preview, req.Preview)
	}

	// Payload index: idempotent, first writer wins (blob is immutable).
	if err := SavePayload(&BenchmarkPayload{SHA256: req.PayloadSHA256, Path: "p", Bytes: 100}); err != nil {
		t.Fatalf("save payload: %v", err)
	}
	if err := SavePayload(&BenchmarkPayload{SHA256: req.PayloadSHA256, Path: "p2", Bytes: 999}); err != nil {
		t.Fatalf("save payload (dup): %v", err)
	}
	var rows []BenchmarkPayload
	if err := DB.Where("sha256 = ?", req.PayloadSHA256).Find(&rows).Error; err != nil {
		t.Fatalf("query payloads: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("payload rows = %d, want 1 (dedupe)", len(rows))
	}
	if rows[0].Bytes != 100 || rows[0].Path != "p" {
		t.Errorf("first-writer-wins violated: %+v", rows[0])
	}
}
