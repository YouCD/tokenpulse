package bench

import (
	"os"
	"testing"

	"github.com/youcd/toolkit/log"
)

// TestMain initializes the global logger once for the whole bench package.
// log.GetLogger() returns the package-global logger, which is nil until
// log.Init runs; several code paths (the density ledger's store-error warning,
// the calibration probe's failure warning) call it directly. Initializing here
// — before m.Run dispatches any test — keeps those paths from nil-panicking
// under test, and a single Init before the test run avoids the -race window
// that per-test Init would open.
func TestMain(m *testing.M) {
	log.Init(&log.Config{})
	os.Exit(m.Run())
}
