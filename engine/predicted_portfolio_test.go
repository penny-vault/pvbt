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

package engine_test

import (
	"context"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/engine"
	"github.com/penny-vault/pvbt/portfolio"
)

// predictStrategy always rebalances to 100% SPY.
type predictStrategy struct {
	spy      asset.Asset
	schedule string
}

func (s *predictStrategy) Name() string { return "predict-test" }

func (s *predictStrategy) Setup(eng *engine.Engine) {
	s.spy = eng.Asset("SPY")
}

func (s *predictStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: s.schedule}
}

func (s *predictStrategy) Compute(ctx context.Context, eng *engine.Engine, fund portfolio.Portfolio, batch *portfolio.Batch) error {
	df, err := eng.FetchAt(ctx, []asset.Asset{s.spy}, eng.CurrentDate(), []data.Metric{data.MetricClose})
	if err != nil {
		return err
	}

	price := df.Value(s.spy, data.MetricClose)
	if price <= 0 {
		return nil
	}

	batch.Annotate("action", "buy SPY")

	return batch.RebalanceTo(ctx, portfolio.Allocation{
		Date:          eng.CurrentDate(),
		Members:       map[asset.Asset]float64{s.spy: 1.0},
		Justification: "always buy SPY",
	})
}

// Ensure predictStrategy satisfies the Strategy interface.
var _ engine.Strategy = (*predictStrategy)(nil)

// quantityOnlyStrategy buys one share of SPY each time it runs, without
// requesting any weights.
type quantityOnlyStrategy struct {
	spy      asset.Asset
	schedule string
}

func (s *quantityOnlyStrategy) Name() string { return "quantity-only-test" }

func (s *quantityOnlyStrategy) Setup(eng *engine.Engine) {
	s.spy = eng.Asset("SPY")
}

func (s *quantityOnlyStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: s.schedule}
}

func (s *quantityOnlyStrategy) Compute(ctx context.Context, _ *engine.Engine, _ portfolio.Portfolio, batch *portfolio.Batch) error {
	return batch.Order(ctx, s.spy, portfolio.Buy, 1)
}

var _ engine.Strategy = (*quantityOnlyStrategy)(nil)

// windowProbeStrategy records the latest close its window shows, then buys
// one share of SPY.
type windowProbeStrategy struct {
	spy             asset.Asset
	lastWindowClose float64
}

func (s *windowProbeStrategy) Name() string { return "window-probe-test" }

func (s *windowProbeStrategy) Setup(eng *engine.Engine) {
	s.spy = eng.Asset("SPY")
}

func (s *windowProbeStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: "0 16 * * 5"}
}

func (s *windowProbeStrategy) Compute(ctx context.Context, eng *engine.Engine, _ portfolio.Portfolio, batch *portfolio.Batch) error {
	df, err := eng.Universe(s.spy).Window(ctx, portfolio.Days(5), data.MetricClose)
	if err != nil {
		return err
	}

	s.lastWindowClose = df.Last().Value(s.spy, data.MetricClose)

	return batch.Order(ctx, s.spy, portfolio.Buy, 1)
}

