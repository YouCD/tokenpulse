package database

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/youcd/toolkit/log"
)

// DB holds the GORM database instance
var DB *gorm.DB

// InitDB initializes the database connection
// Uses pure Go SQLite (no CGO required).
// logLevel is the app-wide level from main: "debug" logs every SQL statement
// through the unified zap logger, other levels keep SQL silent.
func InitDB(dataDir, logLevel string) (*gorm.DB, error) {
	// SQLite database path
	dbPath := filepath.Join(dataDir, "tokenpulse.db")

	// Migrate legacy llm-speed.db (rename db + WAL sidecar files) so
	// existing data carries over to the new name.
	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		legacy := filepath.Join(dataDir, "llm-speed.db")
		if _, err2 := os.Stat(legacy); err2 == nil {
			for _, suffix := range []string{"", "-wal", "-shm"} {
				if _, err := os.Stat(legacy + suffix); err == nil {
					_ = os.Rename(legacy+suffix, dbPath+suffix)
				}
			}
		}
	}

	// Configure GORM
	// SQL logging goes through the unified zap logger instead of gorm's
	// stdout writer: at the default "info" level SQL stays silent, bumping
	// the global level to debug (log.SetLogLevel("debug")) prints every
	// statement with colour + elapsed; 200ms marks slow queries red.
	config := &gorm.Config{
		Logger: log.NewGormLogger(200*time.Millisecond, logLevel),
		// Disable foreign key constraints for better compatibility
		DisableForeignKeyConstraintWhenMigrating: true,
	}

	// Use pure Go SQLite driver (github.com/glebarez/sqlite).
	//
	// Pragma notes:
	//   - busy_timeout(5000): writers wait instead of failing while another
	//     connection holds the write lock (WAL still allows only one writer).
	//   - journal_mode(WAL): readers never block the writer.
	//   - synchronous(NORMAL): with WAL, NORMAL skips the per-commit fsync —
	//     the standard WAL pairing. A crash loses at most the tail of the WAL
	//     (corruption-free), which is an acceptable trade for benchmark rows;
	//     it removes one fsync per commit from every persist/merge/recheck.
	db, err := gorm.Open(sqlite.Open(dbPath+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"), config)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Bound the pool: SQLite serialises writers anyway (one write lock), so
	// extra open connections only add lock contention and fd churn. A small
	// pool keeps concurrent API reads flowing while a run persists, without
	// piling up busy-timeout retries.
	if sqlDB, derr := db.DB(); derr == nil {
		sqlDB.SetMaxOpenConns(4)
		sqlDB.SetMaxIdleConns(4)
		sqlDB.SetConnMaxLifetime(0)
	}

	// Auto-migrate schema
	if err := autoMigrate(db); err != nil {
		return nil, fmt.Errorf("failed to migrate database: %w", err)
	}

	DB = db
	return db, nil
}

// autoMigrate runs automatic database schema migration
func autoMigrate(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&BenchmarkRun{},
		&BenchmarkPoint{},
		&BenchmarkRequest{},
		&DensityObsRow{},
		&PointRevision{},
		&Provider{},         // 新增：供应商表
		&RunGroup{},         // 用户自定义运行分组
		&BenchmarkPayload{}, // 取证报文索引（内容寻址 blob）
	); err != nil {
		return fmt.Errorf("auto migrate failed: %w", err)
	}
	dropRetiredColumns(db)
	return nil
}

// dropRetiredColumns removes columns whose Go field no longer exists.
//
// AutoMigrate only ever adds columns, so a retired field leaves its column
// behind. That is not harmless litter: re-adding a field with the same column
// name later would silently resurrect whatever stale values the old column
// held, and nobody would notice.
//
// benchmark_runs.display_name is retired. It carried no user data — every
// non-empty value in it was the frontend's derived "model · scenario" fallback
// written back on page load — so dropping it loses nothing.
func dropRetiredColumns(db *gorm.DB) {
	// HasColumn works from a bare table name — it is a sqlite_master lookup.
	if !db.Migrator().HasColumn("benchmark_runs", "display_name") {
		return
	}

	// Deliberately raw SQL rather than Migrator().DropColumn. That method
	// recreates the whole table from the Go schema, and it panics when handed a
	// table name instead of a model: recreateTable calls
	// stmt.Schema.LookUpField, and the schema is nil for a bare name, so the
	// call dereferences a nil pointer. Handing it the model would work, but it
	// would rebuild benchmark_runs and every index on it to drop one column.
	// SQLite has supported ALTER TABLE ... DROP COLUMN since 3.35, and the
	// driver bundles a recent enough build.
	if err := db.Exec("ALTER TABLE benchmark_runs DROP COLUMN display_name").Error; err != nil {
		// Not fatal. Refusing to start the server over a leftover column would
		// be worse than leaving it; the column is simply unused from here on.
		log.GetLogger().Warnf("could not drop retired column benchmark_runs.display_name: %v", err)
		return
	}
	log.GetLogger().Infof("dropped retired column benchmark_runs.display_name")
}

// CloseDB closes the database connection
func CloseDB() error {
	if DB != nil {
		sqlDB, err := DB.DB()
		if err != nil {
			return fmt.Errorf("failed to get underlying sql.DB: %w", err)
		}
		if err := sqlDB.Close(); err != nil {
			return fmt.Errorf("failed to close database: %w", err)
		}
	}
	return nil
}
