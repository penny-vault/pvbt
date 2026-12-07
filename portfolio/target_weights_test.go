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

package portfolio_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/broker"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
)

// acceptingBroker returns a mockBroker that accepts every order without
// filling it, for tests that only inspect what the batch requested.
func acceptingBroker() *mockBroker {
	brk := newMockBroker()
	brk.submitFn = func(broker.Order) error { return nil }

	return brk
}

var _ = Describe("Target weights", func() {
	var (
		ctx    context.Context
		spy    asset.Asset
		bnd    asset.Asset
		gld    asset.Asset
		cash   asset.Asset
		acct   *portfolio.Account
		day    time.Time
		tmpDir string
	)

	BeforeEach(func() {
		ctx = context.Background()
		spy = asset.Asset{Ticker: "SPY", CompositeFigi: "BBG000BHTMY2"}
		bnd = asset.Asset{Ticker: "BND", CompositeFigi: "BBG000BBVR08"}
		gld = asset.Asset{Ticker: "GLD", CompositeFigi: "BBG000CRF6Q8"}
		cash = asset.Asset{Ticker: "$CASH"}
		day = time.Date(2025, 3, 3, 16, 0, 0, 0, time.UTC)
		tmpDir = GinkgoT().TempDir()

		acct = portfolio.New(
			portfolio.WithCash(10_000, time.Time{}),
			portfolio.WithBroker(acceptingBroker()),
		)

		priceDF, err := data.NewDataFrame(
			[]time.Time{day},
			[]asset.Asset{spy, bnd, gld},
			[]data.Metric{data.MetricClose},
			data.Daily,
			[][]float64{{500}, {70}, {180}},
		)
		Expect(err).NotTo(HaveOccurred())
		acct.UpdatePrices(priceDF)
	})

	// run executes one batch built by build and returns that batch's record.
	run := func(build func(batch *portfolio.Batch)) map[asset.Asset]float64 {
		batch := acct.NewBatch(day)
		build(batch)
		Expect(acct.ExecuteBatch(ctx, batch)).To(Succeed())

		batches := acct.Batches()

		return batches[len(batches)-1].Targets
	}

	Describe("the book after each batch", func() {
		It("replaces the book on RebalanceTo and leaves $CASH out", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})

			book := run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{gld: 0.7, cash: 0.3},
				})).To(Succeed())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{gld: 0.7}))
		})

		It("keeps the previous book's other targets on Allocate", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})

			book := run(func(batch *portfolio.Batch) {
				Expect(batch.Allocate(ctx, gld, 0.1)).To(Succeed())
				Expect(batch.Allocate(ctx, spy, -0.2)).To(Succeed())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{spy: -0.2, bnd: 0.4, gld: 0.1}))
		})

		It("removes the asset on Liquidate, even when nothing is held", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})

			book := run(func(batch *portfolio.Batch) {
				Expect(batch.Liquidate(ctx, bnd)).To(Succeed())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{spy: 0.6}))
		})

		It("keeps the book in effect at the end of a batch with several allocations", func() {
			book := run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx,
					portfolio.Allocation{Members: map[asset.Asset]float64{spy: 1.0}},
					portfolio.Allocation{Members: map[asset.Asset]float64{bnd: 0.5, gld: 0.5}},
				)).To(Succeed())
				Expect(batch.Allocate(ctx, gld, 0.25)).To(Succeed())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{bnd: 0.5, gld: 0.25}))
		})

		It("drops zero weights", func() {
			book := run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 1.0, bnd: 0},
				})).To(Succeed())
				Expect(batch.Allocate(ctx, spy, 0)).To(Succeed())
			})

			Expect(book).NotTo(BeNil())
			Expect(book).To(BeEmpty())
		})

		It("records targets for a hold batch that places no orders", func() {
			acct.Record(portfolio.Transaction{
				Date: day, Asset: spy, Type: asset.BuyTransaction,
				Qty: 10, Price: 500, Amount: -5000,
			})

			book := run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.5},
				})).To(Succeed())
				Expect(batch.Orders).To(BeEmpty())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{spy: 0.5}))
		})

		It("records no targets for a batch with only quantity orders", func() {
			book := run(func(batch *portfolio.Batch) {
				Expect(batch.Order(ctx, spy, portfolio.Buy, 2)).To(Succeed())
			})

			Expect(book).To(BeNil())
		})

		It("starts an Allocate-only batch from the last batch that set targets", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})

			run(func(batch *portfolio.Batch) {
				Expect(batch.Order(ctx, gld, portfolio.Buy, 1)).To(Succeed())
			})

			book := run(func(batch *portfolio.Batch) {
				Expect(batch.Allocate(ctx, gld, 0.1)).To(Succeed())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{spy: 0.6, bnd: 0.4, gld: 0.1}))

			current, batchID := acct.TargetWeights()
			Expect(batchID).To(Equal(3))
			Expect(current).To(Equal(book))
		})

		It("applies targets added by a reconcile pass on top of the first pass", func() {
			batch := acct.NewBatch(day)
			Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
				Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
			})).To(Succeed())
			Expect(acct.ExecuteBatch(ctx, batch)).To(Succeed())

			Expect(batch.Allocate(ctx, gld, 0.2)).To(Succeed())
			Expect(acct.ExecuteBatch(ctx, batch)).To(Succeed())

			batches := acct.Batches()
			Expect(batches).To(HaveLen(1))
			Expect(batches[0].Targets).To(Equal(map[asset.Asset]float64{spy: 0.6, bnd: 0.4, gld: 0.2}))
		})
	})

	Describe("SQLite", func() {
		It("writes the complete book for every batch that set targets", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})
			run(func(batch *portfolio.Batch) {
				Expect(batch.Order(ctx, gld, portfolio.Buy, 1)).To(Succeed())
			})
			run(func(batch *portfolio.Batch) {
				Expect(batch.Allocate(ctx, gld, 0.1)).To(Succeed())
			})

			path := filepath.Join(tmpDir, "targets.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			db, err := sql.Open("sqlite", path)
			Expect(err).NotTo(HaveOccurred())
			defer db.Close()

			var version string
			Expect(db.QueryRow(`SELECT value FROM metadata WHERE key = 'schema_version'`).Scan(&version)).To(Succeed())
			Expect(version).To(Equal("10"))

			type row struct {
				BatchID int
				Ticker  string
				Figi    string
				Weight  float64
			}

			rows, err := db.Query(`SELECT batch_id, ticker, figi, weight FROM targets ORDER BY batch_id, ticker`)
			Expect(err).NotTo(HaveOccurred())

			var got []row

			for rows.Next() {
				var rr row
				Expect(rows.Scan(&rr.BatchID, &rr.Ticker, &rr.Figi, &rr.Weight)).To(Succeed())
				got = append(got, rr)
			}

			Expect(rows.Err()).NotTo(HaveOccurred())
			Expect(rows.Close()).To(Succeed())

			Expect(got).To(Equal([]row{
				{1, "BND", bnd.CompositeFigi, 0.4},
				{1, "SPY", spy.CompositeFigi, 0.6},
				{3, "BND", bnd.CompositeFigi, 0.4},
				{3, "GLD", gld.CompositeFigi, 0.1},
				{3, "SPY", spy.CompositeFigi, 0.6},
			}))

			hasTargets := map[int]int{}
			flagRows, err := db.Query(`SELECT batch_id, has_targets FROM batches`)
			Expect(err).NotTo(HaveOccurred())

			for flagRows.Next() {
				var batchID, flag int
				Expect(flagRows.Scan(&batchID, &flag)).To(Succeed())
				hasTargets[batchID] = flag
			}

			Expect(flagRows.Err()).NotTo(HaveOccurred())
			Expect(flagRows.Close()).To(Succeed())
			Expect(hasTargets).To(Equal(map[int]int{1: 1, 2: 0, 3: 1}))
		})

		It("round-trips batch targets, including an all-cash book", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{cash: 1.0},
				})).To(Succeed())
			})
			run(func(batch *portfolio.Batch) {
				Expect(batch.Order(ctx, gld, portfolio.Buy, 1)).To(Succeed())
			})

			path := filepath.Join(tmpDir, "roundtrip.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			batches := restored.Batches()
			Expect(batches).To(HaveLen(3))
			Expect(batches[0].Targets).To(Equal(map[asset.Asset]float64{spy: 0.6, bnd: 0.4}))
			Expect(batches[1].Targets).NotTo(BeNil())
			Expect(batches[1].Targets).To(BeEmpty())
			Expect(batches[2].Targets).To(BeNil())

			// The all-cash book, not the earlier one, is the current book.
			current, batchID := restored.TargetWeights()
			Expect(batchID).To(Equal(2))
			Expect(current).To(BeEmpty())
		})

		It("continues the book when a run resumes from a snapshot", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 0.6, bnd: 0.4},
				})).To(Succeed())
			})

			path := filepath.Join(tmpDir, "resume.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			acct = portfolio.New(
				portfolio.WithPortfolioSnapshot(restored),
				portfolio.WithBroker(acceptingBroker()),
			)

			book := run(func(batch *portfolio.Batch) {
				Expect(batch.Allocate(ctx, gld, 0.1)).To(Succeed())
			})

			Expect(book).To(Equal(map[asset.Asset]float64{spy: 0.6, bnd: 0.4, gld: 0.1}))
		})

		It("round-trips predicted targets", func() {
			predictedDate := time.Date(2025, 3, 4, 0, 0, 0, 0, time.UTC)
			acct.SetPrediction(&portfolio.Prediction{
				Date:    predictedDate,
				Targets: map[asset.Asset]float64{spy: 0.7, bnd: 0.3},
			})

			path := filepath.Join(tmpDir, "predicted.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())
			Expect(restored.Prediction()).NotTo(BeNil())
			Expect(restored.Prediction().Targets).To(Equal(map[asset.Asset]float64{spy: 0.7, bnd: 0.3}))
		})

		It("round-trips a prediction that set no targets as nil and an all-cash one as empty", func() {
			predictedDate := time.Date(2025, 3, 4, 0, 0, 0, 0, time.UTC)

			acct.SetPrediction(&portfolio.Prediction{Date: predictedDate})
			noTargetsPath := filepath.Join(tmpDir, "no-targets.db")
			Expect(acct.ToSQLite(noTargetsPath)).To(Succeed())

			acct.SetPrediction(&portfolio.Prediction{Date: predictedDate, Targets: map[asset.Asset]float64{}})
			allCashPath := filepath.Join(tmpDir, "all-cash.db")
			Expect(acct.ToSQLite(allCashPath)).To(Succeed())

			noTargets, err := portfolio.FromSQLite(noTargetsPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(noTargets.Prediction().Targets).To(BeNil())

			allCash, err := portfolio.FromSQLite(allCashPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(allCash.Prediction().Targets).NotTo(BeNil())
			Expect(allCash.Prediction().Targets).To(BeEmpty())
		})

		It("reads a schema version 9 file, which has no targets", func() {
			run(func(batch *portfolio.Batch) {
				Expect(batch.RebalanceTo(ctx, portfolio.Allocation{
					Members: map[asset.Asset]float64{spy: 1.0},
				})).To(Succeed())
			})
			acct.SetPrediction(&portfolio.Prediction{
				Date:    time.Date(2025, 3, 4, 0, 0, 0, 0, time.UTC),
				Targets: map[asset.Asset]float64{spy: 1.0},
			})

			path := filepath.Join(tmpDir, "v9.db")
			Expect(acct.ToSQLite(path)).To(Succeed())

			db, err := sql.Open("sqlite", path)
			Expect(err).NotTo(HaveOccurred())

			for _, stmt := range []string{
				`DROP TABLE targets`,
				`DROP TABLE predicted_targets`,
				`ALTER TABLE batches DROP COLUMN has_targets`,
				`ALTER TABLE prediction DROP COLUMN has_targets`,
				`UPDATE metadata SET value = '9' WHERE key = 'schema_version'`,
			} {
				_, err = db.Exec(stmt)
				Expect(err).NotTo(HaveOccurred(), stmt)
			}

			Expect(db.Close()).To(Succeed())

			restored, err := portfolio.FromSQLite(path)
			Expect(err).NotTo(HaveOccurred())

			batches := restored.Batches()
			Expect(batches).To(HaveLen(1))
			Expect(batches[0].Targets).To(BeNil())
			Expect(restored.Prediction().Targets).To(BeNil())

			current, batchID := restored.TargetWeights()
			Expect(current).To(BeNil())
			Expect(batchID).To(BeZero())
		})
	})
})
