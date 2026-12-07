// Copyright 2021-2026
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package portfolio

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/broker"
	"github.com/penny-vault/pvbt/data"
	_ "modernc.org/sqlite"
)

const schemaVersion = "10"

// noTargetsSchemaVersion is the schema before target weights were saved.
// FromSQLite still reads it; an account read from it has no batch or
// predicted targets.
const noTargetsSchemaVersion = "9"

// noFeesSchemaVersion is the schema before transactions had a fees column.
// FromSQLite still reads it, with every transaction's Fees set to zero.
const noFeesSchemaVersion = "8"

// legacySchemaVersion is the previous schema, still accepted by FromSQLite.
// It predates the trade_details table, so an account read from it has no
// completed round-trip trades.
const legacySchemaVersion = "7"

// tradeTimeFormat stores trade entry and exit times with their full
// timestamp and offset, since intraday strategies open and close positions
// on the same day.
const tradeTimeFormat = time.RFC3339Nano

const dateFormat = "2006-01-02"

const createSchema = `
CREATE TABLE metadata (
    key   TEXT PRIMARY KEY,
    value TEXT
);

CREATE TABLE perf_data (
    date      TEXT NOT NULL,
    metric    TEXT NOT NULL,
    value     REAL NOT NULL
);

CREATE TABLE batches (
    batch_id    INTEGER PRIMARY KEY,
    timestamp   INTEGER NOT NULL,
    has_targets INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX idx_batches_timestamp ON batches(timestamp);

CREATE TABLE targets (
    batch_id INTEGER NOT NULL,
    ticker   TEXT NOT NULL,
    figi     TEXT NOT NULL,
    weight   REAL NOT NULL
);

CREATE INDEX idx_targets_batch ON targets(batch_id);

CREATE TABLE transactions (
    batch_id      INTEGER NOT NULL DEFAULT 0,
    date          TEXT NOT NULL,
    type          TEXT NOT NULL,
    ticker        TEXT,
    figi          TEXT,
    quantity      REAL,
    price         REAL,
    amount        REAL,
    fees          REAL NOT NULL DEFAULT 0,
    qualified     INTEGER,
    justification TEXT
);

CREATE TABLE holdings (
    asset_ticker TEXT NOT NULL,
    asset_figi   TEXT NOT NULL,
    quantity     REAL NOT NULL,
    avg_cost     REAL NOT NULL,
    market_value REAL NOT NULL
);

CREATE TABLE tax_lots (
    asset_ticker TEXT NOT NULL,
    asset_figi   TEXT NOT NULL,
    date         TEXT NOT NULL,
    quantity     REAL NOT NULL,
    price        REAL NOT NULL,
    id           TEXT NOT NULL DEFAULT ''
);

CREATE TABLE metrics (
    date   TEXT NOT NULL,
    name   TEXT NOT NULL,
    window TEXT NOT NULL,
    value  REAL
);

CREATE INDEX idx_metrics_date ON metrics(date);
CREATE INDEX idx_metrics_name ON metrics(name);
CREATE INDEX idx_transactions_date ON transactions(date);
CREATE INDEX idx_transactions_batch ON transactions(batch_id);

CREATE TABLE annotations (
    batch_id  INTEGER NOT NULL DEFAULT 0,
    timestamp INTEGER NOT NULL,
    key       TEXT NOT NULL,
    value     TEXT NOT NULL
);

CREATE INDEX idx_annotations_timestamp ON annotations(timestamp);
CREATE INDEX idx_annotations_batch ON annotations(batch_id);

CREATE TABLE positions_daily (
    date         TEXT NOT NULL,
    ticker       TEXT NOT NULL,
    figi         TEXT NOT NULL,
    market_value REAL NOT NULL,
    quantity     REAL NOT NULL,
    PRIMARY KEY (date, ticker, figi)
);

CREATE INDEX idx_positions_daily_ticker ON positions_daily(ticker, date);

CREATE TABLE prediction (
    date        TEXT NOT NULL,
    has_targets INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE predicted_targets (
    ticker TEXT NOT NULL,
    figi   TEXT NOT NULL,
    weight REAL NOT NULL
);

CREATE TABLE predicted_transactions (
    date          TEXT NOT NULL,
    type          TEXT NOT NULL,
    ticker        TEXT,
    figi          TEXT,
    quantity      REAL,
    price         REAL,
    amount        REAL,
    fees          REAL NOT NULL DEFAULT 0,
    justification TEXT
);

CREATE TABLE predicted_holdings (
    asset_ticker TEXT NOT NULL,
    asset_figi   TEXT NOT NULL,
    quantity     REAL NOT NULL,
    market_value REAL NOT NULL
);

CREATE TABLE predicted_annotations (
    key   TEXT NOT NULL,
    value TEXT NOT NULL
);

CREATE TABLE trade_details (
    asset_ticker TEXT NOT NULL,
    asset_figi   TEXT NOT NULL,
    entry_time   TEXT NOT NULL,
    exit_time    TEXT NOT NULL,
    entry_price  REAL NOT NULL,
    exit_price   REAL NOT NULL,
    quantity     REAL NOT NULL,
    pnl          REAL NOT NULL,
    hold_days    REAL NOT NULL,
    mfe          REAL NOT NULL,
    mae          REAL NOT NULL,
    direction    TEXT NOT NULL
);
`

