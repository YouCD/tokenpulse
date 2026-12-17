package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"tokenpulse/internal/bench"
	"tokenpulse/internal/database"
)

// Forensic artifact endpoints (see bench/payload_store.go): serve one
// request's exact wire body and assembled response record, addressed by the
// run/point tuple the frontend already has (reqs carry scenario/ctx/conc/rep;
// req_i is the per-request index). Bodies come back decompressed as raw JSON —
// `curl <endpoint> | <gateway>` replays the request byte-identically.
//
// Re-measure history: a merged recheck replaces the point's request rows, so
// the live rows only reference the LATEST measurement. The superseded
// measurement's artifact references are archived in point_revisions
// (PrevJSON.prev_reqs); passing revision=N to the artifact endpoints (or
// listing them via /point-revisions) reaches those archived references.

// parsePointTuple reads the scenario/ctx/conc/rep tuple shared by the
// point-level endpoints; it 400s on anything missing or non-numeric.
func parsePointTuple(c *gin.Context) (scenario string, ctxTier, conc, rep int, ok bool) {
	scenario = c.Query("scenario")
	ctxTier, e1 := strconv.Atoi(c.Query("ctx"))
	conc, e2 := strconv.Atoi(c.Query("conc"))
	rep, e3 := strconv.Atoi(c.Query("rep"))
	if scenario == "" || e1 != nil || e2 != nil || e3 != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query params scenario, ctx, conc, rep are required"})
		return "", 0, 0, 0, false
	}
	return scenario, ctxTier, conc, rep, true
}

// parseReqTuple adds the per-request index on top of the point tuple.
func parseReqTuple(c *gin.Context) (scenario string, ctxTier, conc, rep, reqI int, ok bool) {
	scenario, ctxTier, conc, rep, ok = parsePointTuple(c)
	if !ok {
		return
	}
	reqI, err := strconv.Atoi(c.Query("req_i"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "query param req_i is required"})
		return "", 0, 0, 0, 0, false
	}
	return scenario, ctxTier, conc, rep, reqI, true
}

// resolvePoint finds the point row for a run/point tuple. Runs hold a handful
// of points, so an in-memory scan beats a new compound-key query.
func resolvePoint(runID string, scenario string, ctxTier, conc, rep int) (database.BenchmarkPoint, bool) {
	points, err := database.GetPoints(runID)
	if err != nil {
		return database.BenchmarkPoint{}, false
	}
	for _, p := range points {
		if p.Scenario == scenario && p.Ctx == ctxTier && p.Conc == conc && p.Rep == rep {
			return p, true
		}
	}
	return database.BenchmarkPoint{}, false
}

// resolveRequestRow finds the request row for a run/point tuple.
func resolveRequestRow(runID string, scenario string, ctxTier, conc, rep, reqI int) (database.BenchmarkRequest, bool) {
	point, ok := resolvePoint(runID, scenario, ctxTier, conc, rep)
	if !ok {
		return database.BenchmarkRequest{}, false
	}
	reqs, err := database.GetRequests(point.ID)
	if err != nil {
		return database.BenchmarkRequest{}, false
	}
	for _, r := range reqs {
		if r.ReqI == reqI {
			return r, true
		}
	}
	return database.BenchmarkRequest{}, false
}

// liveArtifactRefs resolves one request's forensic-artifact references from a
// RUNNING run's in-memory results. The blobs are already on disk (written per
// request as it completes, see bench.storeArtifacts), but the point/request
// DB rows only land when the run settles (persistRunPoints), so the
// DB-backed lookup would 404 mid-run even though the artifact exists and the
// SSE point events already carry its references to the frontend. ok=false
// when the run is not active in this process (completed runs fall through to
// the database) or the tuple is unknown.
func (s *Server) liveArtifactRefs(runID, scenario string, ctxTier, conc, rep, reqI int) (sha, rel string, ok bool) {
	s.mu.RLock()
	runner := s.runners[runID]
	s.mu.RUnlock()
	if runner == nil {
		return "", "", false
	}
	res := runner.Results()
	for i := range res.Points {
		p := &res.Points[i]
		if p.Scenario != scenario || p.Ctx != ctxTier || p.Conc != conc || p.Rep != rep {
			continue
		}
		for _, r := range p.Reqs {
			if r != nil && r.ReqI == reqI {
				return r.PayloadSHA256, r.ResponsePath, true
			}
		}
		return "", "", false
	}
	return "", "", false
}

// revisionRefs are one superseded measurement's archived artifact references
// (point_revisions.PrevJSON.prev_reqs — written by the recheck merge since
// the artifact-archive landed; merges before that archived no refs).
type revisionRefs struct {
	ReqI          int    `json:"req_i"`
	PayloadSHA256 string `json:"payload_sha256"`
	ResponsePath  string `json:"response_path"`
}

