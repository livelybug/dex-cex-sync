package db

import (
	"fmt"
	"strings"
	"time"
)

type PriceSnapshotRow struct {
	ID           int64     `json:"id"`
	PoolAddress  string    `json:"pool_address"`
	PoolVersion  string    `json:"pool_version"`
	Pair         string    `json:"pair"`
	ChainPrice   float64   `json:"chain_price"`
	BinancePrice float64   `json:"binance_price"`
	Deviation    float64   `json:"deviation"`
	BlockNumber  uint64    `json:"block_number"`
	Timestamp    time.Time `json:"timestamp"`
}

type SwapEventRow struct {
	ID          int64     `json:"id"`
	BlockNumber uint64    `json:"block_number"`
	TxHash      string    `json:"tx_hash"`
	LogIndex    uint      `json:"log_index"`
	PoolAddress string    `json:"pool_address"`
	Sender      string    `json:"sender"`
	Amount0In   string    `json:"amount0_in"`
	Amount1In   string    `json:"amount1_in"`
	Amount0Out  string    `json:"amount0_out"`
	Amount1Out  string    `json:"amount1_out"`
	Timestamp   time.Time `json:"timestamp"`
}

// CorrectionLogRow mirrors a correction_logs row for API consumers.
type CorrectionLogRow struct {
	ID            int64     `json:"id"`
	PoolAddress   string    `json:"pool_address"`
	PoolVersion   string    `json:"pool_version"`
	DetectedPrice float64   `json:"detected_price"`
	TargetPrice   float64   `json:"target_price"`
	Deviation     float64   `json:"deviation"`
	Action        string    `json:"action"`
	AmountIn      string    `json:"amount_in"`
	AmountOut     string    `json:"amount_out"`
	TxHash        string    `json:"tx_hash"`
	Success       bool      `json:"success"`
	ErrorMsg      string    `json:"error_msg"`
	Timestamp     time.Time `json:"timestamp"`
}

func (s *Store) QueryPriceHistory(poolVersion, pair string, hours int) ([]PriceSnapshotRow, error) {
	if hours <= 0 {
		hours = 1
	}

	query := `SELECT id, pool_address, pool_version, pair, chain_price, binance_price, deviation, block_number, timestamp
		FROM price_snapshots
		WHERE timestamp >= datetime('now', ?||' hours')`
	args := []any{fmt.Sprintf("-%d", hours)}

	if poolVersion != "" {
		query += " AND pool_version = ?"
		args = append(args, poolVersion)
	}
	if pair != "" {
		query += " AND pair = ?"
		args = append(args, NormalizePairName(pair))
	}

	query += " ORDER BY timestamp ASC"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query price history: %w", err)
	}
	defer rows.Close()

	results := make([]PriceSnapshotRow, 0)
	for rows.Next() {
		row, err := scanPriceSnapshotRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan price history row: %w", err)
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate price history rows: %w", err)
	}

	return results, nil
}

func (s *Store) QuerySwapEvents(address string) ([]SwapEventRow, error) {
	query := `SELECT id, block_number, tx_hash, log_index, pool_address, sender, amount0_in, amount1_in, amount0_out, amount1_out, timestamp
		FROM swap_events`
	args := []any{}
	if address != "" {
		query += " WHERE lower(sender) = lower(?)"
		args = append(args, address)
	}
	query += " ORDER BY block_number DESC, log_index DESC"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query swap events: %w", err)
	}
	defer rows.Close()

	results := make([]SwapEventRow, 0)
	for rows.Next() {
		row, err := scanSwapEventRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan swap event row: %w", err)
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate swap event rows: %w", err)
	}

	return results, nil
}

// QueryCorrectionLogs returns correction attempts, newest first, optionally
// filtered by pool address.
func (s *Store) QueryCorrectionLogs(poolAddress string) ([]CorrectionLogRow, error) {
	query := `SELECT id, pool_address, pool_version, detected_price, target_price, deviation,
		action, amount_in, amount_out, tx_hash, success, error_msg, timestamp
		FROM correction_logs`
	args := []any{}
	if poolAddress != "" {
		query += " WHERE lower(pool_address) = lower(?)"
		args = append(args, poolAddress)
	}
	query += " ORDER BY timestamp DESC"

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query correction logs: %w", err)
	}
	defer rows.Close()

	results := make([]CorrectionLogRow, 0)
	for rows.Next() {
		row, err := scanCorrectionLogRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan correction log row: %w", err)
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate correction log rows: %w", err)
	}

	return results, nil
}

