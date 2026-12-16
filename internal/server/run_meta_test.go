package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tokenpulse/internal/database"
)

// insertMetaRun 插入一条最小可列的 run（status=done），meta 为原始 JSON 文本。
// 脏形态（空串/坏 JSON/重测 run）由调用方按需构造，用于验证守卫路径。
func insertMetaRun(t *testing.T, runID, meta string) {
	t.Helper()
	now := time.Now()
	run := database.BenchmarkRun{
		RunID:         runID,
		StartedAt:     now,
		FinishedAt:    now,
		Status:        "done",
		BaseURL:       "http://meta-test.local",
		Models:        `["m1"]`,
		Scenarios:     `["creative"]`,
		Contexts:      `[512]`,
		Concurrencies: `[1]`,
		Meta:          meta,
	}
	if err := database.SaveRun(&run); err != nil {
		t.Fatalf("save run %s: %v", runID, err)
	}
}

// annotRunID is the fixed run the annotate round-trip tests write to; it is
// always the same, so putAnnotate does not take it as a parameter (unparam).
const annotRunID = "meta-annot-1"

func putAnnotate(t *testing.T, server *Server, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal annotate body: %v", err)
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/api/runs/"+annotRunID+"/annotate", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	server.router.ServeHTTP(w, req)
	return w
}

