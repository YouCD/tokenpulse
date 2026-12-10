package bench

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"time"
)

// Density ledger constants (matching Python's bench.py)
const (
	DENSITY_LEDGER_FILE        = "density-ledger.v2"
	DENSITY_LEDGER_TOL         = 0.05 // 5% tolerance for density matching
	DENSITY_LEDGER_MAX_SUBTBL  = 3    // Max subtables per key (LRU eviction)
	DENSITY_LEDGER_MAX_POINTS  = 200  // Max anchors per subtable (sparse sampling)
	DENSITY_LEDGER_MERGE_CHARS = 50   // Merge threshold for nearby anchors
)

// LedgerSubtable represents a single density subtable within a ledger entry
type LedgerSubtable struct {
	Density float64        `json:"density"`
	Source  map[string]any `json:"source"`
	Seen    float64        `json:"seen"`    // Unix timestamp
	Anchors [][]float64    `json:"anchors"` // [[chars, tokens], ...]
}

// Ledger is the main ledger structure: map[key] -> []subtable
type Ledger map[string][]*LedgerSubtable

// NewLedger creates an empty ledger
func NewLedger() Ledger {
	return make(Ledger)
}

// LoadLedger loads the density ledger from disk
// Returns empty ledger if file doesn't exist or is corrupted
func LoadLedger(path string) (Ledger, error) {
	if path == "" {
		return NewLedger(), nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewLedger(), nil
		}
		return nil, fmt.Errorf("failed to read ledger file: %w", err)
	}

	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		// Corrupted file - fall back to an empty ledger
		raw = nil
	}
	if raw == nil {
		return NewLedger(), nil
	}

	ledger := NewLedger()
	for key, subsRaw := range raw {
		subsList, ok := subsRaw.([]any)
		if !ok {
			continue
		}

		var subs []*LedgerSubtable
		for _, subRaw := range subsList {
			if sub := parseLedgerSubtable(subRaw); sub != nil {
				subs = append(subs, sub)
			}
		}

		// Limit to max subtables (LRU: keep most recently seen)
		if len(subs) > DENSITY_LEDGER_MAX_SUBTBL {
			sort.Slice(subs, func(i, j int) bool {
				return subs[i].Seen > subs[j].Seen // Descending by seen timestamp
			})
			subs = subs[:DENSITY_LEDGER_MAX_SUBTBL]
		}

		if len(subs) > 0 {
			ledger[key] = subs
		}
	}

	return ledger, nil
}

// SaveLedger saves the ledger to disk atomically
func (l Ledger) SaveLedger(path string) error {
	if path == "" {
		return nil
	}

	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal ledger: %w", err)
	}

	// Atomic write: write to temp file, then rename
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return fmt.Errorf("failed to write temp ledger file: %w", err)
	}

	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath) // Clean up on failure
		return fmt.Errorf("failed to rename temp ledger file: %w", err)
	}

	return nil
}

// parseLedgerSubtable parses one raw subtable entry from the ledger JSON.
// Returns nil when the entry is invalid or incomplete.
func parseLedgerSubtable(subRaw any) *LedgerSubtable {
	subMap, ok := subRaw.(map[string]any)
	if !ok {
		return nil
	}

	// Validate density
	densityRaw, ok := subMap["density"]
	if !ok {
		return nil
	}
	density, ok := densityRaw.(float64)
	if !ok || density <= 0 {
		return nil
	}

	// Validate anchors
	anchorsRaw, ok := subMap["anchors"]
	if !ok {
		return nil
	}
	anchorsList, ok := anchorsRaw.([]any)
	if !ok || len(anchorsList) < 2 {
		return nil // Need at least 2 anchors for interpolation
	}

	var anchors [][]float64
	for _, ptRaw := range anchorsList {
		pt, ok := ptRaw.([]any)
		if !ok || len(pt) != 2 {
			continue
		}
		chars, ok1 := pt[0].(float64)
		tokens, ok2 := pt[1].(float64)
		if ok1 && ok2 {
			anchors = append(anchors, []float64{chars, tokens})
		}
	}

	if len(anchors) < 2 {
		return nil
	}

	// Extract source (optional)
	source := make(map[string]any)
	if srcRaw, ok := subMap["source"]; ok {
		if srcMap, ok := srcRaw.(map[string]any); ok {
			source = srcMap
		}
	}

	// Extract seen timestamp
	seen := 0.0
	if seenNum, ok := subMap["seen"].(float64); ok {
		seen = seenNum
	}

	return &LedgerSubtable{
		Density: density,
		Source:  source,
		Seen:    seen,
		Anchors: anchors,
	}
}