func scanCorrectionLogRow(scan scanFunc) (CorrectionLogRow, error) {
	var row CorrectionLogRow
	var rawTimestamp string
	if err := scan(
		&row.ID, &row.PoolAddress, &row.PoolVersion,
		&row.DetectedPrice, &row.TargetPrice, &row.Deviation,
		&row.Action, &row.AmountIn, &row.AmountOut,
		&row.TxHash, &row.Success, &row.ErrorMsg, &rawTimestamp,
	); err != nil {
		return CorrectionLogRow{}, err
	}
	timestamp, err := parseSQLiteTime(rawTimestamp)
	if err != nil {
		return CorrectionLogRow{}, err
	}
	row.Timestamp = timestamp
	return row, nil
}

func (s *Store) GetUniqueSenders() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT sender FROM swap_events ORDER BY sender ASC`)
	if err != nil {
		return nil, fmt.Errorf("failed to query unique senders: %w", err)
	}
	defer rows.Close()

	senders := make([]string, 0)
	for rows.Next() {
		var sender string
		if err := rows.Scan(&sender); err != nil {
			return nil, fmt.Errorf("failed to scan unique sender: %w", err)
		}
		senders = append(senders, sender)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate unique senders: %w", err)
	}

	return senders, nil
}

func (s *Store) GetLatestPriceSnapshots() ([]PriceSnapshotRow, error) {
	rows, err := s.db.Query(`SELECT ps.id, ps.pool_address, ps.pool_version, ps.pair, ps.chain_price, ps.binance_price, ps.deviation, ps.block_number, ps.timestamp
		FROM price_snapshots ps
		INNER JOIN (
			SELECT pool_address, pair, MAX(timestamp) AS max_timestamp
			FROM price_snapshots
			GROUP BY pool_address, pair
		) latest
		ON latest.pool_address = ps.pool_address
		AND latest.pair = ps.pair
		AND latest.max_timestamp = ps.timestamp
		ORDER BY ps.pool_address ASC, ps.pair ASC`)
	if err != nil {
		return nil, fmt.Errorf("failed to query latest price snapshots: %w", err)
	}
	defer rows.Close()

	results := make([]PriceSnapshotRow, 0)
	for rows.Next() {
		row, err := scanPriceSnapshotRow(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("failed to scan latest price snapshot row: %w", err)
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate latest price snapshot rows: %w", err)
	}

	return results, nil
}

func (s *Store) GetLatestCorrections() (map[string]time.Time, error) {
	rows, err := s.db.Query(`SELECT pool_address, MAX(timestamp) FROM correction_logs WHERE success = 1 GROUP BY pool_address`)
	if err != nil {
		return nil, fmt.Errorf("failed to query latest corrections: %w", err)
	}
	defer rows.Close()

	results := make(map[string]time.Time)
	for rows.Next() {
		var poolAddress string
		var rawTimestamp string
		if err := rows.Scan(&poolAddress, &rawTimestamp); err != nil {
			return nil, fmt.Errorf("failed to scan latest correction row: %w", err)
		}
		timestamp, err := parseSQLiteTime(rawTimestamp)
		if err != nil {
			return nil, fmt.Errorf("failed to parse latest correction timestamp: %w", err)
		}
		results[poolAddress] = timestamp
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to iterate latest correction rows: %w", err)
	}

	return results, nil
}

type scanFunc func(dest ...any) error

func scanPriceSnapshotRow(scan scanFunc) (PriceSnapshotRow, error) {
	var row PriceSnapshotRow
	var rawTimestamp string
	if err := scan(
		&row.ID,
		&row.PoolAddress,
		&row.PoolVersion,
		&row.Pair,
		&row.ChainPrice,
		&row.BinancePrice,
		&row.Deviation,
		&row.BlockNumber,
		&rawTimestamp,
	); err != nil {
		return PriceSnapshotRow{}, err
	}
	timestamp, err := parseSQLiteTime(rawTimestamp)
	if err != nil {
		return PriceSnapshotRow{}, err
	}
	row.Timestamp = timestamp
	return row, nil
}

func scanSwapEventRow(scan scanFunc) (SwapEventRow, error) {
	var row SwapEventRow
	var rawTimestamp string
	if err := scan(
		&row.ID,
		&row.BlockNumber,
		&row.TxHash,
		&row.LogIndex,
		&row.PoolAddress,
		&row.Sender,
		&row.Amount0In,
		&row.Amount1In,
		&row.Amount0Out,
		&row.Amount1Out,
		&rawTimestamp,
	); err != nil {
		return SwapEventRow{}, err
	}
	timestamp, err := parseSQLiteTime(rawTimestamp)
	if err != nil {
		return SwapEventRow{}, err
	}
	row.Timestamp = timestamp
	return row, nil
}

// NormalizePairName converts frontend pair format ("BTC-USDT") to
// the database format ("btc_usdt"). It lowercases and replaces hyphens with underscores.
func NormalizePairName(pair string) string {
	return strings.ToLower(strings.ReplaceAll(pair, "-", "_"))
}

func parseSQLiteTime(value string) (time.Time, error) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		// modernc.org/sqlite stores time.Time via Time.String().
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05",
	}

	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("unsupported timestamp format: %s", value)
}
