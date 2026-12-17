package bench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactStorePayloadRoundTripAndDedupe(t *testing.T) {
	root := t.TempDir()
	a := NewArtifactStore(root, "run1")

	raw := []byte(`{"messages":[{"role":"user","content":"hello"}],"model":"m","stream":true}`)
	sha1, ok := a.StorePayload(raw)
	if !ok {
		t.Fatal("StorePayload: not ok")
	}
	a.Flush() // blob writes are async; drain before reading the file back

	// Round trip: the blob decompresses back to the exact wire bytes.
	data, err := ReadZstdFile(PayloadBlobPath(root, sha1))
	if err != nil {
		t.Fatalf("ReadZstdFile: %v", err)
	}
	if string(data) != string(raw) {
		t.Fatalf("round trip mismatch: %q", data)
	}

	// Path convention: <root>/payloads/<sha[:2]>/<sha>.json.zst
	want := filepath.Join(root, "payloads", sha1[:2], sha1+".json.zst")
	if got := PayloadBlobPath(root, sha1); got != want {
		t.Errorf("PayloadBlobPath = %q, want %q", got, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Errorf("blob not at convention path: %v", err)
	}

	// Dedupe: identical content returns the same sha and does not rewrite the
	// blob (content-addressed storage across runs/repeats).
	fi1, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	sha2, ok := a.StorePayload(raw)
	if !ok || sha2 != sha1 {
		t.Fatalf("dedupe: got (%q, %v), want (%q, true)", sha2, ok, sha1)
	}
	fi2, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	if !fi2.ModTime().Equal(fi1.ModTime()) {
		t.Error("dedupe rewrote an existing blob")
	}

	// Different content lands in a different blob.
	sha3, ok := a.StorePayload([]byte(`{"different":true}`))
	if !ok || sha3 == sha1 {
		t.Fatalf("different content: got (%q, %v)", sha3, ok)
	}
	a.Flush()

	// No temp litter behind.
	litter, _ := filepath.Glob(filepath.Join(root, "payloads", "*", "*.tmp"))
	if len(litter) != 0 {
		t.Errorf("temp files left behind: %v", litter)
	}
}

func TestArtifactStoreDisabled(t *testing.T) {
	a := NewArtifactStore("", "run1")
	if a.Enabled() {
		t.Fatal("empty root should disable the store")
	}
	if _, ok := a.StorePayload([]byte("x")); ok {
		t.Error("disabled store must not write payloads")
	}
	if _, ok := a.StoreResponse("n", ResponseRecord{Content: "c"}); ok {
		t.Error("disabled store must not write responses")
	}
	// A nil store is the zero state of BenchmarkClient: must be usable safely.
	var nilStore *ArtifactStore
	if nilStore.Enabled() {
		t.Error("nil store must report disabled")
	}
}

func TestArtifactStoreResponseRecord(t *testing.T) {
	root := t.TempDir()
	a := NewArtifactStore(root, "1797")

	rec := ResponseRecord{
		Content:          "full text",
		ReasoningContent: "thinking",
		FinishReason:     "length",
		Usage:            map[string]any{"completion_tokens": float64(1024)},
	}
	name := ResponseName("code", 131072, 1, 0, 2)
	if name != "code_131072_c1_rep0_r2" {
		t.Errorf("ResponseName = %q", name)
	}
	rel, ok := a.StoreResponse(name, rec)
	if !ok {
		t.Fatal("StoreResponse: not ok")
	}
	a.Flush() // blob writes are async; drain before reading the file back
	wantRel := filepath.Join("responses", "1797", name+".json.zst")
	if rel != wantRel {
		t.Errorf("rel path = %q, want %q", rel, wantRel)
	}

	data, err := ReadZstdFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	var got ResponseRecord
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Content != rec.Content || got.ReasoningContent != rec.ReasoningContent || got.FinishReason != rec.FinishReason {
		t.Errorf("record mismatch: %+v", got)
	}
	if ct, ok := got.Usage["completion_tokens"].(float64); !ok || ct != 1024 {
		t.Errorf("usage lost: %v", got.Usage)
	}
}