// artifactRefsFor resolves one request's forensic-artifact references.
// revision <= 0 reads the live request row (the latest measurement); a
// running run is served from its in-memory results first (the DB rows do not
// exist until the run settles); revision > 0 reads the references archived
// under that point's supersession record — the state before revision N was
// written (the PointRevision whose Revision == N). ok=false when nothing
// matches (unknown tuple, missing row, or a revision archived before artifact
// refs existed).
func (s *Server) artifactRefsFor(runID, scenario string, ctxTier, conc, rep, reqI, revision int) (sha, rel string, ok bool) {
	if revision <= 0 {
		if sha, rel, ok := s.liveArtifactRefs(runID, scenario, ctxTier, conc, rep, reqI); ok {
			return sha, rel, true
		}
		row, found := resolveRequestRow(runID, scenario, ctxTier, conc, rep, reqI)
		if !found {
			return "", "", false
		}
		return row.PayloadSHA256, row.ResponsePath, true
	}
	point, found := resolvePoint(runID, scenario, ctxTier, conc, rep)
	if !found {
		return "", "", false
	}
	revs, err := database.GetPointRevisions(point.ID)
	if err != nil {
		return "", "", false
	}
	for _, r := range revs {
		if r.Revision != revision {
			continue
		}
		var prev struct {
			PrevReqs []revisionRefs `json:"prev_reqs"`
		}
		if json.Unmarshal([]byte(r.PrevJSON), &prev) != nil {
			return "", "", false
		}
		for _, pr := range prev.PrevReqs {
			if pr.ReqI == reqI {
				return pr.PayloadSHA256, pr.ResponsePath, true
			}
		}
		return "", "", false
	}
	return "", "", false
}

// handleRequestPayload serves the decompressed wire body of one request.
// Optional revision=N serves the body archived under that point's revision N
// (a superseded measurement) instead of the live row.
func (s *Server) handleRequestPayload(c *gin.Context) {
	runID := c.Param("run_id")
	scenario, ctxTier, conc, rep, reqI, ok := parseReqTuple(c)
	if !ok {
		return
	}
	revision, _ := strconv.Atoi(c.Query("revision")) // absent/invalid = live row
	sha, _, found := s.artifactRefsFor(runID, scenario, ctxTier, conc, rep, reqI, revision)
	if !found || sha == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "no payload artifact for this request/revision"})
		return
	}
	data, err := bench.ReadZstdFile(bench.PayloadBlobPath(s.dataDir, sha))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("payload blob missing: %v", err)})
		return
	}
	c.Header("X-Payload-Sha256", sha)
	c.Header("X-Payload-Bytes", strconv.Itoa(len(data)))
	c.Data(http.StatusOK, "application/json", data)
}

// handleRequestResponse serves the decompressed response record of one
// request: {content, reasoning_content, finish_reason, usage} — or the error
// shape for non-200 sends. Optional revision=N reaches a superseded
// measurement's archived record (see handleRequestPayload).
func (s *Server) handleRequestResponse(c *gin.Context) {
	runID := c.Param("run_id")
	scenario, ctxTier, conc, rep, reqI, ok := parseReqTuple(c)
	if !ok {
		return
	}
	revision, _ := strconv.Atoi(c.Query("revision"))
	_, rel, found := s.artifactRefsFor(runID, scenario, ctxTier, conc, rep, reqI, revision)
	if !found || rel == "" {
		c.JSON(http.StatusNotFound, gin.H{"error": "no response artifact for this request/revision"})
		return
	}
	path, err := safeArtifactPath(s.dataDir, rel)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	data, err := bench.ReadZstdFile(path)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("response artifact missing: %v", err)})
		return
	}
	c.Data(http.StatusOK, "application/json", data)
}

// handlePointRevisions lists a point's superseded-measurement history: one
// entry per re-measure merge, oldest first. Each entry carries the archived
// point metrics (parsed PrevJSON — includes prev_reqs with the old artifact
// references for merges made after artifact archiving landed) and the id of
// the re-measure run that overwrote it. Feed revision=N from an entry to the
// artifact endpoints to download exactly that measurement's forensics.
func (s *Server) handlePointRevisions(c *gin.Context) {
	runID := c.Param("run_id")
	scenario, ctxTier, conc, rep, ok := parsePointTuple(c)
	if !ok {
		return
	}
	point, ok := resolvePoint(runID, scenario, ctxTier, conc, rep)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "point not found"})
		return
	}
	revs, err := database.GetPointRevisions(point.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("query revisions: %v", err)})
		return
	}
	type revisionEntry struct {
		Revision int            `json:"revision"`
		Note     string         `json:"note"`
		At       time.Time      `json:"at"`
		Prev     map[string]any `json:"prev"`
	}
	out := make([]revisionEntry, 0, len(revs))
	for _, r := range revs {
		var prev map[string]any
		if r.PrevJSON != "" {
			_ = json.Unmarshal([]byte(r.PrevJSON), &prev)
		}
		out = append(out, revisionEntry{Revision: r.Revision, Note: r.Note, At: r.CreatedAt, Prev: prev})
	}
	c.JSON(http.StatusOK, gin.H{"revisions": out, "current_revision": point.Revision})
}

// safeArtifactPath joins a DB-stored artifact-root-relative path under root,
// refusing absolute paths and anything that escapes the root. The column is
// written by this server, but a poisoned or hand-edited DB must not become a
// file-read primitive.
// errInvalidArtifactPath / errArtifactPathEscape are the static sentinels for
// safeArtifactPath rejections (the offending path travels as wrapped context).
var (
	errInvalidArtifactPath = errors.New("invalid artifact path")
	errArtifactPathEscape  = errors.New("artifact path escapes the data directory")
)

func safeArtifactPath(root, rel string) (string, error) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: %q", errInvalidArtifactPath, rel)
	}
	p := filepath.Join(root, filepath.Clean(rel))
	if !strings.HasPrefix(p, filepath.Clean(root)+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", errArtifactPathEscape, rel)
	}
	return p, nil
}
