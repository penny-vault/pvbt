package portfolio_test

import (
	"database/sql"
	"math"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
	_ "modernc.org/sqlite"
)

var _ = Describe("SQLite", func() {
	var tmpDir string

	BeforeEach(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "pvbt-sqlite-test-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		os.RemoveAll(tmpDir)
	})

	Describe("round-trip", func() {
		It("writes and reads back a populated account", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}

			acct := portfolio.New(
				portfolio.WithCash(10000, time.Time{}),
				portfolio.WithBenchmark(spy),
			)

			acct.SetMetadata("strategy", "momentum")
			acct.SetMetadata("run_id", "abc-123")

			// Record a buy transaction.
			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{
				Date:   t0,
				Asset:  spy,
				Type:   asset.BuyTransaction,
				Qty:    10,
				Price:  450.0,
				Amount: -4500.0,
			})

			// Update prices to build equity curve.
			acct.SetRiskFreeValue(91.50)
			df0 := buildDF(t0,
				[]asset.Asset{spy},
				[]float64{450.0},
				[]float64{450.0},
			)
			acct.UpdatePrices(df0)

			t1 := time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)
			acct.SetRiskFreeValue(91.55)
			df1 := buildDF(t1,
				[]asset.Asset{spy},
				[]float64{455.0},
				[]float64{455.0},
			)
			acct.UpdatePrices(df1)

			// Record a dividend.
			t2 := time.Date(2025, 4, 15, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{
				Date:   t2,
				Asset:  spy,
				Type:   asset.DividendTransaction,
				Qty:    0,
				Price:  0,
				Amount: 15.0,
			})

			// Append a metric row.
			acct.AppendMetric(portfolio.MetricRow{
				Date:   t1,
				Name:   "sharpe",
				Window: "since_inception",
				Value:  1.5,
			})
			acct.AppendMetric(portfolio.MetricRow{
				Date:   t1,
				Name:   "max_drawdown",
				Window: "1yr",
				Value:  -0.05,
			})

			// Write to SQLite.
			dbPath := filepath.Join(tmpDir, "test.db")
			err := acct.ToSQLite(dbPath)
			Expect(err).NotTo(HaveOccurred())

			// Read back.
			restored, err := portfolio.FromSQLite(dbPath)
			Expect(err).NotTo(HaveOccurred())

			// Verify cash.
			Expect(restored.Cash()).To(Equal(acct.Cash()))

			// Verify perf data.
			origPD := acct.PerfData()
			resPD := restored.PerfData()
			Expect(resPD).NotTo(BeNil())
			perfA := asset.Asset{CompositeFigi: "_PORTFOLIO_", Ticker: "_PORTFOLIO_"}
			Expect(resPD.Column(perfA, data.PortfolioEquity)).To(Equal(origPD.Column(perfA, data.PortfolioEquity)))
			Expect(resPD.Times()).To(HaveLen(len(origPD.Times())))
			for i, t := range resPD.Times() {
				Expect(t.Equal(origPD.Times()[i])).To(BeTrue(),
					"perf data time mismatch at index %d", i)
			}

			// Verify transactions.
			origTxns := acct.Transactions()
			resTxns := restored.Transactions()
			Expect(resTxns).To(HaveLen(len(origTxns)))
			for i, tx := range resTxns {
				Expect(tx.Type).To(Equal(origTxns[i].Type))
				Expect(tx.Amount).To(Equal(origTxns[i].Amount))
				Expect(tx.Qty).To(Equal(origTxns[i].Qty))
				Expect(tx.Price).To(Equal(origTxns[i].Price))
				Expect(tx.Asset).To(Equal(origTxns[i].Asset))
			}

			// Verify holdings.
			origHoldings := acct.Holdings()
			resHoldings := restored.Holdings()
			Expect(resHoldings).To(Equal(origHoldings))

			// Verify tax lots.
			origLots := acct.TaxLots()
			resLots := restored.TaxLots()
			Expect(resLots).To(HaveLen(len(origLots)))
			for ast, lots := range origLots {
				Expect(resLots[ast]).To(HaveLen(len(lots)))
				for j, lot := range lots {
					Expect(resLots[ast][j].Qty).To(Equal(lot.Qty))
					Expect(resLots[ast][j].Price).To(Equal(lot.Price))
				}
			}

			// Verify benchmark and risk-free prices via perfData.
			Expect(resPD.Column(perfA, data.PortfolioBenchmark)).To(Equal(origPD.Column(perfA, data.PortfolioBenchmark)))
			Expect(resPD.Column(perfA, data.PortfolioRiskFree)).To(Equal(origPD.Column(perfA, data.PortfolioRiskFree)))

			// Verify benchmark identity.
			Expect(restored.Benchmark()).To(Equal(acct.Benchmark()))

			// Verify metadata.
			Expect(restored.GetMetadata("strategy")).To(Equal("momentum"))
			Expect(restored.GetMetadata("run_id")).To(Equal("abc-123"))

			// Verify metrics (order may differ due to DB sorting).
			resMetrics := restored.Metrics()
			origMetrics := acct.Metrics()
			Expect(resMetrics).To(HaveLen(len(origMetrics)))
			metricSet := make(map[string]float64)
			for _, m := range origMetrics {
				key := m.Name + "|" + m.Window + "|" + m.Date.Format("2006-01-02")
				metricSet[key] = m.Value
			}
			for _, m := range resMetrics {
				key := m.Name + "|" + m.Window + "|" + m.Date.Format("2006-01-02")
				Expect(metricSet).To(HaveKey(key))
				Expect(m.Value).To(Equal(metricSet[key]))
			}
		})

		It("round-trips annotations", func() {
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			ts1 := time.Date(2024, 1, 15, 16, 0, 0, 0, time.UTC)
			ts2 := time.Date(2024, 2, 15, 16, 0, 0, 0, time.UTC)
			acct.Annotate(ts1, "SPY/Momentum", "0.87")
			acct.Annotate(ts1, "bond_fraction", "0.3")
			acct.Annotate(ts2, "SPY/Momentum", "0.92")

			path := filepath.Join(tmpDir, "annotations.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			annotations := restored.Annotations()
			Expect(annotations).To(HaveLen(3))
			Expect(annotations[0].Timestamp).To(Equal(ts1))
			Expect(annotations[0].Key).To(Equal("SPY/Momentum"))
			Expect(annotations[0].Value).To(Equal("0.87"))
			Expect(annotations[2].Timestamp).To(Equal(ts2))
		})

		It("round-trips tax lot ID", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}

			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			acct.Record(portfolio.Transaction{
				Date:   time.Date(2025, 3, 10, 0, 0, 0, 0, time.UTC),
				Asset:  spy,
				Type:   asset.BuyTransaction,
				Qty:    5,
				Price:  500.0,
				Amount: -2500.0,
			})

			// Capture the original lot ID before persisting.
			origLots := acct.TaxLots()
			Expect(origLots).To(HaveKey(spy))
			Expect(origLots[spy]).To(HaveLen(1))
			origID := origLots[spy][0].ID
			Expect(origID).NotTo(BeEmpty())

			path := filepath.Join(tmpDir, "lotid.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			resLots := restored.TaxLots()
			Expect(resLots).To(HaveKey(spy))
			Expect(resLots[spy]).To(HaveLen(1))
			Expect(resLots[spy][0].ID).To(Equal(origID))
		})

		It("round-trips transaction justification", func() {
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			acct.Record(portfolio.Transaction{
				Date:          time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC),
				Asset:         asset.Asset{CompositeFigi: "SPY001", Ticker: "SPY"},
				Type:          asset.BuyTransaction,
				Qty:           10,
				Price:         500,
				Amount:        -5000,
				Justification: "momentum crossover",
			})

			acct.Record(portfolio.Transaction{
				Date:   time.Date(2024, 1, 16, 0, 0, 0, 0, time.UTC),
				Asset:  asset.Asset{CompositeFigi: "SPY001", Ticker: "SPY"},
				Type:   asset.SellTransaction,
				Qty:    5,
				Price:  510,
				Amount: 2550,
			})

			path := filepath.Join(tmpDir, "justification.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			txns := restored.Transactions()
			// First is the deposit from WithCash, then our two trades.
			Expect(txns).To(HaveLen(3))
			Expect(txns[1].Justification).To(Equal("momentum crossover"))
			Expect(txns[2].Justification).To(BeEmpty())
		})

		It("round-trips transaction fees", func() {
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			acct.Record(portfolio.Transaction{
				Date:   time.Date(2024, 1, 16, 0, 0, 0, 0, time.UTC),
				Asset:  asset.Asset{CompositeFigi: "SPY001", Ticker: "SPY"},
				Type:   asset.SellTransaction,
				Qty:    5,
				Price:  510,
				Amount: 2549.96,
				Fees:   0.04,
			})

			path := filepath.Join(tmpDir, "fees.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			txns := restored.Transactions()
			Expect(txns).To(HaveLen(2))
			Expect(txns[0].Fees).To(Equal(0.0))
			Expect(txns[1].Fees).To(Equal(0.04))
			Expect(txns[1].Amount).To(Equal(2549.96))
		})

		It("reads a schema version 8 file, which has no fees column", func() {
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			acct.Record(portfolio.Transaction{
				Date:   time.Date(2024, 1, 16, 0, 0, 0, 0, time.UTC),
				Asset:  asset.Asset{CompositeFigi: "SPY001", Ticker: "SPY"},
				Type:   asset.BuyTransaction,
				Qty:    5,
				Price:  510,
				Amount: -2550,
			})

			path := filepath.Join(tmpDir, "v8.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			db, err := sql.Open("sqlite", path)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`ALTER TABLE transactions DROP COLUMN fees`)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`ALTER TABLE predicted_transactions DROP COLUMN fees`)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`UPDATE metadata SET value = '8' WHERE key = 'schema_version'`)
			Expect(err).NotTo(HaveOccurred())
			Expect(db.Close()).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			txns := restored.Transactions()
			Expect(txns).To(HaveLen(2))
			Expect(txns[1].Fees).To(Equal(0.0))
			Expect(txns[1].Amount).To(Equal(-2550.0))
		})

		It("round-trips perfData frequency", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}

			acct := portfolio.New(
				portfolio.WithCash(10000, time.Time{}),
				portfolio.WithBenchmark(spy),
			)

			priceTime := time.Date(2024, 1, 15, 16, 0, 0, 0, time.UTC)
			priceDF, err := data.NewDataFrame(
				[]time.Time{priceTime},
				[]asset.Asset{spy},
				[]data.Metric{data.MetricClose, data.AdjClose},
				data.Daily,
				[][]float64{{500}, {500}},
			)
			Expect(err).NotTo(HaveOccurred())
			acct.UpdatePrices(priceDF)

			path := filepath.Join(tmpDir, "freq.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			perfData := restored.PerfData()
			Expect(perfData).NotTo(BeNil())
			Expect(perfData.Frequency()).To(Equal(data.Daily))
		})

		It("round-trips a prediction", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			bnd := asset.Asset{Ticker: "BND", CompositeFigi: "BBG000BBVR08"}

			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			predictedDate := time.Date(2025, 2, 5, 0, 0, 0, 0, time.UTC)
			acct.SetPrediction(&portfolio.Prediction{
				Date: predictedDate,
				Transactions: []portfolio.Transaction{
					{
						Date:          predictedDate,
						Asset:         spy,
						Type:          asset.BuyTransaction,
						Qty:           10,
						Price:         500,
						Amount:        -5000,
						Justification: "momentum crossover",
					},
					{
						Date:   predictedDate,
						Asset:  bnd,
						Type:   asset.SellTransaction,
						Qty:    20,
						Price:  80,
						Amount: 1600,
					},
				},
				Holdings: []portfolio.PredictedHolding{
					{Asset: bnd, Quantity: 5, MarketValue: 400},
					{Asset: spy, Quantity: 10, MarketValue: 5000},
				},
				Annotations: []portfolio.Annotation{
					{Timestamp: predictedDate, Key: "momentum", Value: "0.42"},
					{Timestamp: predictedDate, Key: "bond_fraction", Value: "0.10"},
				},
			})

			path := filepath.Join(tmpDir, "prediction.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			pred := restored.Prediction()
			Expect(pred).NotTo(BeNil())
			Expect(pred.Date.Equal(predictedDate)).To(BeTrue(),
				"predicted date mismatch: got %v want %v", pred.Date, predictedDate)

			Expect(pred.Transactions).To(HaveLen(2))
			Expect(pred.Transactions[0].Asset).To(Equal(spy))
			Expect(pred.Transactions[0].Type).To(Equal(asset.BuyTransaction))
			Expect(pred.Transactions[0].Qty).To(Equal(10.0))
			Expect(pred.Transactions[0].Price).To(Equal(500.0))
			Expect(pred.Transactions[0].Amount).To(Equal(-5000.0))
			Expect(pred.Transactions[0].Justification).To(Equal("momentum crossover"))
			Expect(pred.Transactions[1].Asset).To(Equal(bnd))
			Expect(pred.Transactions[1].Type).To(Equal(asset.SellTransaction))
			Expect(pred.Transactions[1].Justification).To(BeEmpty())

			Expect(pred.Holdings).To(HaveLen(2))
			Expect(pred.Holdings[0].Asset).To(Equal(bnd))
			Expect(pred.Holdings[0].Quantity).To(Equal(5.0))
			Expect(pred.Holdings[0].MarketValue).To(Equal(400.0))
			Expect(pred.Holdings[1].Asset).To(Equal(spy))
			Expect(pred.Holdings[1].Quantity).To(Equal(10.0))
			Expect(pred.Holdings[1].MarketValue).To(Equal(5000.0))

			// Only Key and Value round-trip; Timestamp and BatchID refer to
			// the transient prediction clone and are not persisted.
			Expect(pred.Annotations).To(HaveLen(2))
			Expect(pred.Annotations[0].Key).To(Equal("momentum"))
			Expect(pred.Annotations[0].Value).To(Equal("0.42"))
			Expect(pred.Annotations[1].Key).To(Equal("bond_fraction"))
			Expect(pred.Annotations[1].Value).To(Equal("0.10"))
		})

		It("reports the last recorded equity as Value after restore", func() {
			// A restored account has holdings but no price DataFrame, so
			// marking positions to market is impossible. Value must fall
			// back to the recorded equity rather than report cash alone,
			// which would drop every open position (long and short).
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			qqq := asset.Asset{Ticker: "QQQ", CompositeFigi: "BBG000BSWKH7"}

			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{
				Date: t0, Asset: spy, Type: asset.BuyTransaction,
				Qty: 10, Price: 450, Amount: -4500,
			})
			acct.Record(portfolio.Transaction{
				Date: t0, Asset: qqq, Type: asset.SellTransaction,
				Qty: 5, Price: 400, Amount: 2000,
			})

			acct.UpdatePrices(buildDF(t0,
				[]asset.Asset{spy, qqq},
				[]float64{450, 400},
				[]float64{450, 400},
			))

			t1 := time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)
			acct.UpdatePrices(buildDF(t1,
				[]asset.Asset{spy, qqq},
				[]float64{460, 390},
				[]float64{460, 390},
			))

			// cash 7,500 + 10*460 - 5*390 = 10,150.
			Expect(acct.Value()).To(BeNumerically("~", 10_150, 1e-9))

			path := filepath.Join(tmpDir, "value.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			Expect(restored.Cash()).To(BeNumerically("~", 7_500, 1e-9))
			Expect(restored.Value()).To(BeNumerically("~", 10_150, 1e-9))
		})

		It("round-trips completed trades so trade metrics survive a restore", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			qqq := asset.Asset{Ticker: "QQQ", CompositeFigi: "BBG000BSWKH7"}

			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 10, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{
				Date: t0, Asset: spy, Type: asset.BuyTransaction,
				Qty: 10, Price: 450, Amount: -4500,
			})
			acct.Record(portfolio.Transaction{
				Date: t0, Asset: qqq, Type: asset.SellTransaction,
				Qty: 5, Price: 400, Amount: 2000,
			})
			acct.UpdatePrices(buildDF(t0,
				[]asset.Asset{spy, qqq},
				[]float64{450, 400},
				[]float64{450, 400},
			))

			// Close both on the next day at 14:30, so the stored times must
			// keep the time of day, not just the date.
			t1 := time.Date(2025, 1, 3, 14, 30, 0, 0, time.UTC)
			acct.UpdatePrices(buildDF(t1,
				[]asset.Asset{spy, qqq},
				[]float64{460, 410},
				[]float64{460, 410},
			))
			acct.Record(portfolio.Transaction{
				Date: t1, Asset: spy, Type: asset.SellTransaction,
				Qty: 10, Price: 460, Amount: 4600,
			})
			acct.Record(portfolio.Transaction{
				Date: t1, Asset: qqq, Type: asset.BuyTransaction,
				Qty: 5, Price: 410, Amount: -2050,
			})

			original := acct.TradeDetails()
			Expect(original).To(HaveLen(2))

			originalMetrics, err := acct.TradeMetrics()
			Expect(err).NotTo(HaveOccurred())
			Expect(originalMetrics.WinRate).To(BeNumerically("~", 0.5, 1e-9))

			path := filepath.Join(tmpDir, "trades.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			details := restored.TradeDetails()
			Expect(details).To(HaveLen(2))

			for idx := range original {
				Expect(details[idx].Asset).To(Equal(original[idx].Asset))
				Expect(details[idx].EntryDate.Equal(original[idx].EntryDate)).To(BeTrue())
				Expect(details[idx].ExitDate.Equal(original[idx].ExitDate)).To(BeTrue())
				Expect(details[idx].EntryPrice).To(Equal(original[idx].EntryPrice))
				Expect(details[idx].ExitPrice).To(Equal(original[idx].ExitPrice))
				Expect(details[idx].Qty).To(Equal(original[idx].Qty))
				Expect(details[idx].PnL).To(Equal(original[idx].PnL))
				Expect(details[idx].HoldDays).To(Equal(original[idx].HoldDays))
				Expect(details[idx].MFE).To(Equal(original[idx].MFE))
				Expect(details[idx].MAE).To(Equal(original[idx].MAE))
				Expect(details[idx].Direction).To(Equal(original[idx].Direction))
			}

			restoredMetrics, err := restored.TradeMetrics()
			Expect(err).NotTo(HaveOccurred())
			Expect(restoredMetrics.WinRate).To(Equal(originalMetrics.WinRate))
			Expect(restoredMetrics.AverageWin).To(Equal(originalMetrics.AverageWin))
			Expect(restoredMetrics.AverageLoss).To(Equal(originalMetrics.AverageLoss))
			Expect(restoredMetrics.AverageHoldingPeriod).To(Equal(originalMetrics.AverageHoldingPeriod))
		})

		It("reads a schema version 7 file, which has no saved trades", func() {
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))
			acct.SetMetadata("strategy", "legacy")

			path := filepath.Join(tmpDir, "legacy.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			// Turn the file into a version 7 file: no trade_details table.
			db, err := sql.Open("sqlite", path)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`DROP TABLE trade_details`)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`UPDATE metadata SET value = '7' WHERE key = 'schema_version'`)
			Expect(err).NotTo(HaveOccurred())
			Expect(db.Close()).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(restored.TradeDetails()).To(BeEmpty())
			Expect(restored.GetMetadata("strategy")).To(Equal("legacy"))
		})

		It("restores a nil prediction when none was stored", func() {
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			path := filepath.Join(tmpDir, "no-prediction.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(restored.Prediction()).To(BeNil())
		})
	})

	Describe("empty portfolio round-trip", func() {
		It("writes and reads back an empty account", func() {
			acct := portfolio.New()
			dbPath := filepath.Join(tmpDir, "empty.db")

			err := acct.ToSQLite(dbPath)
			Expect(err).NotTo(HaveOccurred())

			restored, err := portfolio.FromSQLite(dbPath)
			Expect(err).NotTo(HaveOccurred())

			Expect(restored.Cash()).To(Equal(0.0))
			Expect(restored.PerfData()).To(BeNil())
			Expect(restored.Transactions()).To(BeEmpty())
			Expect(restored.Metrics()).To(BeEmpty())
		})
	})

	Describe("transaction type round-trip", func() {
		It("persists split, interest, and journal transaction types", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			acct := portfolio.New(portfolio.WithCash(10_000, time.Time{}))

			txnDate := time.Date(2024, 3, 22, 0, 0, 0, 0, time.UTC)

			acct.Record(portfolio.Transaction{
				Date:  txnDate,
				Asset: spy,
				Type:  asset.SplitTransaction,
				Qty:   20,
				Price: 250,
			})
			acct.Record(portfolio.Transaction{
				Date:   txnDate,
				Asset:  spy,
				Type:   asset.InterestTransaction,
				Amount: 12.50,
			})
			acct.Record(portfolio.Transaction{
				Date:   txnDate,
				Asset:  spy,
				Type:   asset.JournalTransaction,
				Amount: 500,
			})

			path := filepath.Join(tmpDir, "txntypes.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			txns := restored.Transactions()
			// First txn is the deposit from WithCash, then our three.
			Expect(txns).To(HaveLen(4))
			Expect(txns[1].Type).To(Equal(asset.SplitTransaction))
			Expect(txns[2].Type).To(Equal(asset.InterestTransaction))
			Expect(txns[3].Type).To(Equal(asset.JournalTransaction))
		})
	})

	Describe("error cases", func() {
		It("returns an error for nonexistent file", func() {
			_, err := portfolio.FromSQLite(filepath.Join(tmpDir, "noexist.db"))
			Expect(err).To(HaveOccurred())
		})

		It("returns an error for wrong schema version", func() {
			dbPath := filepath.Join(tmpDir, "badversion.db")

			// Create a database with wrong schema version.
			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT)`)
			Expect(err).NotTo(HaveOccurred())
			_, err = db.Exec(`INSERT INTO metadata (key, value) VALUES ('schema_version', '99')`)
			Expect(err).NotTo(HaveOccurred())
			db.Close()

			_, err = portfolio.FromSQLite(dbPath)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("unsupported schema version"))
		})
	})

	Describe("positions_daily", func() {
		It("writes one row per (date, ticker) with $CASH included and bumps schema to 6", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			bnd := asset.Asset{Ticker: "BND", CompositeFigi: "BBG000BBVR08"}

			acct := portfolio.New(portfolio.WithCash(10000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{Date: t0, Asset: spy, Type: asset.BuyTransaction, Qty: 10, Price: 400, Amount: -4000})
			acct.Record(portfolio.Transaction{Date: t0, Asset: bnd, Type: asset.BuyTransaction, Qty: 20, Price: 80, Amount: -1600})
			df0 := buildDF(t0, []asset.Asset{spy, bnd}, []float64{400, 80}, []float64{400, 80})
			acct.UpdatePrices(df0)

			t1 := t0.AddDate(0, 0, 1)
			df1 := buildDF(t1, []asset.Asset{spy, bnd}, []float64{410, 81}, []float64{410, 81})
			acct.UpdatePrices(df1)

			dbPath := filepath.Join(tmpDir, "positions.db")
			Expect(acct.ToSQLite(dbPath)).To(Succeed())

			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			var schemaVer string
			Expect(db.QueryRow(`SELECT value FROM metadata WHERE key='schema_version'`).Scan(&schemaVer)).To(Succeed())
			Expect(schemaVer).To(Equal("10"))

			var total int
			Expect(db.QueryRow(`SELECT COUNT(*) FROM positions_daily`).Scan(&total)).To(Succeed())
			Expect(total).To(Equal(6))

			rows, err := db.Query(`
            SELECT pd.date, SUM(pd.market_value), perf.value
            FROM positions_daily pd
            JOIN perf_data perf ON perf.date = pd.date AND perf.metric = 'PortfolioEquity'
            GROUP BY pd.date`)
			Expect(err).NotTo(HaveOccurred())
			defer rows.Close()
			seen := 0
			for rows.Next() {
				var date string
				var sumMV, eq float64
				Expect(rows.Scan(&date, &sumMV, &eq)).To(Succeed())
				Expect(math.Abs(sumMV-eq)).To(BeNumerically("<", 1e-4), "date=%s sum=%f eq=%f", date, sumMV, eq)
				seen++
			}
			Expect(rows.Err()).NotTo(HaveOccurred())
			Expect(seen).To(Equal(2))

			var cashRows int
			Expect(db.QueryRow(`SELECT COUNT(*) FROM positions_daily WHERE ticker='$CASH' AND figi=''`).Scan(&cashRows)).To(Succeed())
			Expect(cashRows).To(Equal(2))
		})

		It("has the expected table shape", func() {
			acct := portfolio.New(portfolio.WithCash(1000, time.Time{}))
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.UpdatePrices(buildDF(t0, []asset.Asset{spy}, []float64{400}, []float64{400}))

			dbPath := filepath.Join(tmpDir, "shape.db")
			Expect(acct.ToSQLite(dbPath)).To(Succeed())

			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			rows, err := db.Query(`PRAGMA table_info(positions_daily)`)
			Expect(err).NotTo(HaveOccurred())
			defer rows.Close()

			type col struct {
				cid     int
				name    string
				coltype string
				notnull int
				pk      int
			}
			var cols []col
			for rows.Next() {
				var cc col
				var dflt sql.NullString
				Expect(rows.Scan(&cc.cid, &cc.name, &cc.coltype, &cc.notnull, &dflt, &cc.pk)).To(Succeed())
				cols = append(cols, cc)
			}
			Expect(rows.Err()).NotTo(HaveOccurred())

			Expect(cols).To(HaveLen(5))
			Expect(cols[0].name).To(Equal("date"))
			Expect(cols[0].coltype).To(Equal("TEXT"))
			Expect(cols[0].pk).To(Equal(1))
			Expect(cols[1].name).To(Equal("ticker"))
			Expect(cols[1].pk).To(Equal(2))
			Expect(cols[2].name).To(Equal("figi"))
			Expect(cols[2].pk).To(Equal(3))
			Expect(cols[3].name).To(Equal("market_value"))
			Expect(cols[3].coltype).To(Equal("REAL"))
			Expect(cols[4].name).To(Equal("quantity"))
			Expect(cols[4].coltype).To(Equal("REAL"))
			for _, cc := range cols {
				Expect(cc.notnull).To(Equal(1), "column %s should be NOT NULL", cc.name)
			}
		})

		It("records post-split quantity and stable market value on split day", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			acct := portfolio.New(portfolio.WithCash(10000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{Date: t0, Asset: spy, Type: asset.BuyTransaction, Qty: 10, Price: 400, Amount: -4000})
			acct.UpdatePrices(buildDF(t0, []asset.Asset{spy}, []float64{400}, []float64{400}))

			t1 := t0.AddDate(0, 0, 1)
			Expect(acct.ApplySplit(spy, t1, 2.0)).To(Succeed())
			acct.UpdatePrices(buildDF(t1, []asset.Asset{spy}, []float64{200}, []float64{200}))

			dbPath := filepath.Join(tmpDir, "split.db")
			Expect(acct.ToSQLite(dbPath)).To(Succeed())

			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			var qty, mv float64
			Expect(db.QueryRow(`SELECT quantity, market_value FROM positions_daily WHERE ticker='SPY' AND date=?`, t1.Format("2006-01-02")).Scan(&qty, &mv)).To(Succeed())
			Expect(qty).To(Equal(20.0))
			Expect(mv).To(BeNumerically("~", 4000.0, 1e-6))
		})

		It("falls back to last-known price when close is NaN with prior history", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			acct := portfolio.New(portfolio.WithCash(10000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{Date: t0, Asset: spy, Type: asset.BuyTransaction, Qty: 10, Price: 400, Amount: -4000})
			acct.UpdatePrices(buildDF(t0, []asset.Asset{spy}, []float64{400}, []float64{400}))

			t1 := t0.AddDate(0, 0, 1)
			acct.UpdatePrices(buildDF(t1, []asset.Asset{spy}, []float64{math.NaN()}, []float64{math.NaN()}))

			dbPath := filepath.Join(tmpDir, "nan.db")
			Expect(acct.ToSQLite(dbPath)).To(Succeed())

			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			var count int
			var mv float64
			Expect(db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(market_value), 0) FROM positions_daily WHERE ticker='SPY' AND date=?`, t1.Format("2006-01-02")).Scan(&count, &mv)).To(Succeed())
			Expect(count).To(Equal(1))
			Expect(mv).To(Equal(4000.0))
		})

		It("emits $CASH rows even when cash balance is zero", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			acct := portfolio.New(portfolio.WithCash(1000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{Date: t0, Asset: spy, Type: asset.BuyTransaction, Qty: 10, Price: 100, Amount: -1000})
			acct.UpdatePrices(buildDF(t0, []asset.Asset{spy}, []float64{100}, []float64{100}))

			dbPath := filepath.Join(tmpDir, "zerocash.db")
			Expect(acct.ToSQLite(dbPath)).To(Succeed())

			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			var mv, qty float64
			Expect(db.QueryRow(`SELECT market_value, quantity FROM positions_daily WHERE ticker='$CASH' AND date=?`, t0.Format("2006-01-02")).Scan(&mv, &qty)).To(Succeed())
			Expect(mv).To(Equal(0.0))
			Expect(qty).To(Equal(0.0))
		})

		It("satisfies the sum invariant over a 30-day two-asset run", func() {
			spy := asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
			bnd := asset.Asset{Ticker: "BND", CompositeFigi: "BBG000BBVR08"}

			acct := portfolio.New(portfolio.WithCash(10000, time.Time{}))

			t0 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
			acct.Record(portfolio.Transaction{Date: t0, Asset: spy, Type: asset.BuyTransaction, Qty: 10, Price: 400, Amount: -4000})
			acct.Record(portfolio.Transaction{Date: t0, Asset: bnd, Type: asset.BuyTransaction, Qty: 20, Price: 80, Amount: -1600})

			days := daySeq(t0, 30)
			for idx, dd := range days {
				spyPrice := 400.0 + float64(idx)
				bndPrice := 80.0 + float64(idx)*0.1
				acct.UpdatePrices(buildDF(dd, []asset.Asset{spy, bnd}, []float64{spyPrice, bndPrice}, []float64{spyPrice, bndPrice}))
			}

			dbPath := filepath.Join(tmpDir, "invariant.db")
			Expect(acct.ToSQLite(dbPath)).To(Succeed())

			db, err := sql.Open("sqlite", dbPath)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			var rowCount int
			Expect(db.QueryRow(`SELECT COUNT(*) FROM positions_daily`).Scan(&rowCount)).To(Succeed())
			Expect(rowCount).To(Equal(30 * 3))

			rows, err := db.Query(`
				SELECT pd.date, SUM(pd.market_value), perf.value
				FROM positions_daily pd
				JOIN perf_data perf ON perf.date = pd.date AND perf.metric = 'PortfolioEquity'
				GROUP BY pd.date`)
			Expect(err).NotTo(HaveOccurred())
			defer rows.Close()

			seen := 0
			for rows.Next() {
				var date string
				var sumMV, eq float64
				Expect(rows.Scan(&date, &sumMV, &eq)).To(Succeed())
				Expect(math.Abs(sumMV-eq)).To(BeNumerically("<", 1e-4), "date=%s sum=%f eq=%f", date, sumMV, eq)
				seen++
			}
			Expect(rows.Err()).NotTo(HaveOccurred())
			Expect(seen).To(Equal(30))
		})
	})
})
