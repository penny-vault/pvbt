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
	"math"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/engine"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/tradecron"
)

// specialDayStrategy records when Compute runs and delegates Setup to a closure.
type specialDayStrategy struct {
	schedule string
	warmup   int
	setup    func(eng *engine.Engine)
	compute  func(eng *engine.Engine)
	Target   asset.Asset
	fired    []string
}

func (s *specialDayStrategy) Name() string { return "specialDay" }

func (s *specialDayStrategy) Setup(eng *engine.Engine) {
	if s.setup != nil {
		s.setup(eng)
	}
}

func (s *specialDayStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: s.schedule, Warmup: s.warmup}
}

func (s *specialDayStrategy) Compute(_ context.Context, eng *engine.Engine, _ portfolio.Portfolio, _ *portfolio.Batch) error {
	s.fired = append(s.fired, eng.Now().Format("2006-01-02 15:04"))

	if s.compute != nil {
		s.compute(eng)
	}

	return nil
}

// traded returns the Compute times of the backtest itself, without the final
// Compute that the end-of-run prediction makes.
func (s *specialDayStrategy) traded() []string { return s.fired[:len(s.fired)-1] }

// specialDayParent is a monthly parent holding one child strategy.
type specialDayParent struct {
	specialDayStrategy
	Child *specialDayStrategy `weight:"1.0"`
}