// LedgerKey generates the ledger key: model|scenario@fingerprint
// Returns nil if fingerprint is nil (media scenarios don't use ledger)
func LedgerKey(model, scenario string, fingerprint string) string {
	if fingerprint == "" {
		return ""
	}
	return fmt.Sprintf("%s|%s@%s", model, scenario, fingerprint)
}

// LedgerPick finds the best matching subtable for a given density
// Returns (index, isNew) where isNew=true if a new subtable was created
func (l Ledger) LedgerPick(key string, density float64, source map[string]any) (int, bool) {
	if density <= 0 {
		return -1, false
	}

	subs := l[key]
	now := float64(time.Now().Unix())

	// Try to match by density (within tolerance)
	if density > 0 {
		bestIdx := -1
		bestDev := math.MaxFloat64

		for i, sub := range subs {
			dev := math.Abs(density-sub.Density) / sub.Density
			if dev <= DENSITY_LEDGER_TOL && dev < bestDev {
				bestIdx = i
				bestDev = dev
			}
		}

		if bestIdx >= 0 {
			// Update seen timestamp
			subs[bestIdx].Seen = now

			// Update source if not already set (don't overwrite)
			if source != nil && len(subs[bestIdx].Source) == 0 {
				subs[bestIdx].Source = source
			}

			return bestIdx, false
		}
	}

	// No match - create new subtable (with LRU eviction if over limit)
	if len(subs) >= DENSITY_LEDGER_MAX_SUBTBL {
		// Sort by seen timestamp ascending (oldest first)
		sort.Slice(subs, func(i, j int) bool {
			return subs[i].Seen < subs[j].Seen
		})
		// Remove the oldest (first element)
		subs = subs[1:]
	}

	// Create new subtable
	newSub := &LedgerSubtable{
		Density: density,
		Source:  source,
		Seen:    now,
		Anchors: [][]float64{},
	}
	if source == nil {
		newSub.Source = make(map[string]any)
	}

	l[key] = append(subs, newSub)
	return len(l[key]) - 1, true
}

// LedgerAdd adds a new anchor to a subtable with monotonicity enforcement
// Returns the updated anchors list
func LedgerAdd(anchors [][]float64, chars, realTokens float64) [][]float64 {
	if chars <= 0 || realTokens <= 0 {
		return anchors
	}

	// Validate density bounds (0.3 to 20 chars/token)
	density := chars / realTokens
	if density < 0.3 || density > 20.0 {
		return anchors
	}

	// Filter out nearby anchors (merge threshold)
	var filtered [][]float64
	for _, pt := range anchors {
		if math.Abs(pt[0]-chars) > DENSITY_LEDGER_MERGE_CHARS {
			filtered = append(filtered, pt)
		}
	}

	// Add new anchor
	filtered = append(filtered, []float64{chars, realTokens})

	// Sort by chars (ascending)
	sort.Slice(filtered, func(i, j int) bool {
		return filtered[i][0] < filtered[j][0]
	})

	// Enforce monotonicity: tokens must increase with chars
	var monotonic [][]float64
	for _, pt := range filtered {
		if len(monotonic) > 0 && pt[1] <= monotonic[len(monotonic)-1][1] {
			continue // Skip this anchor (non-monotonic)
		}
		monotonic = append(monotonic, pt)
	}

	// Sparse sampling if over max points
	if len(monotonic) > DENSITY_LEDGER_MAX_POINTS {
		step := float64(len(monotonic)) / float64(DENSITY_LEDGER_MAX_POINTS)
		var kept [][]float64
		for i := range DENSITY_LEDGER_MAX_POINTS - 1 {
			idx := int(float64(i) * step)
			if idx >= len(monotonic) {
				idx = len(monotonic) - 1
			}
			kept = append(kept, monotonic[idx])
		}
		// Always keep the last anchor (for upward extrapolation)
		if len(kept) == 0 || kept[len(kept)-1][0] < monotonic[len(monotonic)-1][0] {
			kept = append(kept, monotonic[len(monotonic)-1])
		}
		monotonic = kept
	}

	return monotonic
}