func TestRunMetaAnnotateRoundTrip(t *testing.T) {
	server := setupTestServer(t)
	insertMetaRun(t, annotRunID, "")

	// 1) 写入属性
	w := putAnnotate(t, server, map[string]any{
		"model_id": "m1",
		"note":     "",
		"meta":     map[string]string{"engine": "vLLM", "gpu": "A100"},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("annotate: want 200, got %d: %s", w.Code, w.Body.String())
	}

	// 2) 落库验证 + 键去首尾空白
	run, err := database.GetRun(annotRunID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	got := database.ParseMetaJSON(run.Meta)
	if got["engine"] != "vLLM" || got["gpu"] != "A100" {
		t.Fatalf("meta round trip: want engine=vLLM gpu=A100, got %v", got)
	}

	// 3) meta 字段缺失 = 不动属性（只改 note 的旧客户端路径）
	w = putAnnotate(t, server, map[string]any{
		"model_id": "m1",
		"note":     "hello",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("annotate(no meta): want 200, got %d", w.Code)
	}
	run, _ = database.GetRun(annotRunID)
	if got := database.ParseMetaJSON(run.Meta); got["engine"] != "vLLM" {
		t.Fatalf("meta must survive annotate without meta field: %v", got)
	}

	// 4) 空 map = 整体替换为空（清空属性）
	w = putAnnotate(t, server, map[string]any{
		"model_id": "m1",
		"note":     "hello",
		"meta":     map[string]string{},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("annotate(empty meta): want 200, got %d", w.Code)
	}
	run, _ = database.GetRun(annotRunID)
	if run.Meta != "" {
		t.Fatalf("empty meta map must clear column, got %q", run.Meta)
	}

	// 5) 非法键拒绝（引号会破坏 json_extract 路径语法）
	w = putAnnotate(t, server, map[string]any{
		"model_id": "m1",
		"note":     "hello",
		"meta":     map[string]string{`bad"key`: "x"},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid key: want 400, got %d", w.Code)
	}
}

// metaFixture 构造过滤/facets 测试的数据集：正常行、脏行（空串/坏 JSON）、
// 重测行（应被列表与 facets 排除）。
func metaFixture(t *testing.T) {
	t.Helper()
	insertMetaRun(t, "fx-vllm", `{"engine":"vLLM","gpu":"A100"}`)
	insertMetaRun(t, "fx-sglang", `{"engine":"SGLang","gpu":"H100"}`)
	insertMetaRun(t, "fx-empty", ``)
	insertMetaRun(t, "fx-broken", `not json`)
	// 重测 run：带属性但不出现在列表/facets
	broken := database.BenchmarkRun{
		RunID: "fx-recheck", StartedAt: time.Now(), Status: "done",
		BaseURL: "http://meta-test.local", Models: `["m1"]`, Scenarios: `["creative"]`,
		Contexts: `[512]`, Concurrencies: `[1]`, RecheckOf: `{"run_id":"fx-vllm"}`,
		Meta: `{"engine":"vLLM"}`,
	}
	if err := database.SaveRun(&broken); err != nil {
		t.Fatalf("save recheck run: %v", err)
	}
}

func TestRunMetaListFilter(t *testing.T) {
	server := setupTestServer(t)
	metaFixture(t)

	list := func(query string) []map[string]any {
		t.Helper()
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/runs"+query, nil)
		w := httptest.NewRecorder()
		server.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/runs%s: want 200, got %d: %s", query, w.Code, w.Body.String())
		}
		var resp struct {
			Runs []map[string]any `json:"runs"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		return resp.Runs
	}

	ids := func(runs []map[string]any) []string {
		out := make([]string, 0, len(runs))
		for _, r := range runs {
			if id, ok := r["run_id"].(string); ok {
				out = append(out, id)
			}
		}
		return out
	}

	// 单条件：脏行（空串/坏 JSON）不得让查询报错，也不得混入结果
	got := ids(list("?attr=engine:vLLM"))
	if len(got) != 1 || got[0] != "fx-vllm" {
		t.Fatalf("attr=engine:vLLM: want [fx-vllm], got %v", got)
	}
	// meta 随列表返回
	if meta, ok := list("?attr=engine:vLLM")[0]["meta"].(map[string]any); !ok || meta["gpu"] != "A100" {
		t.Fatalf("list must carry meta: %v", list("?attr=engine:vLLM")[0])
	}

	// AND 语义
	if got := ids(list("?attr=engine:vLLM&attr=gpu:A100")); len(got) != 1 || got[0] != "fx-vllm" {
		t.Fatalf("AND filter: want [fx-vllm], got %v", got)
	}
	if got := ids(list("?attr=engine:vLLM&attr=gpu:H100")); len(got) != 0 {
		t.Fatalf("AND filter mismatch: want [], got %v", got)
	}
	// 无匹配
	if got := ids(list("?attr=engine:TensorRT-LLM")); len(got) != 0 {
		t.Fatalf("no match: want [], got %v", got)
	}
	// 非法键 → 400
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, `/api/runs?attr=bad"key:x`, nil)
	w := httptest.NewRecorder()
	server.router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid key query: want 400, got %d", w.Code)
	}
}

func TestRunMetaFacets(t *testing.T) {
	server := setupTestServer(t)
	metaFixture(t)

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/meta/facets", nil)
	w := httptest.NewRecorder()
	server.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("facets: want 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Keys []struct {
			Key    string `json:"key"`
			Values []struct {
				Value string `json:"value"`
				Count int    `json:"count"`
			} `json:"values"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode facets: %v", err)
	}

	// 期望：engine → {vLLM:1, SGLang:1}（重测行排除，脏行无贡献）；gpu → {A100:1, H100:1}
	want := map[string]map[string]int{
		"engine": {"vLLM": 1, "SGLang": 1},
		"gpu":    {"A100": 1, "H100": 1},
	}
	got := map[string]map[string]int{}
	for _, k := range resp.Keys {
		got[k.Key] = map[string]int{}
		for _, v := range k.Values {
			got[k.Key][v.Value] = v.Count
		}
	}
	if len(got) != len(want) {
		t.Fatalf("facets keys: want %v, got %v", want, got)
	}
	for key, vals := range want {
		for val, count := range vals {
			if got[key][val] != count {
				t.Fatalf("facet %s=%s: want count %d, got %d (all: %v)", key, val, count, got[key][val], got)
			}
		}
	}
}
