package bench

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

func TestLedgerLoadSave(t *testing.T) {
	// Create a test ledger
	ledger := NewLedger()
	key := "test-model|creative@abc123def456"

	// Add a subtable with anchors
	sub := &LedgerSubtable{
		Density: 4.5,
		Source:  map[string]any{"gateway": "test"},
		Seen:    1234567890.0,
		Anchors: [][]float64{
			{100.0, 22.0}, // 100 chars -> 22 tokens
			{200.0, 44.0}, // 200 chars -> 44 tokens
			{400.0, 88.0}, // 400 chars -> 88 tokens
		},
	}
	ledger[key] = []*LedgerSubtable{sub}

	// Save to temp file
	tmpFile := "/tmp/test-ledger.json"
	defer func() { _ = os.Remove(tmpFile) }()

	err := ledger.SaveLedger(tmpFile)
	if err != nil {
		t.Fatalf("Failed to save ledger: %v", err)
	}

	// Load it back
	loaded, err := LoadLedger(tmpFile)
	if err != nil {
		t.Fatalf("Failed to load ledger: %v", err)
	}

	// Verify
	if len(loaded) != 1 {
		t.Fatalf("Expected 1 key, got %d", len(loaded))
	}

	loadedSubs := loaded[key]
	if len(loadedSubs) != 1 {
		t.Fatalf("Expected 1 subtable, got %d", len(loadedSubs))
	}

	loadedSub := loadedSubs[0]
	if math.Abs(loadedSub.Density-4.5) > 0.01 {
		t.Errorf("Expected density 4.5, got %f", loadedSub.Density)
	}

	if len(loadedSub.Anchors) != 3 {
		t.Errorf("Expected 3 anchors, got %d", len(loadedSub.Anchors))
	}

	// Verify anchors match
	for i, expected := range sub.Anchors {
		if len(loadedSub.Anchors[i]) != 2 {
			t.Errorf("Anchor %d has wrong length", i)
			continue
		}
		if math.Abs(loadedSub.Anchors[i][0]-expected[0]) > 0.01 {
			t.Errorf("Anchor %d chars: expected %f, got %f", i, expected[0], loadedSub.Anchors[i][0])
		}
		if math.Abs(loadedSub.Anchors[i][1]-expected[1]) > 0.01 {
			t.Errorf("Anchor %d tokens: expected %f, got %f", i, expected[1], loadedSub.Anchors[i][1])
		}
	}
}

func TestLedgerPick(t *testing.T) {
	ledger := NewLedger()
	key := "test|creative@abc"

	// Add two subtables with different densities
	ledger[key] = []*LedgerSubtable{
		{
			Density: 4.5,
			Source:  map[string]any{},
			Seen:    1000.0,
			Anchors: [][]float64{{100, 22}, {200, 44}},
		},
		{
			Density: 5.5,
			Source:  map[string]any{},
			Seen:    2000.0,
			Anchors: [][]float64{{100, 18}, {200, 36}},
		},
	}

	// Test matching within tolerance (5%)
	// Density 4.6 should match first subtable (4.5) with 2.2% deviation
	idx, isNew := ledger.LedgerPick(key, 4.6, nil)
	if isNew {
		t.Errorf("Expected to match existing subtable, but got new")
	}
	if idx != 0 {
		t.Errorf("Expected index 0 (density 4.5), got %d", idx)
	}

	// Density 5.0 should match second subtable (5.5) with 9% deviation - too high
	// Should create new subtable
	idx, isNew = ledger.LedgerPick(key, 5.0, nil)
	if !isNew {
		t.Errorf("Expected new subtable for density 5.0 (too far from 5.5), got existing")
	}
	if idx != 2 {
		t.Errorf("Expected index 2 (new subtable), got %d", idx)
	}

	// Verify LRU eviction: add more subtables to exceed max (3)
	for i := range 5 {
		ledger.LedgerPick(key, 4.0+float64(i)*0.01, nil)
	}

	// Should have max 3 subtables
	if len(ledger[key]) > DENSITY_LEDGER_MAX_SUBTBL {
		t.Errorf("Expected max %d subtables, got %d", DENSITY_LEDGER_MAX_SUBTBL, len(ledger[key]))
	}
}