// LedgerInterp interpolates the number of chars needed to achieve target tokens
// Returns -1 if interpolation is not possible (below min anchor or degenerate case)
func LedgerInterp(anchors [][]float64, target int) int {
	if len(anchors) < 2 {
		return -1
	}

	// Normalize rows to fixed pairs, rejecting malformed anchors
	rows := make([][2]float64, 0, len(anchors))
	for _, a := range anchors {
		if len(a) < 2 {
			return -1
		}
		rows = append(rows, [2]float64{a[0], a[1]})
	}

	targetFloat := float64(target)

	// Check if target is below min anchor (don't extrapolate downward)
	if targetFloat <= rows[0][1] {
		return -1
	}

	// Find the segment containing the target
	for i := range len(rows) - 1 {
		c1, t1 := rows[i][0], rows[i][1]
		c2, t2 := rows[i+1][0], rows[i+1][1]

		if targetFloat <= t2 {
			// Validate segment (must be strictly increasing)
			if c2 <= c1 || t2 <= t1 {
				return -1
			}
			// Linear interpolation
			chars := c1 + (targetFloat-t1)*(c2-c1)/(t2-t1)
			return int(math.Round(chars))
		}
	}

	// Target is above max anchor - extrapolate using last segment's slope
	prev := rows[len(rows)-2]
	last := rows[len(rows)-1]
	c1, t1 := prev[0], prev[1]
	c2, t2 := last[0], last[1]

	if t2 <= t1 {
		return -1 // Degenerate slope
	}

	slope := (c2 - c1) / (t2 - t1)
	if slope <= 0 {
		return -1 // Invalid slope
	}

	chars := c2 + (targetFloat-t2)*slope
	return int(math.Round(chars))
}

// LedgerNote writes a density observation to the ledger
// Returns (subtables, index, isNew)
func (l Ledger) LedgerNote(key string, chars, realTokens float64, density float64, source map[string]any) ([]*LedgerSubtable, int, bool) {
	if l[key] == nil {
		l[key] = []*LedgerSubtable{}
	}

	idx, isNew := l.LedgerPick(key, density, source)
	if idx < 0 {
		return nil, -1, false
	}

	sub := l[key][idx]
	sub.Anchors = LedgerAdd(sub.Anchors, chars, realTokens)

	return l[key], idx, isNew
}

// GetLedgerPath returns the default ledger path given a results directory
func GetLedgerPath(resultsDir string) string {
	if resultsDir == "" {
		return ""
	}
	return resultsDir + "/" + DENSITY_LEDGER_FILE
}

// StreamFingerprint computes the fingerprint of a scenario's corpus stream
// Returns empty string if stream is empty (media scenarios)
func StreamFingerprint(_ string) string {
	// This should be implemented based on the actual corpus stream
	// For now, return a placeholder
	// In the full implementation, this would compute SHA1 of the stream
	// and return the first 12 characters
	return "" // TODO: Implement actual fingerprint computation
}
