package bench

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/youcd/toolkit/log"
)

// Per-request forensic artifacts (2026-12-15, after the code/131072 empty-EOS
// investigation): every benchmark request persists the exact wire body it sent
// (content-addressed, deduplicated across runs) and the assembled response
// record (per send). Without them, post-hoc forensics means re-running the
// whole matrix with temporary dump hooks — exactly the detour that investigation
// had to take.
//
// Format decisions (see /home/ycd/tmp/dsh/128k for the investigation):
//   - the request blob is the RAW wire JSON, no envelope: replayable with
//     `zstd -dc x.json.zst | curl --data-binary @-`, diffable byte-for-byte
//     (key order and float formatting are wire identity), and the sha256 is
//     over the wire bytes so identical sends across runs dedupe to one blob;
//   - the response record is the assembled {content, reasoning_content,
//     finish_reason, usage} — the SSE wire noise (keep-alives, chunk framing)
//     carries no forensic value and per-request timing already lives in the
//     benchmark_requests table;
//   - zstd level 3 (default): one write, occasional read; pure-Go encoder,
//     no cgo, streaming so the 450KB bodies never double-buffer.
//
// Persistence is best-effort by design: a full disk or a read-only mount must
// never fail a benchmark request. Failures are logged and leave the run
// measurement untouched.

const (
	payloadDirName  = "payloads"
	responseDirName = "responses"
	// artifactCompressLevel is zstd's default level: best ratio/speed balance
	// for one-shot writes of code-like text (~4-6x).
	artifactCompressLevel = zstd.SpeedDefault
	// artifactWriteWorkers bounds concurrent artifact writes. A blob write is
	// zstd-compress + file I/O (~ms for a 500KB body); running it off the
	// request goroutine keeps that cost off the point's critical path, and a
	// small pool avoids flooding the disk with parallel writers.
	artifactWriteWorkers = 4
)

// ArtifactStore writes forensic artifacts under a root directory (the server's
// data dir). A zero root disables persistence; every Store method then returns
// ok=false and the caller leaves its result fields empty.
//
// Blob writes are asynchronous: Store methods compute the content address and
// return it immediately, queuing the zstd write to a bounded worker pool so the
// cost does not sit on the request goroutine. Flush drains the queue; the server
// calls it once at run end so every blob is on disk before the run settles.
type ArtifactStore struct {
	root  string
	runID string
	// writeSem bounds concurrent blob writes; wg tracks them so Flush can drain.
	writeSem chan struct{}
	wg       sync.WaitGroup
}

// NewArtifactStore builds a store rooted at root. An empty root disables it.
func NewArtifactStore(root, runID string) *ArtifactStore {
	return &ArtifactStore{root: root, runID: runID, writeSem: make(chan struct{}, artifactWriteWorkers)}
}

// Enabled reports whether persistence is on.
func (a *ArtifactStore) Enabled() bool { return a != nil && a.root != "" }

// PayloadBlobPath returns the content-addressed blob path for a payload
// sha256: <root>/payloads/<sha[:2]>/<sha>.json.zst. Exported because the
// server derives the same path from a DB reference when serving it.
func PayloadBlobPath(root, sha256hex string) string {
	if len(sha256hex) < 2 {
		return ""
	}
	return filepath.Join(root, payloadDirName, sha256hex[:2], sha256hex+".json.zst")
}

// StorePayload computes the content address of raw (uncompressed wire JSON)
// and returns its sha256 hex, queuing the blob write asynchronously. An
// existing identical blob is not rewritten (content-addressed dedupe). Writes
// go through a temp file + rename so concurrent writers of the same content
// can never leave a torn blob, and a failed write leaves no .tmp behind.
// The returned sha is valid immediately; the blob lands on disk by Flush.
func (a *ArtifactStore) StorePayload(raw []byte) (sha256hex string, ok bool) {
	if !a.Enabled() || len(raw) == 0 {
		return "", false
	}
	sum := sha256.Sum256(raw)
	sha256hex = hex.EncodeToString(sum[:])
	path := PayloadBlobPath(a.root, sha256hex)
	if _, err := os.Stat(path); err == nil {
		return sha256hex, true // already on disk (dedupe across runs/repeats)
	}
	a.submitWrite(path, raw)
	return sha256hex, true
}

// ResponseRecord is the assembled per-send response artifact: everything a
// content forensics needs (what the model said, how it stopped, what it
// charged). Non-200 gateways get the error shape instead.
type ResponseRecord struct {
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	FinishReason     string         `json:"finish_reason,omitempty"`
	Usage            map[string]any `json:"usage,omitempty"`
	// Error shape (non-200 responses only).
	HTTPStatus int    `json:"http_status,omitempty"`
	ErrorBody  string `json:"error_body,omitempty"`
}