func TestLedgerAdd(t *testing.T) {
	anchors := [][]float64{
		{100.0, 22.0},
		{200.0, 44.0},
	}

	// Test adding an anchor that is far enough away (should be kept)
	// 300 chars is > 50 chars away from both 100 and 200
	result := LedgerAdd(anchors, 300.0, 66.0)
	if len(result) != 3 {
		t.Errorf("Expected 3 anchors after adding far anchor, got %d", len(result))
	}

	// Test adding an anchor that is close to existing (should be merged)
	// 150 chars is exactly 50 chars away from both 100 and 200 (merge threshold)
	// With MERGE_CHARS=50 and condition abs(diff) > 50, both existing anchors are filtered out
	result = LedgerAdd(anchors, 150.0, 33.0)
	if len(result) != 1 {
		t.Errorf("Expected 1 anchor after merging close anchors, got %d", len(result))
	}

	// Test adding an anchor that violates monotonicity (should be skipped)
	// Use anchors far enough apart to avoid merging
	farAnchors := [][]float64{
		{100.0, 22.0},
		{500.0, 110.0}, // Far away from 100
	}
	// Add a non-monotonic anchor: 300 chars -> 50 tokens
	// 300 is > 50 away from both 100 and 500, so no merging
	// But 50 tokens < 110 tokens at 500 chars, so it violates monotonicity
	result = LedgerAdd(farAnchors, 300.0, 50.0)
	if len(result) != 3 {
		t.Errorf("Expected 3 anchors after adding [300,50], got %d", len(result))
	}
	// Should result in: [[100, 22], [300, 50], [500, 110]] but [300, 50] is skipped
	// because 50 < 110 (non-monotonic)
	// Actually, let me trace through:
	// - Filter: |100-300|=200>50 ✓, |500-300|=200>50 ✓ -> [[100,22],[500,110]]
	// - Add 300 -> [[100,22],[300,50],[500,110]]
	// - Sort by chars -> [[100,22],[300,50],[500,110]]
	// - Monotonicity check: 22<50 ✓, 50<110 ✓ -> all kept
	// So this test case doesn't actually test non-monotonicity!
	// Let me create a proper non-monotonic case:
	nonMonoAnchors := [][]float64{
		{100.0, 22.0},
		{300.0, 100.0}, // High tokens at 300 chars
		{600.0, 110.0}, // Only slightly higher at 600 chars
	}
	// Add an anchor that violates monotonicity: 400 chars -> 90 tokens (less than 100 at 300 chars)
	result = LedgerAdd(nonMonoAnchors, 400.0, 90.0)
	// - Filter: |100-400|=300>50 ✓, |300-400|=100>50 ✓, |600-400|=200>50 ✓ -> all kept
	// - Add 400 -> [[100,22],[300,100],[400,90],[600,110]]
	// - Sort -> [[100,22],[300,100],[400,90],[600,110]]
	// - Monotonicity: 22<100 ✓, 100>90 ✗ (skip 400), 90<110 ✓ (but we skipped 400)
	// - Result: [[100,22],[300,100],[600,110]] (3 anchors, [400,90] skipped)
	if len(result) != 3 {
		t.Errorf("Expected 3 anchors (non-monotonic [400,90] skipped), got %d", len(result))
	}
	// Verify the skipped anchor is not present
	for _, pt := range result {
		if pt[0] == 400.0 {
			t.Errorf("Anchor [400,90] should have been skipped due to non-monotonicity")
		}
	}

	// Test density bounds (too low: 0.1 chars/token)
	result = LedgerAdd(anchors, 10.0, 100.0)
	if len(result) != 2 {
		t.Errorf("Expected 2 anchors (density too low), got %d", len(result))
	}

	// Test density bounds (too high: 25 chars/token)
	result = LedgerAdd(anchors, 2500.0, 100.0)
	if len(result) != 2 {
		t.Errorf("Expected 2 anchors (density too high), got %d", len(result))
	}

	// Test sparse sampling (add many anchors to exceed max)
	largeAnchors := make([][]float64, 0, 300)
	for i := range 300 {
		largeAnchors = append(largeAnchors, []float64{float64(i * 10), float64(i * 2)})
	}
	result = LedgerAdd(largeAnchors, 1500.0, 300.0)
	if len(result) > DENSITY_LEDGER_MAX_POINTS {
		t.Errorf("Expected max %d anchors after sparse sampling, got %d", DENSITY_LEDGER_MAX_POINTS, len(result))
	}
}