// transactionTypeToString maps a TransactionType to its lowercase string
// representation for storage.
func transactionTypeToString(txnType asset.TransactionType) string {
	switch txnType {
	case asset.BuyTransaction:
		return "buy"
	case asset.SellTransaction:
		return "sell"
	case asset.DividendTransaction:
		return "dividend"
	case asset.FeeTransaction:
		return "fee"
	case asset.DepositTransaction:
		return "deposit"
	case asset.WithdrawalTransaction:
		return "withdrawal"
	case asset.SplitTransaction:
		return "split"
	case asset.InterestTransaction:
		return "interest"
	case asset.JournalTransaction:
		return "journal"
	default:
		return fmt.Sprintf("unknown(%d)", int(txnType))
	}
}

// stringToTransactionType maps a lowercase string back to a TransactionType.
func stringToTransactionType(str string) (asset.TransactionType, error) {
	switch str {
	case "buy":
		return asset.BuyTransaction, nil
	case "sell":
		return asset.SellTransaction, nil
	case "dividend":
		return asset.DividendTransaction, nil
	case "fee":
		return asset.FeeTransaction, nil
	case "deposit":
		return asset.DepositTransaction, nil
	case "withdrawal":
		return asset.WithdrawalTransaction, nil
	case "split":
		return asset.SplitTransaction, nil
	case "interest":
		return asset.InterestTransaction, nil
	case "journal":
		return asset.JournalTransaction, nil
	default:
		return 0, fmt.Errorf("unknown transaction type: %q", str)
	}
}

// ToSQLite serializes the account state to a SQLite database at the given path.
// The database is created fresh; if a file already exists at path it is
// overwritten.
func (a *Account) ToSQLite(path string) error {
	// sql.Open does not truncate an existing database; without the remove,
	// a second write to the same path fails at CREATE TABLE.
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove existing sqlite file: %w", err)
	}

	database, err := sql.Open("sqlite", path)
	if err != nil {
		return fmt.Errorf("open sqlite: %w", err)
	}
	defer database.Close()

	dbTx, err := database.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	defer func() {
		if rollbackErr := dbTx.Rollback(); rollbackErr != nil {
			_ = rollbackErr
		}
	}()

	// Create schema.
	if _, err := dbTx.Exec(createSchema); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}

	// Write metadata.
	if err := a.writeMetadata(dbTx); err != nil {
		return err
	}

	// Write perf data.
	if err := a.writePerfData(dbTx); err != nil {
		return err
	}

	// Write per-asset daily positions.
	if err := a.writePositionsDaily(dbTx); err != nil {
		return err
	}

	// Write transactions.
	if err := a.writeTransactions(dbTx); err != nil {
		return err
	}

	// Write batches.
	if err := a.writeBatches(dbTx); err != nil {
		return err
	}

	// Write holdings.
	if err := a.writeHoldings(dbTx); err != nil {
		return err
	}

	// Write tax lots.
	if err := a.writeTaxLots(dbTx); err != nil {
		return err
	}

	// Write metrics.
	if err := a.writeMetrics(dbTx); err != nil {
		return err
	}

	// Write annotations.
	if err := a.writeAnnotations(dbTx); err != nil {
		return err
	}

	// Write prediction.
	if err := a.writeTradeDetails(dbTx); err != nil {
		return err
	}

	if err := a.writePrediction(dbTx); err != nil {
		return err
	}

	if err := dbTx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}

	return nil
}

func (a *Account) writeMetadata(tx *sql.Tx) error {
	stmt, err := tx.Prepare("INSERT INTO metadata (key, value) VALUES (?, ?)")
	if err != nil {
		return fmt.Errorf("prepare metadata: %w", err)
	}
	defer stmt.Close()

	// Schema version.
	if _, err := stmt.Exec("schema_version", schemaVersion); err != nil {
		return fmt.Errorf("insert schema_version: %w", err)
	}

	// Cash.
	if _, err := stmt.Exec("cash", strconv.FormatFloat(a.cash, 'f', -1, 64)); err != nil {
		return fmt.Errorf("insert cash: %w", err)
	}

	// Perf data frequency.
	if a.perfData != nil {
		if _, err := stmt.Exec("perf_data_frequency", a.perfData.Frequency().String()); err != nil {
			return fmt.Errorf("insert perf_data_frequency: %w", err)
		}
	}

	// Benchmark identity.
	if a.benchmark != (asset.Asset{}) {
		if _, err := stmt.Exec("benchmark_ticker", a.benchmark.Ticker); err != nil {
			return fmt.Errorf("insert benchmark_ticker: %w", err)
		}

		if _, err := stmt.Exec("benchmark_figi", a.benchmark.CompositeFigi); err != nil {
			return fmt.Errorf("insert benchmark_figi: %w", err)
		}
	}

	// Risk-free identity (always FRED:DGS3MO).
	if _, err := stmt.Exec("risk_free_ticker", "FRED:DGS3MO"); err != nil {
		return fmt.Errorf("insert risk_free_ticker: %w", err)
	}

	if _, err := stmt.Exec("risk_free_figi", ""); err != nil {
		return fmt.Errorf("insert risk_free_figi: %w", err)
	}

	// User metadata.
	for k, v := range a.metadata {
		if _, err := stmt.Exec(k, v); err != nil {
			return fmt.Errorf("insert metadata %q: %w", k, err)
		}
	}

	return nil
}

