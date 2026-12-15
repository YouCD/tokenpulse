package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// seedRequestArtifacts writes one request's payload blob + response record
// under the server's (temp) data dir and persists the referencing row.
func seedRequestArtifacts(t *testing.T, server *Server, runID string) {
	t.Helper()
	if err := database.DB.Create(&database.BenchmarkRun{RunID: runID, Status: "done"}).Error; err != nil {
		t.Fatalf("create run: %v", err)
	}
	point := database.BenchmarkPoint{
		RunID: runID, Model: "m", Scenario: "code", Ctx: 4096, Conc: 1, Rep: 0,
	}
	if err := database.SavePoint(&point); err != nil {
		t.Fatalf("save point: %v", err)
	}
	store := bench.NewArtifactStore(server.dataDir, runID)
	sha, ok := store.StorePayload([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	if !ok {
		t.Fatal("seed payload write failed")
	}
	rel, ok := store.StoreResponse(bench.ResponseName("code", 4096, 1, 0, 0),
		bench.ResponseRecord{Content: "hello", FinishReason: "stop"})
	if !ok {
		t.Fatal("seed response write failed")
	}
	row := database.BenchmarkRequest{
		PointID: point.ID, RunID: runID, ReqI: 0,
		PayloadSHA256: sha, ResponsePath: rel,
	}
	if err := database.SaveRequest(&row); err != nil {
		t.Fatalf("save request: %v", err)
	}
}

func getArtifact(t *testing.T, server *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	server.router.ServeHTTP(w, req)
	return w
}

func TestRequestArtifactEndpoints(t *testing.T) {
	server := setupTestServer(t)
	server.dataDir = t.TempDir()
	// setupTestDB only migrates the run/provider tables; the artifact
	// endpoints need the point/request/payload tables too.
	if err := database.DB.AutoMigrate(
		&database.BenchmarkPoint{},
		&database.BenchmarkRequest{},
		&database.BenchmarkPayload{},
	); err != nil {
		t.Fatalf("migrate artifact tables: %v", err)
	}
	seedRequestArtifacts(t, server, "art-endpoint-1")

	// Payload endpoint: decompressed wire body + identity headers.
	w := getArtifact(t, server, "/api/runs/art-endpoint-1/request-payload?scenario=code&ctx=4096&conc=1&rep=0&req_i=0")
	if w.Code != http.StatusOK {
		t.Fatalf("payload: want 200, got %d: %s", w.Code, w.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("payload is not valid JSON: %v", err)
	}
	if payload["model"] != "m" {
		t.Errorf("payload = %v", payload)
	}
	if w.Header().Get("X-Payload-Sha256") == "" || w.Header().Get("X-Payload-Bytes") == "" {
		t.Errorf("identity headers missing: %v", w.Header())
	}

	// Response endpoint: the assembled record.
	w = getArtifact(t, server, "/api/runs/art-endpoint-1/request-response?scenario=code&ctx=4096&conc=1&rep=0&req_i=0")
	if w.Code != http.StatusOK {
		t.Fatalf("response: want 200, got %d: %s", w.Code, w.Body.String())
	}
	var rec bench.ResponseRecord
	if err := json.Unmarshal(w.Body.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Content != "hello" || rec.FinishReason != "stop" {
		t.Errorf("record = %+v", rec)
	}

	// Unknown tuple -> 404.
	w = getArtifact(t, server, "/api/runs/art-endpoint-1/request-payload?scenario=nope&ctx=4096&conc=1&rep=0&req_i=0")
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown tuple: want 404, got %d", w.Code)
	}

	// Missing query params -> 400.
	w = getArtifact(t, server, "/api/runs/art-endpoint-1/request-payload?scenario=code")
	if w.Code != http.StatusBadRequest {
		t.Errorf("bad query: want 400, got %d", w.Code)
	}

	// Existing request without artifacts recorded -> 404 with a clear reason.
	point2 := database.BenchmarkPoint{
		RunID: "art-endpoint-1", Model: "m", Scenario: "creative", Ctx: 512, Conc: 1, Rep: 0,
	}
	if err := database.SavePoint(&point2); err != nil {
		t.Fatal(err)
	}
	if err := database.SaveRequest(&database.BenchmarkRequest{
		PointID: point2.ID, RunID: "art-endpoint-1", ReqI: 0,
	}); err != nil {
		t.Fatal(err)
	}
	w = getArtifact(t, server, "/api/runs/art-endpoint-1/request-payload?scenario=creative&ctx=512&conc=1&rep=0&req_i=0")
	if w.Code != http.StatusNotFound {
		t.Errorf("no artifacts: want 404, got %d: %s", w.Code, w.Body.String())
	}
}

// TestPointRevisionArtifactServing covers the re-measure history path: the
// superseded measurement's artifact references live in point_revisions
// (PrevJSON.prev_reqs); the revision list endpoint exposes them, and the
// artifact endpoints serve exactly those blobs with revision=N.
func TestPointRevisionArtifactServing(t *testing.T) {
	server := setupTestServer(t)
	server.dataDir = t.TempDir()
	if err := database.DB.AutoMigrate(
		&database.BenchmarkPoint{},
		&database.BenchmarkRequest{},
		&database.BenchmarkPayload{},
		&database.PointRevision{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const runID = "rev-art-1"
	if err := database.DB.Create(&database.BenchmarkRun{RunID: runID, Status: "done"}).Error; err != nil {
		t.Fatal(err)
	}
	point := database.BenchmarkPoint{
		RunID: runID, Model: "m", Scenario: "code", Ctx: 4096, Conc: 1, Rep: 0,
	}
	if err := database.SavePoint(&point); err != nil {
		t.Fatal(err)
	}

	// The OLD measurement's artifacts (what revision 1 archives).
	store := bench.NewArtifactStore(server.dataDir, "old-run")
	oldSha, ok := store.StorePayload([]byte(`{"model":"m","generation":"old"}`))
	if !ok {
		t.Fatal("seed old payload")
	}
	oldRel, ok := store.StoreResponse("code_4096_c1_rep0_r0", bench.ResponseRecord{
		Content: "OLD CONTENT", FinishReason: "stop",
	})
	if !ok {
		t.Fatal("seed old response")
	}
	// The LIVE measurement's artifacts (what the current row references).
	newSha, ok := store.StorePayload([]byte(`{"model":"m","generation":"new"}`))
	if !ok {
		t.Fatal("seed new payload")
	}

	if err := database.SaveRequest(&database.BenchmarkRequest{
		PointID: point.ID, RunID: runID, ReqI: 0,
		PayloadSHA256: newSha, ResponsePath: "responses/old-run/code_4096_c1_rep0_r0.json.zst",
	}); err != nil {
		t.Fatal(err)
	}
	prevJSON, err := json.Marshal(map[string]any{
		"all_ok": true,
		"prev_reqs": []map[string]any{
			{"req_i": 0, "payload_sha256": oldSha, "response_path": oldRel},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.SavePointRevision(&database.PointRevision{
		RunID: runID, PointID: point.ID, Revision: 1,
		PrevJSON: string(prevJSON), Note: "recheck-run-x",
	}); err != nil {
		t.Fatal(err)
	}
	// Bump the point's revision so the live state reads as "one recheck in".
	point.Revision = 1
	if err := database.SavePoint(&point); err != nil {
		t.Fatal(err)
	}

	base := "/api/runs/" + runID + "/point-revisions?scenario=code&ctx=4096&conc=1&rep=0"

	// 1) Revision list: one entry, archived refs visible.
	w := getArtifact(t, server, base)
	if w.Code != http.StatusOK {
		t.Fatalf("revisions: want 200, got %d: %s", w.Code, w.Body.String())
	}
	var list struct {
		Revisions []struct {
			Revision int            `json:"revision"`
			Note     string         `json:"note"`
			Prev     map[string]any `json:"prev"`
		} `json:"revisions"`
		CurrentRevision int `json:"current_revision"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.CurrentRevision != 1 || len(list.Revisions) != 1 {
		t.Fatalf("list = %+v", list)
	}
	if list.Revisions[0].Revision != 1 || list.Revisions[0].Note != "recheck-run-x" {
		t.Errorf("entry = %+v", list.Revisions[0])
	}
	prevReqs, ok := list.Revisions[0].Prev["prev_reqs"].([]any)
	if !ok || len(prevReqs) != 1 {
		t.Fatalf("prev_reqs missing: %v", list.Revisions[0].Prev)
	}

	// 2) revision=1 serves the OLD artifacts; no revision serves the LIVE one.
	artBase := "/api/runs/" + runID + "/request-payload?scenario=code&ctx=4096&conc=1&rep=0&req_i=0"
	w = getArtifact(t, server, artBase+"&revision=1")
	if w.Code != http.StatusOK {
		t.Fatalf("old payload: want 200, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Payload-Sha256") != oldSha {
		t.Errorf("old payload sha = %q, want %q", w.Header().Get("X-Payload-Sha256"), oldSha)
	}
	if !strings.Contains(string(w.Body.Bytes()), "old") {
		t.Errorf("old payload body = %s", w.Body.String())
	}
	w = getArtifact(t, server, artBase)
	if w.Code != http.StatusOK || w.Header().Get("X-Payload-Sha256") != newSha {
		t.Errorf("live payload: %d sha=%q", w.Code, w.Header().Get("X-Payload-Sha256"))
	}

	// 3) Response record follows the same revision semantics.
	respBase := "/api/runs/" + runID + "/request-response?scenario=code&ctx=4096&conc=1&rep=0&req_i=0"
	w = getArtifact(t, server, respBase+"&revision=1")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "OLD CONTENT") {
		t.Errorf("old response: %d body=%s", w.Code, w.Body.String())
	}

	// 4) Unknown revision -> 404.
	w = getArtifact(t, server, artBase+"&revision=99")
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown revision: want 404, got %d", w.Code)
	}

	// 5) Unknown point tuple -> 404 on the revisions endpoint too.
	w = getArtifact(t, server, "/api/runs/"+runID+"/point-revisions?scenario=nope&ctx=1&conc=1&rep=0")
	if w.Code != http.StatusNotFound {
		t.Errorf("unknown tuple: want 404, got %d", w.Code)
	}
}

func TestSafeArtifactPath(t *testing.T) {
	root := "/data"
	if _, err := safeArtifactPath(root, "responses/r1/x.json.zst"); err != nil {
		t.Errorf("valid relative path rejected: %v", err)
	}
	for _, bad := range []string{"", "/etc/passwd", "../escape", "responses/../../etc/passwd"} {
		if _, err := safeArtifactPath(root, bad); err == nil {
			t.Errorf("path %q should be rejected", bad)
		}
	}
}

// fetchGatewayFingerprint fingerprints a reachable gateway and degrades
// silently on unreachable/missing endpoints.
func TestFetchGatewayFingerprint(t *testing.T) {
	propsBody := `{"model_path":"q4.bin","n_ctx":16384}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/props":
			_, _ = w.Write([]byte(propsBody))
		case "/version":
			_, _ = w.Write([]byte(`{"version":"b4521"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	attrs := fetchGatewayFingerprint(srv.URL + "/v1")
	sum := sha256.Sum256([]byte(propsBody))
	if attrs["gateway.props_sha256"] != hex.EncodeToString(sum[:])[:16] {
		t.Errorf("props sha = %q, want %q", attrs["gateway.props_sha256"], hex.EncodeToString(sum[:])[:16])
	}
	if len(attrs["gateway.version_sha256"]) != 16 {
		t.Errorf("version sha = %q", attrs["gateway.version_sha256"])
	}

	// Unreachable gateway: empty attributes, no panic, no hang past timeout.
	if attrs := fetchGatewayFingerprint("http://127.0.0.1:1/v1"); len(attrs) != 0 {
		t.Errorf("unreachable gateway attrs = %v, want empty", attrs)
	}
}

// The gateway fingerprint attributes written at run start must survive a user
// meta edit (the annotate endpoint replaces the user-visible table wholesale).
func TestAnnotatePreservesGatewayFingerprint(t *testing.T) {
	server := setupTestServer(t)
	insertMetaRun(t, "art-meta-1", `{"gateway.props_sha256":"abc123","gateway.version_sha256":"def456"}`)

	w := putAnnotate(t, server, "art-meta-1", map[string]any{
		"model_id": "m1",
		"note":     "",
		"meta":     map[string]string{"engine": "vLLM"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("annotate: want 200, got %d: %s", w.Code, w.Body.String())
	}

	run, err := database.GetRun("art-meta-1")
	if err != nil {
		t.Fatal(err)
	}
	meta := database.ParseMetaJSON(run.Meta)
	if meta["engine"] != "vLLM" {
		t.Errorf("user meta lost: %v", meta)
	}
	if meta["gateway.props_sha256"] != "abc123" || meta["gateway.version_sha256"] != "def456" {
		t.Errorf("gateway fingerprint lost: %v", meta)
	}
}