var _ = Describe("PredictedPortfolio", func() {
	var (
		spyAsset      asset.Asset
		testAssets    []asset.Asset
		assetProvider *mockAssetProvider
		metrics       []data.Metric
		dataStart     time.Time
	)

	BeforeEach(func() {
		spyAsset = asset.Asset{CompositeFigi: "FIGI-SPY", Ticker: "SPY"}
		testAssets = []asset.Asset{spyAsset}
		assetProvider = &mockAssetProvider{assets: testAssets}
		metrics = []data.Metric{data.MetricClose, data.AdjClose, data.Dividend, data.MetricHigh, data.MetricLow, data.SplitFactor, data.Volume}
		dataStart = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	})

	It("predicts trades mid-month for a monthly strategy", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		// Schedule fires on the 5th of each month; Jan 5 falls within the backtest
		// window so currentDate is set, and PredictedPortfolio will predict Feb 5.
		strategy := &predictStrategy{schedule: "0 16 5 * *"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)

		_, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(predictedPortfolio).NotTo(BeNil())

		transactions := predictedPortfolio.Transactions()
		hasBuy := false
		for _, tx := range transactions {
			if tx.Type == asset.BuyTransaction {
				hasBuy = true
				break
			}
		}
		Expect(hasBuy).To(BeTrue(), "expected buy transactions in predicted portfolio")
	})

	It("fills the predicted trade when the data ends at the last day of the backtest", func() {
		// Data runs through Friday 2024-01-12, the backtest's last day, and no
		// further, as in production. The next firing is Friday 2024-01-19.
		testData := makeDailyTestData(dataStart, 12, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &quantityOnlyStrategy{schedule: "0 16 * * 5"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		newYork, err := time.LoadLocation("America/New_York")
		Expect(err).NotTo(HaveOccurred())

		backtestEnd := time.Date(2024, 1, 12, 0, 0, 0, 0, newYork)

		_, err = eng.Backtest(context.Background(), time.Date(2024, 1, 2, 0, 0, 0, 0, newYork), backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())

		var predictedBuys []portfolio.Transaction

		for _, tx := range predictedPortfolio.Transactions() {
			if tx.Type == asset.BuyTransaction && tx.Date.After(backtestEnd.AddDate(0, 0, 1)) {
				predictedBuys = append(predictedBuys, tx)
			}
		}

		Expect(predictedBuys).To(HaveLen(1), "expected the predicted buy on 2024-01-19")
		Expect(predictedBuys[0].Date.In(newYork).Format(time.DateOnly)).To(Equal("2024-01-19"))
		Expect(predictedBuys[0].Price).To(Equal(testData.Value(spyAsset, data.MetricClose)), "fills at the last known close")
	})

	It("never sees data from after the backtest ends", func() {
		// Data runs well past the backtest's last day, Friday 2024-01-12, and
		// each day's close differs. The next firing is Friday 2024-01-19.
		testData := makeDailyTestData(dataStart, 60, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &windowProbeStrategy{}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		newYork, err := time.LoadLocation("America/New_York")
		Expect(err).NotTo(HaveOccurred())

		backtestEnd := time.Date(2024, 1, 12, 0, 0, 0, 0, newYork)

		_, err = eng.Backtest(context.Background(), time.Date(2024, 1, 2, 0, 0, 0, 0, newYork), backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		// The data's row for 2024-01-12 is its twelfth.
		lastBacktestClose := testData.Column(spyAsset, data.MetricClose)[11]

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())

		Expect(strategy.lastWindowClose).To(Equal(lastBacktestClose), "window shows the last backtest close")

		var predictedBuys []portfolio.Transaction

		for _, tx := range predictedPortfolio.Transactions() {
			if tx.Type == asset.BuyTransaction && tx.Date.After(backtestEnd.AddDate(0, 0, 1)) {
				predictedBuys = append(predictedBuys, tx)
			}
		}

		Expect(predictedBuys).To(HaveLen(1))
		Expect(predictedBuys[0].Price).To(Equal(lastBacktestClose), "fills at the last backtest close")
	})

	It("predicts with minimal forward-fill for day-before", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &predictStrategy{schedule: "0 16 * * 1-5"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 30, 0, 0, 0, 0, time.UTC)

		_, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(predictedPortfolio).NotTo(BeNil())
	})

	It("does not mutate the original account", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &predictStrategy{schedule: "0 16 * * 1-5"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)

		originalPortfolio, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		originalCash := originalPortfolio.Cash()
		originalTxnCount := len(originalPortfolio.Transactions())

		_, err = eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())

		Expect(originalPortfolio.Cash()).To(Equal(originalCash), "original cash should not change after PredictedPortfolio")
		Expect(len(originalPortfolio.Transactions())).To(Equal(originalTxnCount), "original transaction count should not change after PredictedPortfolio")
	})

	It("includes annotations and justifications on predicted portfolio", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &predictStrategy{schedule: "0 16 * * 1-5"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)

		_, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(predictedPortfolio).NotTo(BeNil())

		annotations := predictedPortfolio.Annotations()
		Expect(annotations).NotTo(BeEmpty(), "predicted portfolio should have annotations")

		transactions := predictedPortfolio.Transactions()
		for _, tx := range transactions {
			if tx.Type == asset.BuyTransaction {
				Expect(tx.Justification).To(Equal("always buy SPY"), "buy transactions should have justification")
			}
		}
	})

	It("works with a daily strategy", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &predictStrategy{schedule: "0 16 * * 1-5"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 10, 0, 0, 0, 0, time.UTC)

		_, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(predictedPortfolio).NotTo(BeNil())
	})

	It("works with a weekly strategy", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &predictStrategy{schedule: "0 16 * * 1"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 22, 0, 0, 0, 0, time.UTC)

		_, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		predictedPortfolio, err := eng.PredictedPortfolio(context.Background())
		Expect(err).NotTo(HaveOccurred())
		Expect(predictedPortfolio).NotTo(BeNil())
	})

	It("records a prediction on the account during Backtest", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		// Schedule fires on the 5th of each month; the backtest window covers
		// Jan 5, so the prediction targets Feb 5.
		strategy := &predictStrategy{schedule: "0 16 5 * *"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)

		result, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		pred := result.Prediction()
		Expect(pred).NotTo(BeNil(), "backtest should record a prediction")
		Expect(pred.Date.Format("2006-01-02")).To(Equal("2024-02-05"))

		Expect(pred.Transactions).NotTo(BeEmpty(), "prediction should include trades for the next bucket")
		for _, tx := range pred.Transactions {
			Expect(tx.Date.After(backtestEnd)).To(BeTrue(),
				"predicted transaction dated %v should be after the backtest end", tx.Date)
		}

		Expect(pred.Holdings).NotTo(BeEmpty(), "prediction should include resulting holdings")
		Expect(pred.Holdings[0].Asset.Ticker).To(Equal("SPY"))
		Expect(pred.Holdings[0].Quantity).To(BeNumerically(">", 0))
		Expect(pred.Holdings[0].MarketValue).To(BeNumerically(">", 0))

		// The strategy annotates once per Compute; only the prediction
		// run's entry belongs to the prediction, not the backtest's.
		Expect(pred.Annotations).To(HaveLen(1), "prediction should include only annotations recorded during the prediction run")
		Expect(pred.Annotations[0].Key).To(Equal("action"))
		Expect(pred.Annotations[0].Value).To(Equal("buy SPY"))

		// The prediction carries the target book its run set, without the
		// whole-share rounding the predicted holdings have.
		Expect(pred.Targets).To(Equal(map[asset.Asset]float64{spyAsset: 1.0}))

		// The prediction must not leak into the account's actual state.
		for _, tx := range result.Transactions() {
			Expect(tx.Date.After(backtestEnd)).To(BeFalse(),
				"account transaction log should not contain predicted trades")
		}

		Expect(result.Annotations()).To(HaveLen(1),
			"account annotation log should not contain predicted annotations")

		// The prediction survives a round-trip through the SQLite output.
		acct, ok := result.(*portfolio.Account)
		Expect(ok).To(BeTrue())

		dbPath := filepath.Join(GinkgoT().TempDir(), "backtest.db")
		Expect(acct.ToSQLite(dbPath)).To(Succeed())

		restored, err := portfolio.FromSQLite(dbPath)
		Expect(err).NotTo(HaveOccurred())

		restoredPred := restored.Prediction()
		Expect(restoredPred).NotTo(BeNil())
		Expect(restoredPred.Date.Format("2006-01-02")).To(Equal("2024-02-05"))
		Expect(restoredPred.Transactions).To(HaveLen(len(pred.Transactions)))
		Expect(restoredPred.Holdings).To(HaveLen(len(pred.Holdings)))
		Expect(restoredPred.Holdings[0].Asset.Ticker).To(Equal("SPY"))
		Expect(restoredPred.Annotations).To(HaveLen(1))
		Expect(restoredPred.Annotations[0].Key).To(Equal("action"))
		Expect(restoredPred.Annotations[0].Value).To(Equal("buy SPY"))
		Expect(restoredPred.Targets).To(Equal(map[asset.Asset]float64{spyAsset: 1.0}))

		// The backtest's own batch saved its targets too, and the
		// prediction run did not add a batch to the account.
		batches := restored.Batches()
		Expect(batches).To(HaveLen(1))
		Expect(batches[0].Targets).To(Equal(map[asset.Asset]float64{spyAsset: 1.0}))
	})

	It("records no predicted targets when the prediction run requests no weights", func() {
		testData := makeDailyTestData(dataStart, 400, testAssets, metrics)
		provider := data.NewTestProvider(metrics, testData)

		strategy := &quantityOnlyStrategy{schedule: "0 16 5 * *"}
		eng := engine.New(strategy,
			engine.WithDataProvider(provider),
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)

		result, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).NotTo(HaveOccurred())

		pred := result.Prediction()
		Expect(pred).NotTo(BeNil())
		Expect(pred.Transactions).NotTo(BeEmpty())
		Expect(pred.Targets).To(BeNil())
	})

	It("returns error when no schedule is set", func() {
		strategy := &noScheduleStrategy{}
		eng := engine.New(strategy,
			engine.WithAssetProvider(assetProvider),
			engine.WithInitialDeposit(100_000.0),
		)

		backtestStart := time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)
		backtestEnd := time.Date(2024, 1, 15, 0, 0, 0, 0, time.UTC)

		_, err := eng.Backtest(context.Background(), backtestStart, backtestEnd)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("schedule"))
	})
})
