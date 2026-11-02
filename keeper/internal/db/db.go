package db

import (
	"database/sql"
	"fmt"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// Store wraps a SQLite database connection for Keeper data.
type Store struct {
	db *sql.DB
}

// NewStore opens (or creates) the SQLite database at the given path and
// applies any pending migrations.
func NewStore(path string) (*Store, error) {
	database, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("failed to open sqlite database: %w", err)
	}

	if path == ":memory:" {
		database.SetMaxOpenConns(1)
		database.SetMaxIdleConns(1)
	}

	// Enable WAL mode for better concurrent read performance.
	if _, err := database.Exec("PRAGMA journal_mode=WAL"); err != nil {
		return nil, fmt.Errorf("failed to set journal mode: %w", err)
	}

	// Enable foreign keys.
	if _, err := database.Exec("PRAGMA foreign_keys=ON"); err != nil {
		return nil, fmt.Errorf("failed to enable foreign keys: %w", err)
	}

	s := &Store{db: database}
	if err := s.migrate(); err != nil {
		return nil, fmt.Errorf("database migration failed: %w", err)
	}

	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// DB returns the underlying *sql.DB for use by other packages.
func (s *Store) DB() *sql.DB {
	return s.db
}

// migrate applies database migrations in order.
func (s *Store) migrate() error {
	// Ensure the migrations tracking table exists.
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		return fmt.Errorf("failed to create migrations table: %w", err)
	}

	migrations := []struct {
		version int
		sql     string
	}{
		{1, createSwapEventsTable},
		{2, createCorrectionLogsTable},
		{3, createPriceSnapshotsTable},
		{4, createIndexes},
		{5, createScanStateTable},
	}

	for _, m := range migrations {
		var exists int
		err := s.db.QueryRow("SELECT COUNT(*) FROM migrations WHERE version = ?", m.version).Scan(&exists)
		if err != nil {
			return fmt.Errorf("failed to check migration version %d: %w", m.version, err)
		}
		if exists > 0 {
			continue
		}

		if _, err := s.db.Exec(m.sql); err != nil {
			return fmt.Errorf("failed to apply migration %d: %w", m.version, err)
		}

		if _, err := s.db.Exec("INSERT INTO migrations (version) VALUES (?)", m.version); err != nil {
			return fmt.Errorf("failed to record migration %d: %w", m.version, err)
		}
	}

	return nil
}