func (a *Account) writePerfData(tx *sql.Tx) error {
	if a.perfData == nil {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO perf_data (date, metric, value) VALUES (?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare perf_data: %w", err)
	}
	defer stmt.Close()

	times := a.perfData.Times()
	for _, m := range a.perfData.MetricList() {
		col := a.perfData.Column(portfolioAsset, m)
		for i, v := range col {
			if !math.IsNaN(v) {
				d := times[i].Format(dateFormat)
				if _, err := stmt.Exec(d, string(m), v); err != nil {
					return fmt.Errorf("insert perf_data: %w", err)
				}
			}
		}
	}

	return nil
}

func (a *Account) writePositionsDaily(tx *sql.Tx) error {
	if a.perfData == nil || len(a.positionMV) == 0 {
		return nil
	}

	stmt, err := tx.Prepare(`INSERT INTO positions_daily (date, ticker, figi, market_value, quantity) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare positions_daily: %w", err)
	}
	defer stmt.Close()

	times := a.perfData.Times()

	assets := make([]asset.Asset, 0, len(a.positionMV))
	for ast := range a.positionMV {
		assets = append(assets, ast)
	}

	sort.Slice(assets, func(ii, jj int) bool {
		if assets[ii].Ticker != assets[jj].Ticker {
			return assets[ii].Ticker < assets[jj].Ticker
		}

		return assets[ii].CompositeFigi < assets[jj].CompositeFigi
	})

	for _, ast := range assets {
		mvCol := a.positionMV[ast]
		qtyCol := a.positionQty[ast]

		for ti := range times {
			if ti >= len(mvCol) || ti >= len(qtyCol) {
				break
			}

			mv, qty := mvCol[ti], qtyCol[ti]
			if math.IsNaN(mv) && math.IsNaN(qty) {
				continue
			}

			if math.IsNaN(mv) {
				mv = 0
			}

			if math.IsNaN(qty) {
				qty = 0
			}

			dateStr := times[ti].Format(dateFormat)
			if _, err := stmt.Exec(dateStr, ast.Ticker, ast.CompositeFigi, mv, qty); err != nil {
				return fmt.Errorf("insert positions_daily: %w", err)
			}
		}
	}

	return nil
}

func (a *Account) writeTransactions(tx *sql.Tx) error {
	if len(a.transactions) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO transactions (batch_id, date, type, ticker, figi, quantity, price, amount, fees, qualified, justification) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare transactions: %w", err)
	}
	defer stmt.Close()

	for _, txn := range a.transactions {
		dateStr := txn.Date.Format(dateFormat)
		typStr := transactionTypeToString(txn.Type)

		qualified := 0
		if txn.Qualified {
			qualified = 1
		}

		if _, err := stmt.Exec(
			txn.BatchID,
			dateStr, typStr,
			txn.Asset.Ticker, txn.Asset.CompositeFigi,
			txn.Qty, txn.Price, txn.Amount, txn.Fees,
			qualified,
			sql.NullString{String: txn.Justification, Valid: txn.Justification != ""},
		); err != nil {
			return fmt.Errorf("insert transaction: %w", err)
		}
	}

	return nil
}

func (a *Account) writeBatches(tx *sql.Tx) error {
	if len(a.batches) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO batches (batch_id, timestamp, has_targets) VALUES (?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare batches: %w", err)
	}
	defer stmt.Close()

	targetStmt, err := tx.Prepare("INSERT INTO targets (batch_id, ticker, figi, weight) VALUES (?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare targets: %w", err)
	}
	defer targetStmt.Close()

	for _, rec := range a.batches {
		hasTargets := 0
		if rec.Targets != nil {
			hasTargets = 1
		}

		if _, err := stmt.Exec(rec.BatchID, rec.Timestamp.UnixNano(), hasTargets); err != nil {
			return fmt.Errorf("insert batch: %w", err)
		}

		for _, ast := range sortedTargetAssets(rec.Targets) {
			if _, err := targetStmt.Exec(rec.BatchID, ast.Ticker, ast.CompositeFigi, rec.Targets[ast]); err != nil {
				return fmt.Errorf("insert target for batch %d: %w", rec.BatchID, err)
			}
		}
	}

	return nil
}

// sortedTargetAssets returns the assets of a target book ordered by ticker
// then FIGI, so the saved rows are deterministic.
func sortedTargetAssets(targets map[asset.Asset]float64) []asset.Asset {
	assets := make([]asset.Asset, 0, len(targets))
	for ast := range targets {
		assets = append(assets, ast)
	}

	sort.Slice(assets, func(ii, jj int) bool {
		if assets[ii].Ticker != assets[jj].Ticker {
			return assets[ii].Ticker < assets[jj].Ticker
		}

		return assets[ii].CompositeFigi < assets[jj].CompositeFigi
	})

	return assets
}

func (a *Account) writeHoldings(tx *sql.Tx) error {
	if len(a.holdings) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO holdings (asset_ticker, asset_figi, quantity, avg_cost, market_value) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare holdings: %w", err)
	}
	defer stmt.Close()

	for ast, qty := range a.holdings {
		// Compute average cost from tax lots.
		var avgCost float64

		lots := a.taxLots[ast]
		if len(lots) > 0 {
			var totalCost, totalQty float64
			for _, lot := range lots {
				totalCost += lot.Price * lot.Qty
				totalQty += lot.Qty
			}

			if totalQty > 0 {
				avgCost = totalCost / totalQty
			}
		}

		// Compute market value from latest prices.
		var marketValue float64

		if a.prices != nil {
			v := a.prices.Value(ast, data.MetricClose)
			if !math.IsNaN(v) {
				marketValue = qty * v
			}
		}

		if _, err := stmt.Exec(ast.Ticker, ast.CompositeFigi, qty, avgCost, marketValue); err != nil {
			return fmt.Errorf("insert holding: %w", err)
		}
	}

	return nil
}

func (a *Account) writeTaxLots(tx *sql.Tx) error {
	if len(a.taxLots) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO tax_lots (asset_ticker, asset_figi, date, quantity, price, id) VALUES (?, ?, ?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare tax_lots: %w", err)
	}
	defer stmt.Close()

	for ast, lots := range a.taxLots {
		for _, lot := range lots {
			d := lot.Date.Format(dateFormat)
			if _, err := stmt.Exec(ast.Ticker, ast.CompositeFigi, d, lot.Qty, lot.Price, lot.ID); err != nil {
				return fmt.Errorf("insert tax_lot: %w", err)
			}
		}
	}

	return nil
}

func (a *Account) writeMetrics(tx *sql.Tx) error {
	if len(a.metrics) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO metrics (date, name, window, value) VALUES (?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare metrics: %w", err)
	}
	defer stmt.Close()

	for _, m := range a.metrics {
		d := m.Date.Format(dateFormat)
		if _, err := stmt.Exec(d, m.Name, m.Window, m.Value); err != nil {
			return fmt.Errorf("insert metric: %w", err)
		}
	}

	return nil
}

func (a *Account) writeAnnotations(tx *sql.Tx) error {
	if len(a.annotations) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO annotations (batch_id, timestamp, key, value) VALUES (?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare annotations: %w", err)
	}
	defer stmt.Close()

	for _, ann := range a.annotations {
		if _, err := stmt.Exec(ann.BatchID, ann.Timestamp.UnixNano(), ann.Key, ann.Value); err != nil {
			return fmt.Errorf("insert annotation: %w", err)
		}
	}

	return nil
}

func (a *Account) writePrediction(tx *sql.Tx) error {
	if a.prediction == nil {
		return nil
	}

	hasTargets := 0
	if a.prediction.Targets != nil {
		hasTargets = 1
	}

	if _, err := tx.Exec("INSERT INTO prediction (date, has_targets) VALUES (?, ?)",
		a.prediction.Date.Format(dateFormat), hasTargets); err != nil {
		return fmt.Errorf("insert prediction: %w", err)
	}

	targetStmt, err := tx.Prepare("INSERT INTO predicted_targets (ticker, figi, weight) VALUES (?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare predicted_targets: %w", err)
	}
	defer targetStmt.Close()

	for _, ast := range sortedTargetAssets(a.prediction.Targets) {
		if _, err := targetStmt.Exec(ast.Ticker, ast.CompositeFigi, a.prediction.Targets[ast]); err != nil {
			return fmt.Errorf("insert predicted_target: %w", err)
		}
	}

	txnStmt, err := tx.Prepare("INSERT INTO predicted_transactions (date, type, ticker, figi, quantity, price, amount, fees, justification) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare predicted_transactions: %w", err)
	}
	defer txnStmt.Close()

	for _, txn := range a.prediction.Transactions {
		if _, err := txnStmt.Exec(
			txn.Date.Format(dateFormat),
			transactionTypeToString(txn.Type),
			txn.Asset.Ticker, txn.Asset.CompositeFigi,
			txn.Qty, txn.Price, txn.Amount, txn.Fees,
			sql.NullString{String: txn.Justification, Valid: txn.Justification != ""},
		); err != nil {
			return fmt.Errorf("insert predicted_transaction: %w", err)
		}
	}

	holdingStmt, err := tx.Prepare("INSERT INTO predicted_holdings (asset_ticker, asset_figi, quantity, market_value) VALUES (?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare predicted_holdings: %w", err)
	}
	defer holdingStmt.Close()

	for _, holding := range a.prediction.Holdings {
		if _, err := holdingStmt.Exec(
			holding.Asset.Ticker, holding.Asset.CompositeFigi,
			holding.Quantity, holding.MarketValue,
		); err != nil {
			return fmt.Errorf("insert predicted_holding: %w", err)
		}
	}

	annStmt, err := tx.Prepare("INSERT INTO predicted_annotations (key, value) VALUES (?, ?)")
	if err != nil {
		return fmt.Errorf("prepare predicted_annotations: %w", err)
	}
	defer annStmt.Close()

	for _, ann := range a.prediction.Annotations {
		if _, err := annStmt.Exec(ann.Key, ann.Value); err != nil {
			return fmt.Errorf("insert predicted_annotation: %w", err)
		}
	}

	return nil
}

func (a *Account) readPrediction(db *sql.DB, feesColumn string, savesTargets bool) error {
	var (
		dateStr    string
		hasTargets int
	)

	hasTargetsColumn := "0"
	if savesTargets {
		hasTargetsColumn = "has_targets"
	}

	err := db.QueryRow("SELECT date, "+hasTargetsColumn+" FROM prediction").Scan(&dateStr, &hasTargets)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("query prediction: %w", err)
	}

	predictedDate, err := time.Parse(dateFormat, dateStr)
	if err != nil {
		return fmt.Errorf("parse prediction date: %w", err)
	}

	pred := &Prediction{Date: predictedDate}

	txnRows, err := db.Query("SELECT date, type, ticker, figi, quantity, price, amount, " + feesColumn + ", justification FROM predicted_transactions ORDER BY rowid")
	if err != nil {
		return fmt.Errorf("query predicted_transactions: %w", err)
	}
	defer txnRows.Close()

	for txnRows.Next() {
		var (
			txnDateStr, typStr string
			ticker, figi       sql.NullString
			qty, price, amount sql.NullFloat64
			fees               float64
			justification      sql.NullString
		)

		if err := txnRows.Scan(&txnDateStr, &typStr, &ticker, &figi, &qty, &price, &amount, &fees, &justification); err != nil {
			return fmt.Errorf("scan predicted_transaction: %w", err)
		}

		txnDate, err := time.Parse(dateFormat, txnDateStr)
		if err != nil {
			return fmt.Errorf("parse predicted_transaction date: %w", err)
		}

		txType, err := stringToTransactionType(typStr)
		if err != nil {
			return err
		}

		txn := Transaction{
			Date:          txnDate,
			Type:          txType,
			Qty:           qty.Float64,
			Price:         price.Float64,
			Amount:        amount.Float64,
			Fees:          fees,
			Justification: justification.String,
		}

		if ticker.Valid || figi.Valid {
			txn.Asset = asset.Asset{
				Ticker:        ticker.String,
				CompositeFigi: figi.String,
			}
		}

		pred.Transactions = append(pred.Transactions, txn)
	}

	if err := txnRows.Err(); err != nil {
		return err
	}

	holdingRows, err := db.Query("SELECT asset_ticker, asset_figi, quantity, market_value FROM predicted_holdings ORDER BY asset_ticker, asset_figi")
	if err != nil {
		return fmt.Errorf("query predicted_holdings: %w", err)
	}
	defer holdingRows.Close()

	for holdingRows.Next() {
		var (
			ticker, figi     string
			qty, marketValue float64
		)

		if err := holdingRows.Scan(&ticker, &figi, &qty, &marketValue); err != nil {
			return fmt.Errorf("scan predicted_holding: %w", err)
		}

		pred.Holdings = append(pred.Holdings, PredictedHolding{
			Asset:       asset.Asset{Ticker: ticker, CompositeFigi: figi},
			Quantity:    qty,
			MarketValue: marketValue,
		})
	}

	if err := holdingRows.Err(); err != nil {
		return err
	}

	annRows, err := db.Query("SELECT key, value FROM predicted_annotations ORDER BY rowid")
	if err != nil {
		return fmt.Errorf("query predicted_annotations: %w", err)
	}
	defer annRows.Close()

	for annRows.Next() {
		var ann Annotation

		if err := annRows.Scan(&ann.Key, &ann.Value); err != nil {
			return fmt.Errorf("scan predicted_annotation: %w", err)
		}

		pred.Annotations = append(pred.Annotations, ann)
	}

	if err := annRows.Err(); err != nil {
		return err
	}

	if hasTargets != 0 {
		targets, err := readTargetRows(db, "SELECT ticker, figi, weight FROM predicted_targets ORDER BY rowid")
		if err != nil {
			return fmt.Errorf("read predicted_targets: %w", err)
		}

		pred.Targets = targets
	}

	a.prediction = pred

	return nil
}

// readTargetRows reads (ticker, figi, weight) rows into a target book. The
// result is never nil, so an all-cash book stays distinguishable from a
// batch with no targets.
func readTargetRows(db *sql.DB, query string) (map[asset.Asset]float64, error) {
	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	targets := make(map[asset.Asset]float64)

	for rows.Next() {
		var (
			ticker, figi string
			weight       float64
		)

		if err := rows.Scan(&ticker, &figi, &weight); err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}

		targets[asset.Asset{Ticker: ticker, CompositeFigi: figi}] = weight
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return targets, nil
}

func (a *Account) readAnnotations(db *sql.DB) error {
	rows, err := db.Query("SELECT batch_id, timestamp, key, value FROM annotations ORDER BY timestamp, key")
	if err != nil {
		return fmt.Errorf("query annotations: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			nanos int64
			ann   Annotation
		)

		if err := rows.Scan(&ann.BatchID, &nanos, &ann.Key, &ann.Value); err != nil {
			return fmt.Errorf("scan annotation: %w", err)
		}

		ann.Timestamp = time.Unix(0, nanos).UTC()
		a.annotations = append(a.annotations, ann)
	}

	return rows.Err()
}

// FromSQLite restores an Account from a SQLite database at the given path.
// The database must have been created by ToSQLite with schema_version "10";
// "9", which predates saved target weights; "8", which also predates
// transaction fees; or "7", which also predates saved round-trip trades.
// Fields that require a live broker or price DataFrame (broker, prices,
// registeredMetrics) are not restored.
func FromSQLite(path string) (*Account, error) {
	database, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	defer database.Close()

	// Ping to verify the file exists and is a valid database.
	if err := database.Ping(); err != nil {
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	// Initialize every map that New() initializes: a restored account is
	// documented as resumable, so mutating methods (Record, UpdatePrices)
	// must not panic on nil maps.
	acct := &Account{
		holdings:         make(map[asset.Asset]float64),
		taxLots:          make(map[asset.Asset][]TaxLot),
		shortLots:        make(map[asset.Asset][]TaxLot),
		recentLossSales:  make(map[asset.Asset][]recentLossSale),
		recentBuys:       make(map[asset.Asset][]recentBuy),
		metadata:         make(map[string]string),
		pendingOrders:    make(map[string]broker.Order),
		pendingGroups:    make(map[string]*broker.OrderGroup),
		deferredExits:    make(map[string]OrderGroupSpec),
		substitutions:    make(map[asset.Asset]Substitution),
		excursions:       make(map[asset.Asset]ExcursionRecord),
		seenTransactions: make(map[string]struct{}),
		positionMV:       make(map[asset.Asset][]float64),
		positionQty:      make(map[asset.Asset][]float64),
	}

	// Read metadata.
	if err := acct.readMetadata(database); err != nil {
		return nil, err
	}

	// Verify schema version.
	ver := acct.metadata["schema_version"]
	if ver != schemaVersion && ver != noTargetsSchemaVersion && ver != noFeesSchemaVersion && ver != legacySchemaVersion {
		return nil, fmt.Errorf("unsupported schema version: %q (expected %q, %q, %q or %q)",
			ver, schemaVersion, noTargetsSchemaVersion, noFeesSchemaVersion, legacySchemaVersion)
	}

	// Files from before the fees column read every transaction's fees as 0.
	feesColumn := "fees"
	if ver == noFeesSchemaVersion || ver == legacySchemaVersion {
		feesColumn = "0"
	}

	// Files from before target weights were saved have no targets.
	savesTargets := ver == schemaVersion

	// Restore cash from metadata.
	if cashStr, ok := acct.metadata["cash"]; ok {
		acct.cash, err = strconv.ParseFloat(cashStr, 64)
		if err != nil {
			return nil, fmt.Errorf("parse cash: %w", err)
		}
	}

	// Restore benchmark and risk-free asset identity.
	if ticker, ok := acct.metadata["benchmark_ticker"]; ok {
		acct.benchmark = asset.Asset{
			Ticker:        ticker,
			CompositeFigi: acct.metadata["benchmark_figi"],
		}
	}

	// Remove internal metadata keys so they don't appear in user metadata.
	delete(acct.metadata, "schema_version")
	delete(acct.metadata, "cash")
	delete(acct.metadata, "benchmark_ticker")
	delete(acct.metadata, "benchmark_figi")
	delete(acct.metadata, "risk_free_ticker")
	delete(acct.metadata, "risk_free_figi")
	delete(acct.metadata, "perf_data_frequency")

	// Read perf data.
	if err := acct.readPerfData(database); err != nil {
		return nil, err
	}

	// Read transactions.
	if err := acct.readTransactions(database, feesColumn); err != nil {
		return nil, err
	}

	// Read batches.
	if err := acct.readBatches(database, savesTargets); err != nil {
		return nil, err
	}

	// Read holdings.
	if err := acct.readHoldings(database); err != nil {
		return nil, err
	}

	// Read tax lots.
	if err := acct.readTaxLots(database); err != nil {
		return nil, err
	}

	// Read metrics.
	if err := acct.readMetrics(database); err != nil {
		return nil, err
	}

	// Read annotations.
	if err := acct.readAnnotations(database); err != nil {
		return nil, err
	}

	// Read prediction.
	if err := acct.readPrediction(database, feesColumn, savesTargets); err != nil {
		return nil, err
	}

	// Read completed round-trip trades. Version 7 files have no table.
	if ver != legacySchemaVersion {
		if err := acct.readTradeDetails(database); err != nil {
			return nil, err
		}
	}

	return acct, nil
}

func (a *Account) writeTradeDetails(tx *sql.Tx) error {
	if len(a.tradeDetails) == 0 {
		return nil
	}

	stmt, err := tx.Prepare("INSERT INTO trade_details (asset_ticker, asset_figi, entry_time, exit_time, entry_price, exit_price, quantity, pnl, hold_days, mfe, mae, direction) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return fmt.Errorf("prepare trade_details: %w", err)
	}
	defer stmt.Close()

	for _, td := range a.tradeDetails {
		if _, err := stmt.Exec(
			td.Asset.Ticker, td.Asset.CompositeFigi,
			td.EntryDate.Format(tradeTimeFormat), td.ExitDate.Format(tradeTimeFormat),
			td.EntryPrice, td.ExitPrice, td.Qty, td.PnL, td.HoldDays,
			td.MFE, td.MAE, td.Direction.String(),
		); err != nil {
			return fmt.Errorf("insert trade_detail: %w", err)
		}
	}

	return nil
}

func (a *Account) readTradeDetails(db *sql.DB) error {
	rows, err := db.Query("SELECT asset_ticker, asset_figi, entry_time, exit_time, entry_price, exit_price, quantity, pnl, hold_days, mfe, mae, direction FROM trade_details ORDER BY rowid")
	if err != nil {
		return fmt.Errorf("query trade_details: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			ticker, figi, entryStr, exitStr, directionStr string
			td                                            TradeDetail
		)

		if err := rows.Scan(&ticker, &figi, &entryStr, &exitStr,
			&td.EntryPrice, &td.ExitPrice, &td.Qty, &td.PnL, &td.HoldDays,
			&td.MFE, &td.MAE, &directionStr); err != nil {
			return fmt.Errorf("scan trade_detail: %w", err)
		}

		td.Asset = asset.Asset{Ticker: ticker, CompositeFigi: figi}

		if td.EntryDate, err = time.Parse(tradeTimeFormat, entryStr); err != nil {
			return fmt.Errorf("parse trade_detail entry time: %w", err)
		}

		if td.ExitDate, err = time.Parse(tradeTimeFormat, exitStr); err != nil {
			return fmt.Errorf("parse trade_detail exit time: %w", err)
		}

		switch directionStr {
		case TradeLong.String():
			td.Direction = TradeLong
		case TradeShort.String():
			td.Direction = TradeShort
		default:
			return fmt.Errorf("unknown trade direction: %q", directionStr)
		}

		a.tradeDetails = append(a.tradeDetails, td)
	}

	return rows.Err()
}

func (a *Account) readMetadata(db *sql.DB) error {
	rows, err := db.Query("SELECT key, value FROM metadata")
	if err != nil {
		return fmt.Errorf("query metadata: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return fmt.Errorf("scan metadata: %w", err)
		}

		a.metadata[k] = v
	}

	return rows.Err()
}

func (a *Account) readPerfData(db *sql.DB) error {
	rows, err := db.Query("SELECT date, metric, value FROM perf_data ORDER BY date, metric")
	if err != nil {
		return fmt.Errorf("query perf_data: %w", err)
	}
	defer rows.Close()

	type entry struct {
		timestamp  time.Time
		metricName data.Metric
		value      float64
	}

	var entries []entry

	timeSet := make(map[time.Time]bool)

	for rows.Next() {
		var (
			dateStr, metric string
			metricValue     float64
		)

		if err := rows.Scan(&dateStr, &metric, &metricValue); err != nil {
			return fmt.Errorf("scan perf_data: %w", err)
		}

		parsedTime, err := time.Parse(dateFormat, dateStr)
		if err != nil {
			return fmt.Errorf("parse perf_data date: %w", err)
		}

		entries = append(entries, entry{timestamp: parsedTime, metricName: data.Metric(metric), value: metricValue})
		timeSet[parsedTime] = true
	}

	if err := rows.Err(); err != nil {
		return err
	}

	if len(entries) == 0 {
		return nil
	}

	// Build sorted unique times.
	times := make([]time.Time, 0, len(timeSet))
	for ts := range timeSet {
		times = append(times, ts)
	}

	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })

	// Build time index for fast lookup.
	timeIndex := make(map[time.Time]int, len(times))
	for idx, ts := range times {
		timeIndex[ts] = idx
	}

	// Fixed metric order.
	metrics := []data.Metric{data.PortfolioEquity, data.PortfolioBenchmark, data.PortfolioRiskFree}
	assets := []asset.Asset{portfolioAsset}

	// NaN entries are skipped at write time, so any (date, metric) pair
	// absent from the table must round-trip back to NaN -- zero-filling
	// would fabricate a value (e.g. a benchmark gap reloading as 0.0).
	vals := make([]float64, len(times)*len(metrics))
	for idx := range vals {
		vals[idx] = math.NaN()
	}

	metricIndex := make(map[data.Metric]int, len(metrics))
	for i, m := range metrics {
		metricIndex[m] = i
	}

	for _, ent := range entries {
		mIdx, ok := metricIndex[ent.metricName]
		if !ok {
			continue
		}

		tIdx := timeIndex[ent.timestamp]
		// Column-major: offset = (assetIdx*len(metrics) + metricIdx) * len(times) + timeIdx
		// Only one asset, so assetIdx = 0.
		vals[mIdx*len(times)+tIdx] = ent.value
	}

	perfFreq := data.Daily

	if freqStr, ok := a.metadata["perf_data_frequency"]; ok {
		parsed, parseErr := data.ParseFrequency(freqStr)
		if parseErr == nil {
			perfFreq = parsed
		}
	}

	df, err := data.NewDataFrame(times, assets, metrics, perfFreq,
		data.SlabToColumns(vals, len(assets)*len(metrics), len(times)))
	if err != nil {
		return fmt.Errorf("build perfData: %w", err)
	}

	a.perfData = df

	return nil
}

func (a *Account) readTransactions(db *sql.DB, feesColumn string) error {
	rows, err := db.Query("SELECT batch_id, date, type, ticker, figi, quantity, price, amount, " + feesColumn + ", qualified, justification FROM transactions ORDER BY date, batch_id")
	if err != nil {
		return fmt.Errorf("query transactions: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			batchID            int
			dateStr, typStr    string
			ticker, figi       sql.NullString
			qty, price, amount sql.NullFloat64
			fees               float64
			qualified          sql.NullInt64
			justification      sql.NullString
		)

		if err := rows.Scan(&batchID, &dateStr, &typStr, &ticker, &figi, &qty, &price, &amount, &fees, &qualified, &justification); err != nil {
			return fmt.Errorf("scan transaction: %w", err)
		}

		parsedTime, err := time.Parse(dateFormat, dateStr)
		if err != nil {
			return fmt.Errorf("parse transaction date: %w", err)
		}

		txType, err := stringToTransactionType(typStr)
		if err != nil {
			return err
		}

		txn := Transaction{
			BatchID:   batchID,
			Date:      parsedTime,
			Type:      txType,
			Qty:       qty.Float64,
			Price:     price.Float64,
			Amount:    amount.Float64,
			Fees:      fees,
			Qualified: qualified.Valid && qualified.Int64 == 1,
		}

		if ticker.Valid || figi.Valid {
			txn.Asset = asset.Asset{
				Ticker:        ticker.String,
				CompositeFigi: figi.String,
			}
		}

		if justification.Valid {
			txn.Justification = justification.String
		}

		a.transactions = append(a.transactions, txn)
	}

	return rows.Err()
}

func (a *Account) readBatches(db *sql.DB, savesTargets bool) error {
	hasTargetsColumn := "0"
	if savesTargets {
		hasTargetsColumn = "has_targets"
	}

	rows, err := db.Query("SELECT batch_id, timestamp, " + hasTargetsColumn + " FROM batches ORDER BY batch_id")
	if err != nil {
		return fmt.Errorf("query batches: %w", err)
	}
	defer rows.Close()

	// recordIndex maps a batch id to its position in a.batches.
	recordIndex := make(map[int]int)

	for rows.Next() {
		var (
			rec        batchRecord
			nanos      int64
			hasTargets int
		)

		if err := rows.Scan(&rec.BatchID, &nanos, &hasTargets); err != nil {
			return fmt.Errorf("scan batch: %w", err)
		}

		rec.Timestamp = time.Unix(0, nanos).UTC()

		if hasTargets != 0 {
			rec.Targets = make(map[asset.Asset]float64)
		}

		recordIndex[rec.BatchID] = len(a.batches)
		a.batches = append(a.batches, rec)
	}

	if err := rows.Err(); err != nil {
		return err
	}

	if !savesTargets {
		return nil
	}

	return a.readBatchTargets(db, recordIndex)
}

// readBatchTargets fills each batch record's target book from the targets
// table. A target row for a batch that is missing or not flagged as having
// targets means the file is inconsistent, and is reported as an error.
func (a *Account) readBatchTargets(db *sql.DB, recordIndex map[int]int) error {
	rows, err := db.Query("SELECT batch_id, ticker, figi, weight FROM targets ORDER BY batch_id, rowid")
	if err != nil {
		return fmt.Errorf("query targets: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			batchID      int
			ticker, figi string
			weight       float64
		)

		if err := rows.Scan(&batchID, &ticker, &figi, &weight); err != nil {
			return fmt.Errorf("scan target: %w", err)
		}

		idx, ok := recordIndex[batchID]
		if !ok || a.batches[idx].Targets == nil {
			return fmt.Errorf("target for batch %d, which is not a batch with targets", batchID)
		}

		a.batches[idx].Targets[asset.Asset{Ticker: ticker, CompositeFigi: figi}] = weight
	}

	return rows.Err()
}

func (a *Account) readHoldings(db *sql.DB) error {
	rows, err := db.Query("SELECT asset_ticker, asset_figi, quantity FROM holdings")
	if err != nil {
		return fmt.Errorf("query holdings: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			ticker, figi string
			qty          float64
		)

		if err := rows.Scan(&ticker, &figi, &qty); err != nil {
			return fmt.Errorf("scan holding: %w", err)
		}

		ast := asset.Asset{Ticker: ticker, CompositeFigi: figi}
		a.holdings[ast] = qty
	}

	return rows.Err()
}

func (a *Account) readTaxLots(db *sql.DB) error {
	rows, err := db.Query("SELECT asset_ticker, asset_figi, date, quantity, price, id FROM tax_lots ORDER BY date")
	if err != nil {
		return fmt.Errorf("query tax_lots: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			ticker, figi, dateStr, lotID string
			qty, price                   float64
		)

		if err := rows.Scan(&ticker, &figi, &dateStr, &qty, &price, &lotID); err != nil {
			return fmt.Errorf("scan tax_lot: %w", err)
		}

		parsedTime, err := time.Parse(dateFormat, dateStr)
		if err != nil {
			return fmt.Errorf("parse tax_lot date: %w", err)
		}

		ast := asset.Asset{Ticker: ticker, CompositeFigi: figi}
		a.taxLots[ast] = append(a.taxLots[ast], TaxLot{
			ID:    lotID,
			Date:  parsedTime,
			Qty:   qty,
			Price: price,
		})
	}

	return rows.Err()
}

func (a *Account) readMetrics(db *sql.DB) error {
	rows, err := db.Query("SELECT date, name, window, value FROM metrics ORDER BY date, name, window")
	if err != nil {
		return fmt.Errorf("query metrics: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			dateStr, name, window string
			value                 sql.NullFloat64
		)

		if err := rows.Scan(&dateStr, &name, &window, &value); err != nil {
			return fmt.Errorf("scan metric: %w", err)
		}

		parsedTime, err := time.Parse(dateFormat, dateStr)
		if err != nil {
			return fmt.Errorf("parse metric date: %w", err)
		}

		a.metrics = append(a.metrics, MetricRow{
			Date:   parsedTime,
			Name:   name,
			Window: window,
			Value:  value.Float64,
		})
	}

	return rows.Err()
}
