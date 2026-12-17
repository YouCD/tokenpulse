package bench

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// sseGateway streams canned OpenAI SSE chunks and records the exact wire body
// it received, so tests can assert wire identity against stored artifacts.
func sseGateway(t *testing.T, wire *[]byte, status int, chunks ...string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		*wire = body
		if status != 200 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"bad request"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ch := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", ch)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
}

func persistTestParams() RequestParams {
	return RequestParams{
		Model:       "test-model",
		Messages:    []Message{{Role: "user", Content: "hi"}},
		MaxTokens:   64,
		Temperature: 0,
		Scenario:    "code",
		Ctx:         4096,
		Conc:        1,
		ReqI:        0,
		Rep:         0,
	}
}

// The core forensic guarantee: what lands on disk is byte-identical to what
// the gateway received (resty's internal marshaling and our re-marshal must
// agree), and the response record carries the full assembled text.
func TestOnePersistsPayloadAndResponseArtifacts(t *testing.T) {
	var wire []byte
	srv := sseGateway(
		t, &wire, 200,
		`{"choices":[{"delta":{"content":"Hello"},"index":0}]}`,
		`{"choices":[{"delta":{"content":" world"},"index":0}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop","index":0}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
	)
	defer srv.Close()

	root := t.TempDir()
	bc := NewBenchmarkClient(srv.URL+"/v1", "", 5*time.Second)
	bc.SetArtifactStore(root, "run42")

	res, err := bc.One(context.Background(), persistTestParams())
	if err != nil {
		t.Fatalf("One: %v", err)
	}
	bc.FlushArtifacts() // blob writes are async; drain before reading them back

	// Wire identity: sha256 of the bytes the gateway actually received.
	sum := sha256.Sum256(wire)
	if got := hex.EncodeToString(sum[:]); got != res.PayloadSHA256 {
		t.Fatalf("stored sha %q != sha256 of wire body %q", res.PayloadSHA256, got)
	}
	data, err := ReadZstdFile(PayloadBlobPath(root, res.PayloadSHA256))
	if err != nil {
		t.Fatalf("blob unreadable: %v", err)
	}
	if string(data) != string(wire) {
		t.Fatal("stored blob != wire body")
	}
	// Sanity: the blob is valid JSON with the expected shape.
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("blob is not valid JSON: %v", err)
	}
	if payload["model"] != "test-model" || payload["stream"] != true {
		t.Errorf("unexpected payload shape: %v", payload)
	}

	// Response record: full content + finish + usage.
	if res.ResponsePath == "" {
		t.Fatal("ResponsePath empty")
	}
	rdata, err := ReadZstdFile(filepath.Join(root, res.ResponsePath))
	if err != nil {
		t.Fatalf("response record unreadable: %v", err)
	}
	var rec ResponseRecord
	if err := json.Unmarshal(rdata, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Content != "Hello world" {
		t.Errorf("content = %q, want %q", rec.Content, "Hello world")
	}
	if rec.FinishReason != "stop" {
		t.Errorf("finish_reason = %q, want stop", rec.FinishReason)
	}
	if rec.Usage == nil {
		t.Errorf("usage = %v", rec.Usage)
	} else if ct, ok := rec.Usage["completion_tokens"].(float64); !ok || ct != 5 {
		t.Errorf("usage = %v", rec.Usage)
	}

	// Dedupe across requests: the second identical send reuses the blob.
	res2, err := bc.One(context.Background(), persistTestParams())
	if err != nil {
		t.Fatalf("One (second): %v", err)
	}
	if res2.PayloadSHA256 != res.PayloadSHA256 {
		t.Error("identical request did not dedupe to the same blob")
	}
	blobs, _ := filepath.Glob(filepath.Join(root, "payloads", "*", "*"))
	if len(blobs) != 1 {
		t.Errorf("expected exactly 1 blob, got %d", len(blobs))
	}
}

// The code/131072 failure shape — finish=stop, zero content — must still
// produce both artifacts: that is exactly when forensics are needed.
func TestOnePersistsArtifactsForEmptyStream(t *testing.T) {
	var wire []byte
	srv := sseGateway(
		t, &wire, 200,
		`{"choices":[{"delta":{},"finish_reason":"stop","index":0}],"usage":{"prompt_tokens":130870,"completion_tokens":1,"total_tokens":130871}}`,
	)
	defer srv.Close()

	root := t.TempDir()
	bc := NewBenchmarkClient(srv.URL+"/v1", "", 5*time.Second)
	bc.SetArtifactStore(root, "run42")

	res, err := bc.One(context.Background(), persistTestParams())
	if !errors.Is(err, ErrEmptyOutput) {
		t.Fatalf("One err = %v, want ErrEmptyOutput", err)
	}
	bc.FlushArtifacts()
	if res.PayloadSHA256 == "" || res.ResponsePath == "" {
		t.Fatalf("artifacts missing on empty-output path: sha=%q path=%q", res.PayloadSHA256, res.ResponsePath)
	}
	rdata, err := ReadZstdFile(filepath.Join(root, res.ResponsePath))
	if err != nil {
		t.Fatal(err)
	}
	var rec ResponseRecord
	if err := json.Unmarshal(rdata, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Content != "" || rec.FinishReason != "stop" {
		t.Errorf("record = %+v, want empty content + stop", rec)
	}
}

// Non-200 answers record the error shape instead of an assembled record.
func TestOnePersistsArtifactsForHTTPError(t *testing.T) {
	var wire []byte
	srv := sseGateway(t, &wire, 400)
	defer srv.Close()

	root := t.TempDir()
	bc := NewBenchmarkClient(srv.URL+"/v1", "", 5*time.Second)
	bc.SetArtifactStore(root, "run42")

	res, err := bc.One(context.Background(), persistTestParams())
	if err == nil {
		t.Fatal("One: want error for 400")
	}
	bc.FlushArtifacts()
	if res.PayloadSHA256 == "" || res.ResponsePath == "" {
		t.Fatalf("artifacts missing on HTTP-error path: sha=%q path=%q", res.PayloadSHA256, res.ResponsePath)
	}
	rdata, err := ReadZstdFile(filepath.Join(root, res.ResponsePath))
	if err != nil {
		t.Fatal(err)
	}
	var rec ResponseRecord
	if err := json.Unmarshal(rdata, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.HTTPStatus != 400 || rec.ErrorBody == "" {
		t.Errorf("record = %+v, want http_status=400 + error_body", rec)
	}
}

// With persistence disabled (the default for probes/tests that never call
// SetArtifactStore), nothing is written and the references stay empty.
func TestOneNoArtifactsWhenDisabled(t *testing.T) {
	var wire []byte
	srv := sseGateway(
		t, &wire, 200,
		`{"choices":[{"delta":{"content":"ok"},"index":0,"finish_reason":"stop"}]}`,
	)
	defer srv.Close()

	root := t.TempDir()
	bc := NewBenchmarkClient(srv.URL+"/v1", "", 5*time.Second) // no SetArtifactStore

	res, err := bc.One(context.Background(), persistTestParams())
	if err != nil {
		t.Fatalf("One: %v", err)
	}
	if res.PayloadSHA256 != "" || res.ResponsePath != "" {
		t.Errorf("artifacts recorded while disabled: sha=%q path=%q", res.PayloadSHA256, res.ResponsePath)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("files written while disabled: %v", entries)
	}
}