// StoreResponse computes the response record's artifact path under
// <root>/responses/<runID>/<name>.json.zst and returns it relative to the
// artifact root (what the DB stores — portable across machines), queuing the
// write asynchronously. name must be unique per request within a run (the
// caller builds it from the scenario/ctx/conc/rep/req tuple). The returned
// path is valid immediately; the blob lands on disk by Flush.
func (a *ArtifactStore) StoreResponse(name string, rec ResponseRecord) (relPath string, ok bool) {
	if !a.Enabled() || name == "" {
		return "", false
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		log.GetLogger().Warnf("artifact response marshal %s: %v", name, err)
		return "", false
	}
	rel := filepath.Join(responseDirName, a.runID, name+".json.zst")
	a.submitWrite(filepath.Join(a.root, rel), raw)
	return rel, true
}

// Flush waits for all pending artifact writes to land. The server calls it once
// at run end so every blob is on disk before the run settles and the user can
// download it from the detail view.
func (a *ArtifactStore) Flush() {
	a.wg.Wait()
}

// submitWrite queues one blob write (zstd tmp + atomic rename) to run off the
// caller's goroutine. Concurrency is bounded by writeSem (the send blocks while
// the pool is saturated, which is the backpressure that keeps memory bounded);
// the write itself is best-effort — failures are logged and leave the caller's
// reference set, matching the store's best-effort contract.
func (a *ArtifactStore) submitWrite(path string, data []byte) {
	a.wg.Add(1)
	a.writeSem <- struct{}{}
	go func() {
		defer func() {
			a.wg.Done()
			<-a.writeSem
		}()
		a.writeBlob(path, data)
	}()
}

// writeBlob performs the actual zstd tmp + rename write. Atomic via rename, so
// a concurrent writer of the same content can never leave a torn blob.
func (a *ArtifactStore) writeBlob(path string, data []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		log.GetLogger().Warnf("artifact mkdir %s: %v", filepath.Dir(path), err)
		return
	}
	tmp := path + ".tmp"
	if err := writeZstdFile(tmp, data); err != nil {
		log.GetLogger().Warnf("artifact write %s: %v", path, err)
		_ = os.Remove(tmp)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.GetLogger().Warnf("artifact rename %s: %v", path, err)
		_ = os.Remove(tmp)
	}
}

// ResponseName builds the per-request response artifact name from the request
// tuple. Exported for the server-side lookup path and tests.
func ResponseName(scenario string, ctx, conc, rep, reqI int) string {
	return fmt.Sprintf("%s_%d_c%d_rep%d_r%d", scenario, ctx, conc, rep, reqI)
}

// zstdWriterPool recycles zstd.Encoder instances: NewWriter allocates the
// encoder state and internal block buffers, and a large matrix writes one
// artifact per request (thousands of allocations per run). Encoders are
// reusable after Close (the docs guarantee it) via Reset, and Close does not
// close the underlying writer, so the file stays owned by the caller.
var zstdWriterPool = sync.Pool{
	New: func() any {
		// A nil writer is valid until Reset ("if the encoder will be used for
		// encoding blocks a nil writer can be used"); the options are fixed,
		// so NewWriter can only fail on a programming error — panic is right.
		enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(artifactCompressLevel))
		if err != nil {
			panic(err)
		}
		return enc
	},
}

// errZstdPoolType is the static sentinel for a corrupted zstd pool (only
// *zstd.Encoder ever goes in; a mismatch is a programming error).
var errZstdPoolType = errors.New("zstd pool: unexpected encoder type")

// writeZstdFile writes data compressed with zstd to path (atomically via the
// caller's tmp+rename). Level 3, streaming — the 450KB bodies never buffer
// twice. The encoder comes from a pool: Reset points it at the fresh file,
// Close flushes the final frame (it does NOT close the file), and the
// encoder goes back to the pool either way.
func writeZstdFile(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	encAny, ok := zstdWriterPool.Get().(*zstd.Encoder)
	if !ok {
		return fmt.Errorf("%w %T", errZstdPoolType, encAny)
	}
	enc := encAny
	enc.Reset(f)
	if _, err := enc.Write(data); err != nil {
		_ = enc.Close()
		zstdWriterPool.Put(enc)
		return fmt.Errorf("zstd write %s: %w", path, err)
	}
	if err := enc.Close(); err != nil {
		zstdWriterPool.Put(enc)
		return fmt.Errorf("zstd close %s: %w", path, err)
	}
	zstdWriterPool.Put(enc)
	return nil
}

// ReadZstdFile decompresses a zstd file written by this package. Exported for
// the server's artifact-serving endpoints.
func ReadZstdFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	r, err := zstd.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("zstd reader %s: %w", path, err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return b, nil
}