var _ = Describe("Special trading days", func() {
	var (
		spy, late, never asset.Asset
		allAssets        []asset.Asset
		metrics          []data.Metric
		frame            *data.DataFrame
	)

	eastern := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, 0, 0, 0, 0, engine.NYCForTest())
	}

	newEngine := func(strategy engine.Strategy, opts ...engine.Option) *engine.Engine {
		return engine.New(strategy, append([]engine.Option{
			engine.WithDataProvider(data.NewTestProvider(metrics, frame)),
			engine.WithAssetProvider(&mockAssetProvider{assets: allAssets}),
		}, opts...)...)
	}

	run := func(strategy engine.Strategy, start, end time.Time) (*engine.Engine, portfolio.Portfolio) {
		eng := newEngine(strategy, engine.WithInitialDeposit(100_000))
		result, err := eng.Backtest(context.Background(), start, end)
		Expect(err).NotTo(HaveOccurred())

		return eng, result
	}

	BeforeEach(func() {
		tradecron.SetMarketHolidays([]tradecron.MarketHoliday{
			{Date: eastern(2026, 1, 1)},
			{Date: eastern(2025, 11, 28), EarlyClose: true, CloseTime: 1300},
		})
		DeferCleanup(func() { tradecron.SetMarketHolidays(nil) })

		spy = asset.Asset{CompositeFigi: "FIGI-SPY", Ticker: "SPY"}
		late = asset.Asset{CompositeFigi: "FIGI-LATE", Ticker: "LATE"}
		never = asset.Asset{CompositeFigi: "FIGI-NEVER", Ticker: "NEVER"}
		allAssets = []asset.Asset{spy, late, never}
		metrics = []data.Metric{data.MetricClose, data.AdjClose, data.Dividend, data.MetricHigh, data.MetricLow, data.SplitFactor, data.Volume}

		var times []time.Time
		for day := eastern(2025, 10, 1); day.Before(eastern(2026, 12, 1)); day = day.AddDate(0, 0, 1) {
			if day.Weekday() != time.Saturday && day.Weekday() != time.Sunday {
				times = append(times, day.Add(16*time.Hour))
			}
		}

		var cols [][]float64

		for _, held := range allAssets {
			for _, metric := range metrics {
				col := make([]float64, len(times))
				for idx, ts := range times {
					switch {
					case held == never, held == late && ts.Before(eastern(2026, 11, 19)):
						col[idx] = math.NaN()
					case metric == data.Dividend:
						col[idx] = 0
					case metric == data.SplitFactor:
						col[idx] = 1
					default:
						col[idx] = 100
					}
				}

				cols = append(cols, col)
			}
		}

		var err error
		frame, err = data.NewDataFrame(times, allAssets, metrics, data.Daily, cols)
		Expect(err).NotTo(HaveOccurred())
	})

	// buyAndHoldSetup is the intended use in Buy and Hold.
	buyAndHoldSetup := func(holdings ...*asset.Asset) func(*engine.Engine) {
		return func(eng *engine.Engine) {
			for _, held := range holdings {
				if date, ok := eng.FirstTradeDate(*held); ok {
					eng.ScheduleOnce(date)
				}
			}
		}
	}

	It("invests on the first trading day and then at each month-end", func() {
		strategy := &specialDayStrategy{schedule: "@monthend", setup: buyAndHoldSetup(&spy)}
		_, result := run(strategy, eastern(2026, 1, 1), eastern(2026, 3, 31))

		Expect(strategy.traded()).To(Equal([]string{
			"2026-01-02 16:00", "2026-01-30 16:00", "2026-02-27 16:00", "2026-03-31 16:00",
		}))
		Expect(result.GetMetadata(portfolio.MetaRunStart)).To(HavePrefix("2026-01-02"))
		Expect(result.Transactions()[0].Date.Format("2006-01-02")).To(Equal("2026-01-02"))
	})

	DescribeTable("runs when a holding first trades",
		func(schedule func(eng *engine.Engine)) {
			strategy := &specialDayStrategy{schedule: "@monthend", setup: schedule}
			run(strategy, eastern(2026, 11, 2), eastern(2026, 11, 30))
			Expect(strategy.traded()).To(Equal([]string{"2026-11-19 16:00", "2026-11-30 16:00"}))
		},
		Entry("via FirstTradeDate", func(eng *engine.Engine) { buyAndHoldSetup(&late, &never)(eng) }),
		Entry("via ScheduleOnFirstTrade", func(eng *engine.Engine) {
			eng.ScheduleOnFirstTrade(late)
			eng.ScheduleOnFirstTrade(never)
		}),
	)

	It("keeps a start that is a trading day, and the regular dates, unchanged", func() {
		strategy := &specialDayStrategy{schedule: "@monthend"}
		start := eastern(2026, 1, 5)
		_, result := run(strategy, start, eastern(2026, 2, 27))

		Expect(result.GetMetadata(portfolio.MetaRunStart)).To(Equal(start.Format(time.RFC3339)))
		Expect(strategy.traded()).To(Equal([]string{"2026-01-30 16:00", "2026-02-27 16:00"}))
	})

	It("runs Compute once when special days and a month-end coincide", func() {
		strategy := &specialDayStrategy{schedule: "@monthend", setup: func(eng *engine.Engine) {
			eng.ScheduleOnce(eastern(2026, 1, 30))
			eng.ScheduleOnce(eastern(2026, 1, 30).Add(16 * time.Hour))
			eng.ScheduleOnce(eastern(2026, 2, 7))
			eng.ScheduleOnce(eastern(2026, 2, 9))
		}}
		run(strategy, eastern(2026, 1, 5), eastern(2026, 2, 20))
		Expect(strategy.traded()).To(Equal([]string{"2026-01-30 16:00", "2026-02-09 16:00"}))
	})

	It("fires at the early close when the date carries a regular close time", func() {
		strategy := &specialDayStrategy{schedule: "@monthend", setup: func(eng *engine.Engine) {
			eng.ScheduleOnce(eastern(2025, 11, 28).Add(16 * time.Hour))
		}}
		run(strategy, eastern(2025, 11, 3), eastern(2025, 12, 5))
		Expect(strategy.traded()).To(Equal([]string{"2025-11-28 13:00"}))
	})

	It("adds no metric rows on special days", func() {
		metricRows := func(setup func(*engine.Engine)) int {
			acct := portfolio.New(portfolio.WithCash(100_000, eastern(2026, 1, 5)), portfolio.WithAllMetrics())
			eng := newEngine(&specialDayStrategy{schedule: "@monthend", setup: setup}, engine.WithAccount(acct))
			_, err := eng.Backtest(context.Background(), eastern(2026, 1, 5), eastern(2026, 2, 27))
			Expect(err).NotTo(HaveOccurred())

			return len(acct.Metrics())
		}

		plain := metricRows(nil)
		Expect(plain).To(BeNumerically(">", 0))
		Expect(metricRows(func(eng *engine.Engine) { eng.ScheduleOnce(eastern(2026, 1, 14)) })).To(Equal(plain))
	})

	DescribeTable("predicts the next special or regular day, whichever is first",
		func(special time.Time, expected string) {
			strategy := &specialDayStrategy{schedule: "@monthend", setup: func(eng *engine.Engine) { eng.ScheduleOnce(special) }}
			_, result := run(strategy, eastern(2026, 1, 5), eastern(2026, 2, 10))
			Expect(result.Prediction().Date.Format("2006-01-02")).To(Equal(expected))
			Expect(strategy.fired[len(strategy.fired)-1]).To(HavePrefix(expected))
		},
		Entry("special first", time.Date(2026, 2, 18, 0, 0, 0, 0, time.UTC), "2026-02-18"),
		Entry("regular first", time.Date(2026, 3, 18, 0, 0, 0, 0, time.UTC), "2026-02-27"),
	)

	It("applies a child's special days to that child only", func() {
		child := &specialDayStrategy{schedule: "@monthend", setup: func(eng *engine.Engine) { eng.ScheduleOnce(eastern(2026, 1, 14)) }}
		parent := &specialDayParent{specialDayStrategy: specialDayStrategy{schedule: "@monthend"}, Child: child}
		run(parent, eastern(2026, 1, 5), eastern(2026, 1, 30))

		Expect(child.traded()).To(Equal([]string{"2026-01-14 16:00", "2026-01-30 16:00"}))
		Expect(parent.traded()).To(Equal([]string{"2026-01-30 16:00"}))
	})

	It("runs a past special day on the start that warmup validation chose", func() {
		strategy := &specialDayStrategy{schedule: "@monthend", warmup: 5, Target: late, setup: func(eng *engine.Engine) {
			eng.ScheduleOnce(eastern(2026, 1, 5))
		}}
		eng := newEngine(strategy, engine.WithInitialDeposit(100_000), engine.WithDateRangeMode(engine.DateRangeModePermissive))
		result, err := eng.Backtest(context.Background(), eastern(2026, 11, 2), eastern(2026, 11, 27))
		Expect(err).NotTo(HaveOccurred())
		Expect(strategy.fired[0]).To(HavePrefix(result.GetMetadata(portfolio.MetaRunStart)[:10]))
		Expect(strategy.fired[0] > "2026-11-19").To(BeTrue())
	})

	It("panics when ScheduleOnce is called from Compute", func() {
		strategy := &specialDayStrategy{schedule: "@monthend", compute: func(eng *engine.Engine) {
			Expect(func() { eng.ScheduleOnce(eastern(2026, 6, 1)) }).To(PanicWith(ContainSubstring("Setup")))
		}}
		run(strategy, eastern(2026, 1, 5), eastern(2026, 1, 30))
		Expect(strategy.fired).NotTo(BeEmpty())
	})

	Context("in live mode", func() {
		It("runs a past special day at the next close", func() {
			strategy := &specialDayStrategy{schedule: "@quarterend", setup: buyAndHoldSetup(&spy)}
			eng := newEngine(strategy, engine.WithInitialDeposit(100_000))
			ctx, cancel := context.WithCancel(context.Background())

			before := time.Now()
			updates, err := eng.RunLive(ctx)
			Expect(err).NotTo(HaveOccurred())
			cancel()

			for range updates {
			}

			daily, err := tradecron.New("@close * * *", tradecron.RegularHours)
			Expect(err).NotTo(HaveOccurred())
			Expect(eng.NextFiringForTest(before)).To(BeTemporally("==", daily.Next(before)))
		})

		It("runs once when an unpriced asset starts trading", func() {
			provider := &growingProvider{TestProvider: data.NewTestProvider(metrics, frame)}
			strategy := &specialDayStrategy{schedule: "@monthend", setup: func(eng *engine.Engine) { eng.ScheduleOnFirstTrade(late) }}
			eng := engine.New(strategy,
				engine.WithDataProvider(provider),
				engine.WithAssetProvider(&mockAssetProvider{assets: allAssets}),
				engine.WithInitialDeposit(100_000),
			)
			ctx, cancel := context.WithCancel(context.Background())
			updates, err := eng.RunLive(ctx)
			Expect(err).NotTo(HaveOccurred())
			cancel()

			for range updates {
			}

			Expect(eng.LiveFirstTradeCheckForTest(context.Background())).To(BeFalse())
			provider.published = true
			Expect(eng.LiveFirstTradeCheckForTest(context.Background())).To(BeTrue())
			Expect(eng.LiveFirstTradeCheckForTest(context.Background())).To(BeFalse())
		})
	})
})

// growingProvider has no prices until published is set.
type growingProvider struct {
	*data.TestProvider
	published bool
}

func (p *growingProvider) Fetch(ctx context.Context, req data.DataRequest) (*data.DataFrame, error) {
	if !p.published {
		return data.NewDataFrame(nil, nil, nil, data.Daily, nil)
	}

	return p.TestProvider.Fetch(ctx, req)
}
