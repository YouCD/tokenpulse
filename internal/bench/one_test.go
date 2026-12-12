package bench

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestMeasureRTTHitsModelsUnderTheBaseURL pins the probe's request path.
//
// The base URL already carries the /v1 prefix by convention (that is what the
// ProviderDialog placeholder asks for, and what One() relies on for
// "/chat/completions"). MeasureRTT used to ask for "/v1/models" on top of it,
// producing /v1/v1/models: every gateway answered 404, the probe skipped every
// sample, and the run reported a failed baseline while nothing looked wrong.
// Asserting the path is the only reason this survives.
func TestMeasureRTTHitsModelsUnderTheBaseURL(t *testing.T) {
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	bc := NewBenchmarkClient(srv.URL+"/v1", "", 5*time.Second)
	got := bc.MeasureRTT(context.Background(), 2)

	if got <= 0 {
		t.Fatalf("MeasureRTT() = %v, want a positive baseline", got)
	}
	if len(hits) == 0 {
		t.Fatal("MeasureRTT() issued no requests")
	}
	for _, p := range hits {
		if p != "/v1/models" {
			t.Errorf("MeasureRTT() requested %q, want %q (base URL already ends in /v1)", p, "/v1/models")
		}
	}
}

func TestBuildMessages(t *testing.T) {
	tests := []struct {
		scenario     string
		targetTokens int
		nonce        string
		replyMode    string
		wantMinLen   int
	}{
		{"creative", 1024, "test-nonce-1", "free", 2},
		{"creative", 1024, "test-nonce-1", "echo", 3},
		{"code", 1024, "test-nonce-2", "free", 2},
	}

	for _, tt := range tests {
		t.Run(tt.scenario+"_"+tt.replyMode, func(t *testing.T) {
			msgs, _ := buildMessages(tt.scenario, tt.targetTokens, tt.nonce, tt.replyMode, nil, cptSizing{}, 1024, 1)

			if len(msgs) < tt.wantMinLen {
				t.Errorf("buildMessages() returned %d messages, want at least %d", len(msgs), tt.wantMinLen)
			}

			// Check that system and user messages exist
			if msgs[0].Role != "system" {
				t.Errorf("first message role = %v, want system", msgs[0].Role)
			}
			if msgs[1].Role != "user" {
				t.Errorf("second message role = %v, want user", msgs[1].Role)
			}

			// Check that nonce is in the user message
			if !contains(msgs[1].Content, tt.nonce) {
				t.Errorf("user message does not contain nonce %s", tt.nonce)
			}

			// Check echo mode adds assistant message
			if tt.replyMode == "echo" && len(msgs) == 2 {
				t.Errorf("echo mode should have 3 messages (system, user, assistant), got %d", len(msgs))
			}
		})
	}
}

func TestMin(t *testing.T) {
	tests := []struct {
		a, b, want int
	}{
		{1, 2, 1},
		{5, 3, 3},
		{10, 10, 10},
		{-1, 0, -1},
	}

	for _, tt := range tests {
		got := min(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("min(%d, %d) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) &&
		(s[:len(substr)] == substr || s[len(s)-len(substr):] == substr ||
			findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// Benchmark for buildMessages
func BenchmarkBuildMessages(b *testing.B) {
	scenarios := []string{"creative", "code"}
	ctxTiers := []int{1024, 4096, 8192, 32768}

	b.ResetTimer()
	for i := range b.N {
		scenario := scenarios[i%len(scenarios)]
		ctxTier := ctxTiers[i%len(ctxTiers)]
		buildMessages(scenario, ctxTier, "bench-nonce", "free", nil, cptSizing{}, 1024, 1)
	}
}