// InsertSwapEvent stores a new swap event.
func (s *Store) InsertSwapEvent(
	blockNumber uint64, txHash string, logIndex uint,
	poolAddress string, sender string,
	amount0In, amount1In, amount0Out, amount1Out string,
	timestamp time.Time,
) error {
	_, err := s.db.Exec(`INSERT INTO swap_events
		(block_number, tx_hash, log_index, pool_address, sender,
		 amount0_in, amount1_in, amount0_out, amount1_out, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		blockNumber, txHash, logIndex, poolAddress, sender,
		amount0In, amount1In, amount0Out, amount1Out, timestamp,
	)
	if err != nil {
		return fmt.Errorf("failed to insert swap event: %w", err)
	}
	return nil
}

// InsertPriceSnapshot stores a price data point.
func (s *Store) InsertPriceSnapshot(
	poolAddress, poolVersion, pair string,
	chainPrice, binancePrice, deviation float64,
	blockNumber uint64,
	timestamp time.Time,
) error {
	_, err := s.db.Exec(`INSERT INTO price_snapshots
		(pool_address, pool_version, pair, chain_price, binance_price,
		 deviation, block_number, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		poolAddress, poolVersion, pair, chainPrice, binancePrice,
		deviation, blockNumber, timestamp,
	)
	if err != nil {
		return fmt.Errorf("failed to insert price snapshot: %w", err)
	}
	return nil
}

// InsertCorrectionLog stores a correction attempt record.
func (s *Store) InsertCorrectionLog(
	poolAddress, poolVersion string,
	detectedPrice, targetPrice, deviation float64,
	action, amountIn, amountOut, txHash string,
	success bool,
	errorMsg string,
	timestamp time.Time,
) error {
	_, err := s.db.Exec(`INSERT INTO correction_logs
		(pool_address, pool_version, detected_price, target_price, deviation,
		 action, amount_in, amount_out, tx_hash, success, error_msg, timestamp)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		poolAddress, poolVersion, detectedPrice, targetPrice, deviation,
		action, amountIn, amountOut, txHash, success, errorMsg, timestamp,
	)
	if err != nil {
		return fmt.Errorf("failed to insert correction log: %w", err)
	}
	return nil
}

// GetLastScannedBlock returns the V2 event scanner's persisted position —
// the highest block whose logs have been scanned. Issue #53 moved this from
// the price_snapshots high-water mark to the scanner's own cursor: with
// per-pool check intervals the scanner can lag the snapshot cadence, and
// reseeding from snapshots silently skipped the lagging blocks after a
// restart. Returns 0 if nothing has been scanned yet.
func (s *Store) GetLastScannedBlock() (uint64, error) {
	var block sql.NullInt64
	err := s.db.QueryRow("SELECT last_scanned FROM scan_state WHERE id = 1").Scan(&block)
	if err != nil {
		return 0, fmt.Errorf("failed to get last scanned block: %w", err)
	}
	if !block.Valid {
		return 0, nil
	}
	return uint64(block.Int64), nil
}

// SetLastScannedBlock persists the scanner's position (issue #53).
func (s *Store) SetLastScannedBlock(blockNumber uint64) error {
	_, err := s.db.Exec(`
		INSERT INTO scan_state (id, last_scanned) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET last_scanned = excluded.last_scanned`,
		blockNumber,
	)
	if err != nil {
		return fmt.Errorf("failed to set last scanned block: %w", err)
	}
	return nil
}

// SQL statements for table creation.

const createSwapEventsTable = `
CREATE TABLE IF NOT EXISTS swap_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	block_number INTEGER NOT NULL,
	tx_hash TEXT NOT NULL,
	log_index INTEGER NOT NULL DEFAULT 0,
	pool_address TEXT NOT NULL,
	sender TEXT NOT NULL,
	amount0_in TEXT NOT NULL DEFAULT '0',
	amount1_in TEXT NOT NULL DEFAULT '0',
	amount0_out TEXT NOT NULL DEFAULT '0',
	amount1_out TEXT NOT NULL DEFAULT '0',
	timestamp TEXT NOT NULL
)`

const createCorrectionLogsTable = `
CREATE TABLE IF NOT EXISTS correction_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	pool_address TEXT NOT NULL,
	pool_version TEXT NOT NULL DEFAULT '',
	detected_price REAL NOT NULL DEFAULT 0,
	target_price REAL NOT NULL DEFAULT 0,
	deviation REAL NOT NULL DEFAULT 0,
	action TEXT NOT NULL DEFAULT '',
	amount_in TEXT NOT NULL DEFAULT '0',
	amount_out TEXT NOT NULL DEFAULT '0',
	tx_hash TEXT NOT NULL DEFAULT '',
	success INTEGER NOT NULL DEFAULT 0,
	error_msg TEXT NOT NULL DEFAULT '',
	timestamp TEXT NOT NULL
)`

const createPriceSnapshotsTable = `
CREATE TABLE IF NOT EXISTS price_snapshots (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	pool_address TEXT NOT NULL,
	pool_version TEXT NOT NULL DEFAULT '',
	pair TEXT NOT NULL DEFAULT '',
	chain_price REAL NOT NULL DEFAULT 0,
	binance_price REAL NOT NULL DEFAULT 0,
	deviation REAL NOT NULL DEFAULT 0,
	block_number INTEGER NOT NULL DEFAULT 0,
	timestamp TEXT NOT NULL
)`

const createIndexes = `
CREATE INDEX IF NOT EXISTS idx_swap_events_block ON swap_events(block_number);
CREATE INDEX IF NOT EXISTS idx_swap_events_pool ON swap_events(pool_address);
CREATE INDEX IF NOT EXISTS idx_swap_events_sender ON swap_events(sender);
CREATE INDEX IF NOT EXISTS idx_swap_events_tx ON swap_events(tx_hash);

CREATE INDEX IF NOT EXISTS idx_correction_logs_pool ON correction_logs(pool_address);
CREATE INDEX IF NOT EXISTS idx_correction_logs_time ON correction_logs(timestamp);

CREATE INDEX IF NOT EXISTS idx_price_snapshots_pool ON price_snapshots(pool_address);
CREATE INDEX IF NOT EXISTS idx_price_snapshots_pair ON price_snapshots(pair);
CREATE INDEX IF NOT EXISTS idx_price_snapshots_block ON price_snapshots(block_number);
`

// createScanStateTable persists the V2 event scanner's own position. Seeded
// from price_snapshots for pre-#53 databases, where the scan position was
// approximated by the snapshot high-water mark.
const createScanStateTable = `
CREATE TABLE IF NOT EXISTS scan_state (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	last_scanned INTEGER NOT NULL DEFAULT 0
);
INSERT INTO scan_state (id, last_scanned)
SELECT 1, COALESCE(MAX(block_number), 0) FROM price_snapshots
WHERE NOT EXISTS (SELECT 1 FROM scan_state);
`