func TestLedgerInterp(t *testing.T) {
	anchors := [][]float64{
		{100.0, 22.0}, // 100 chars -> 22 tokens
		{200.0, 44.0}, // 200 chars -> 44 tokens
		{400.0, 88.0}, // 400 chars -> 88 tokens
	}

	// Test interpolation within range
	// Target 33 tokens: between 22 and 44 tokens
	// Segment: (100,22) to (200,44)
	// Slope: (200-100)/(44-22) = 100/22 = 4.545 chars/token
	// Chars needed: 100 + (33-22) * 4.545 = 100 + 50 = 150
	result := LedgerInterp(anchors, 33)
	if result != 150 {
		t.Errorf("Expected 150 chars for 33 tokens, got %d", result)
	}

	// Test interpolation at exact anchor point
	result = LedgerInterp(anchors, 44)
	if result != 200 {
		t.Errorf("Expected 200 chars for 44 tokens (exact anchor), got %d", result)
	}

	// Test extrapolation above max anchor
	// Target 100 tokens: above 88 tokens (max anchor)
	// Last segment: (200,44) to (400,88)
	// Slope: (400-200)/(88-44) = 200/44 = 4.545 chars/token
	// Chars needed: 400 + (100-88) * 4.545 = 400 + 54.5 = 455
	result = LedgerInterp(anchors, 100)
	if result != 455 {
		t.Errorf("Expected ~455 chars for 100 tokens (extrapolation), got %d", result)
	}

	// Test below min anchor (should return -1, no downward extrapolation)
	result = LedgerInterp(anchors, 10)
	if result != -1 {
		t.Errorf("Expected -1 for target below min anchor, got %d", result)
	}

	// Test single anchor (should return -1)
	singleAnchor := [][]float64{{100.0, 22.0}}
	result = LedgerInterp(singleAnchor, 33)
	if result != -1 {
		t.Errorf("Expected -1 for single anchor, got %d", result)
	}

	// Test empty anchors (should return -1)
	result = LedgerInterp([][]float64{}, 33)
	if result != -1 {
		t.Errorf("Expected -1 for empty anchors, got %d", result)
	}
}

func TestLedgerNote(t *testing.T) {
	ledger := NewLedger()
	key := "test|creative@abc"

	// First observation: should create new subtable
	subs, idx, isNew := ledger.LedgerNote(key, 100.0, 22.0, 4.5, map[string]any{"test": true})
	if !isNew {
		t.Errorf("Expected new subtable for first observation")
	}
	if idx != 0 {
		t.Errorf("Expected index 0, got %d", idx)
	}
	if len(subs) != 1 {
		t.Errorf("Expected 1 subtable, got %d", len(subs))
	}
	if len(subs[0].Anchors) != 1 {
		t.Errorf("Expected 1 anchor, got %d", len(subs[0].Anchors))
	}

	// Second observation with similar density: should match existing subtable
	subs, idx, isNew = ledger.LedgerNote(key, 200.0, 44.0, 4.6, nil)
	if isNew {
		t.Errorf("Expected to match existing subtable")
	}
	if idx != 0 {
		t.Errorf("Expected index 0, got %d", idx)
	}
	if len(subs[0].Anchors) != 2 {
		t.Errorf("Expected 2 anchors after second observation, got %d", len(subs[0].Anchors))
	}

	// Verify anchors are sorted and monotonic
	anchors := subs[0].Anchors
	if anchors[0][0] > anchors[1][0] {
		t.Errorf("Anchors not sorted by chars: %v", anchors)
	}
	if anchors[0][1] >= anchors[1][1] {
		t.Errorf("Anchors not monotonic by tokens: %v", anchors)
	}
}

func TestLedgerCompatibility(t *testing.T) {
	// Create a ledger in Python-compatible format
	pythonLedger := map[string]any{
		"qwen4-35b-a3b|creative@abc123def456": []map[string]any{
			{
				"density": 4.5,
				"source":  map[string]any{"gateway": "test-gateway"},
				"seen":    1702123456.789,
				"anchors": [][]float64{
					{100.0, 22.0},
					{200.0, 44.0},
					{400.0, 88.0},
				},
			},
		},
	}

	// Write to temp file
	tmpFile := "/tmp/python-ledger.json"
	defer func() { _ = os.Remove(tmpFile) }()

	data, err := json.MarshalIndent(pythonLedger, "", "  ")
	if err != nil {
		t.Fatalf("Failed to marshal Python ledger: %v", err)
	}
	if err := os.WriteFile(tmpFile, data, 0o644); err != nil {
		t.Fatalf("Failed to write Python ledger: %v", err)
	}

	// Load with Go
	loaded, err := LoadLedger(tmpFile)
	if err != nil {
		t.Fatalf("Failed to load Python ledger: %v", err)
	}

	// Verify
	key := "qwen4-35b-a3b|creative@abc123def456"
	if len(loaded) != 1 {
		t.Fatalf("Expected 1 key, got %d", len(loaded))
	}

	sub := loaded[key][0]
	if math.Abs(sub.Density-4.5) > 0.01 {
		t.Errorf("Expected density 4.5, got %f", sub.Density)
	}
	if len(sub.Anchors) != 3 {
		t.Errorf("Expected 3 anchors, got %d", len(sub.Anchors))
	}

	// Test interpolation with Python ledger
	result := LedgerInterp(sub.Anchors, 33)
	if result != 150 {
		t.Errorf("Expected 150 chars for 33 tokens, got %d", result)
	}
}
