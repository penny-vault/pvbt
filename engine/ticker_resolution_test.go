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
	"github.com/penny-vault/pvbt/universe"
)

// reusedTickerStrategy names the ticker VEA in every way a strategy can: an
// asset field default, a universe field default, a benchmark, and a lookup
// during Compute.
type reusedTickerStrategy struct {
	Fund  asset.Asset       `pvbt:"fund" default:"VEA"`
	Risky universe.Universe `pvbt:"risky" default:"VEA"`

	benchmark       string
	firstComputeHit asset.Asset
	lastComputeHit  asset.Asset
}

func (s *reusedTickerStrategy) Name() string           { return "reusedTicker" }
func (s *reusedTickerStrategy) Setup(_ *engine.Engine) {}

func (s *reusedTickerStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: "0 16 * * 1-5", Benchmark: s.benchmark}
}

func (s *reusedTickerStrategy) Compute(_ context.Context, eng *engine.Engine, _ portfolio.Portfolio, _ *portfolio.Batch) error {
	resolved := eng.Asset("VEA")
	if s.firstComputeHit == (asset.Asset{}) {
		s.firstComputeHit = resolved
	}

	s.lastComputeHit = resolved

	return nil
}

func ymd(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

var _ = Describe("Resolving a reused ticker", func() {
	var (
		etf     asset.Asset
		old2003 asset.Asset
		metrics []data.Metric
	)

	BeforeEach(func() {
		// pv-data holds two securities with the ticker VEA.
		etf = asset.Asset{CompositeFigi: "BBG000QVFB47", Ticker: "VEA", AssetType: asset.AssetTypeETF, Listed: ymd(2007, 7, 26)}
		old2003 = asset.Asset{CompositeFigi: "PVGZGQKZT203", Ticker: "VEA", Listed: ymd(2003, 9, 10), Delisted: ymd(2003, 11, 15)}
		metrics = []data.Metric{data.MetricClose, data.AdjClose, data.Dividend, data.MetricHigh, data.MetricLow, data.SplitFactor, data.Volume}
	})

	run := func(strategy engine.Strategy, registry []asset.Asset, start, end time.Time, opts ...engine.Option) (portfolio.Portfolio, error) {
		days := int(end.Sub(start).Hours()/24) + 60
		df := makeDailyTestData(start.AddDate(0, 0, -30), days, registry, metrics)

		allOpts := append([]engine.Option{
			engine.WithDataProvider(data.NewTestProvider(metrics, df)),
			engine.WithAssetProvider(&mockAssetProvider{assets: registry}),
			engine.WithInitialDeposit(100_000.0),
		}, opts...)

		return engine.New(strategy, allOpts...).Backtest(context.Background(), start, end)
	}

	DescribeTable("resolves to the security that held the ticker on the backtest dates",
		func(registryOrder func() []asset.Asset, start, end time.Time, want func() asset.Asset) {
			strategy := &reusedTickerStrategy{benchmark: "VEA"}

			fund, err := run(strategy, registryOrder(), start, end)
			Expect(err).NotTo(HaveOccurred())

			Expect(strategy.Fund).To(Equal(want()))
			Expect(strategy.Risky.Assets(start)).To(Equal([]asset.Asset{want()}))
			Expect(strategy.lastComputeHit).To(Equal(want()))
			Expect(fund.(*portfolio.Account).Benchmark()).To(Equal(want()))
		},
		Entry("2024 run, ETF listed first", func() []asset.Asset { return []asset.Asset{etf, old2003} },
			ymd(2024, 2, 1), ymd(2024, 2, 29), func() asset.Asset { return etf }),
		Entry("2024 run, 2003 security listed first", func() []asset.Asset { return []asset.Asset{old2003, etf} },
			ymd(2024, 2, 1), ymd(2024, 2, 29), func() asset.Asset { return etf }),
		Entry("October 2003 run", func() []asset.Asset { return []asset.Asset{etf, old2003} },
			ymd(2003, 10, 1), ymd(2003, 10, 31), func() asset.Asset { return old2003 }),
	)

	It("resolves the --benchmark override the same way", func() {
		strategy := &reusedTickerStrategy{}

		fund, err := run(strategy, []asset.Asset{old2003, etf}, ymd(2024, 2, 1), ymd(2024, 2, 29),
			engine.WithBenchmarkTicker("VEA"))
		Expect(err).NotTo(HaveOccurred())
		Expect(fund.(*portfolio.Account).Benchmark()).To(Equal(etf))
	})

	It("resolves to the last security to hold the ticker during the run, in Setup and Compute alike", func() {
		// VEA changes hands in the middle of the run.
		before := asset.Asset{CompositeFigi: "FIGI-VEA-A", Ticker: "VEA", Listed: ymd(2020, 1, 2), Delisted: ymd(2024, 2, 15)}
		after := asset.Asset{CompositeFigi: "FIGI-VEA-B", Ticker: "VEA", Listed: ymd(2024, 2, 15)}
		strategy := &reusedTickerStrategy{benchmark: "VEA"}

		fund, err := run(strategy, []asset.Asset{before, after}, ymd(2024, 2, 1), ymd(2024, 2, 29))
		Expect(err).NotTo(HaveOccurred())

		Expect(strategy.Fund).To(Equal(after))
		Expect(strategy.Risky.Assets(ymd(2024, 2, 1))).To(Equal([]asset.Asset{after}))
		Expect(strategy.firstComputeHit).To(Equal(after))
		Expect(strategy.lastComputeHit).To(Equal(after))
		Expect(fund.(*portfolio.Account).Benchmark()).To(Equal(after))
	})

	It("resolves a run spanning both securities to the later one, which lists after the run starts", func() {
		strategy := &reusedTickerStrategy{benchmark: "VEA"}

		fund, err := run(strategy, []asset.Asset{etf, old2003}, ymd(2003, 9, 2), ymd(2008, 3, 31))
		Expect(err).NotTo(HaveOccurred())

		Expect(strategy.Fund).To(Equal(etf))
		Expect(strategy.Risky.Assets(ymd(2003, 9, 2))).To(Equal([]asset.Asset{etf}))
		Expect(strategy.firstComputeHit).To(Equal(etf))
		Expect(fund.(*portfolio.Account).Benchmark()).To(Equal(etf))
	})

	DescribeTable("resolves a reference that gives the FIGI to exactly that security",
		func(fund, risky, benchmark string) {
			strategy := &reusedTickerStrategy{}

			eng := engine.New(strategy,
				engine.WithDataProvider(data.NewTestProvider(metrics, makeDailyTestData(ymd(2003, 8, 1), 1750, []asset.Asset{etf, old2003}, metrics))),
				engine.WithAssetProvider(&mockAssetProvider{assets: []asset.Asset{etf, old2003}}),
				engine.WithInitialDeposit(100_000.0),
				engine.WithBenchmarkTicker(benchmark),
			)
			Expect(engine.ApplyParams(eng, "", map[string]string{"fund": fund, "risky": risky})).To(Succeed())

			acct, err := eng.Backtest(context.Background(), ymd(2003, 9, 2), ymd(2008, 3, 31))
			Expect(err).NotTo(HaveOccurred())

			Expect(strategy.Fund).To(Equal(old2003))
			Expect(strategy.Risky.Assets(ymd(2003, 9, 2))).To(Equal([]asset.Asset{old2003}))
			Expect(acct.(*portfolio.Account).Benchmark()).To(Equal(old2003))
		},
		Entry("as TICKER@FIGI", "VEA@PVGZGQKZT203", "VEA@PVGZGQKZT203", "VEA@PVGZGQKZT203"),
		Entry("as a bare FIGI", "PVGZGQKZT203", "PVGZGQKZT203", "PVGZGQKZT203"),
	)

	It("fails when the FIGI given with a ticker never belonged to that ticker", func() {
		_, err := run(&reusedTickerStrategy{}, []asset.Asset{etf, old2003}, ymd(2024, 2, 1), ymd(2024, 2, 29),
			engine.WithBenchmarkTicker("VEA@BBG000NOPE00"))
		Expect(err).To(MatchError(And(
			ContainSubstring(`ticker "VEA" never belonged to FIGI BBG000NOPE00`),
			ContainSubstring("BBG000QVFB47"),
			ContainSubstring("PVGZGQKZT203"),
		)))
	})

	It("fails when the security a FIGI names was not listed during the run", func() {
		_, err := run(&reusedTickerStrategy{}, []asset.Asset{etf, old2003}, ymd(2024, 2, 1), ymd(2024, 2, 29),
			engine.WithBenchmarkTicker("VEA@PVGZGQKZT203"))
		Expect(err).To(MatchError(ContainSubstring("security VEA@PVGZGQKZT203 (PVGZGQKZT203 listed 2003-09-10 to 2003-11-15) was not listed during 2024-02-01")))
	})

	It("resolves parameters applied before the run against the run's start date", func() {
		strategy := &reusedTickerStrategy{}
		registry := []asset.Asset{old2003, etf}
		df := makeDailyTestData(ymd(2024, 1, 1), 90, registry, metrics)
		eng := engine.New(strategy,
			engine.WithDataProvider(data.NewTestProvider(metrics, df)),
			engine.WithAssetProvider(&mockAssetProvider{assets: registry}),
			engine.WithInitialDeposit(100_000.0),
		)

		Expect(engine.ApplyParams(eng, "", map[string]string{"fund": "VEA", "risky": "VEA"})).To(Succeed())

		_, err := eng.Backtest(context.Background(), ymd(2024, 2, 1), ymd(2024, 2, 29))
		Expect(err).NotTo(HaveOccurred())
		Expect(strategy.Fund).To(Equal(etf))
		Expect(strategy.Risky.Assets(ymd(2024, 2, 1))).To(Equal([]asset.Asset{etf}))
	})

	It("fails, naming the ticker and FIGIs, when no security held the ticker", func() {
		_, err := run(&reusedTickerStrategy{}, []asset.Asset{etf, old2003}, ymd(2005, 3, 1), ymd(2005, 3, 31))
		Expect(err).To(MatchError(And(
			ContainSubstring(`no security held ticker "VEA" during 2005-03-01`),
			ContainSubstring("BBG000QVFB47"),
			ContainSubstring("PVGZGQKZT203"),
		)))
	})

	It("fails, naming the ticker and FIGIs, when more than one security held the ticker at the end of its time in the run", func() {
		overlapping := asset.Asset{CompositeFigi: "FIGI-VEA-DUP", Ticker: "VEA", Listed: ymd(2020, 1, 2)}

		_, err := run(&reusedTickerStrategy{}, []asset.Asset{etf, overlapping}, ymd(2024, 2, 1), ymd(2024, 2, 29))
		Expect(err).To(MatchError(And(
			ContainSubstring(`more than one security held ticker "VEA" at the same time during 2024-02-01`),
			ContainSubstring("VEA@<FIGI>"),
			ContainSubstring("BBG000QVFB47"),
			ContainSubstring("FIGI-VEA-DUP"),
		)))
	})

	It("fails when the benchmark ticker matches no security on the start date", func() {
		strategy := &reusedTickerStrategy{}
		strategy.Fund = etf
		strategy.Risky = universe.NewStatic("VEA")

		_, err := run(strategy, []asset.Asset{etf}, ymd(2024, 2, 1), ymd(2024, 2, 29),
			engine.WithBenchmarkTicker("NOPE"))
		Expect(err).To(MatchError(ContainSubstring(`resolving benchmark: unknown asset ticker "NOPE"`)))
	})
})

// lateListingStrategy names a security that lists after the run starts in
// every way the production failures did: a universe parameter default, a
// splice built in Setup, and an Engine.Asset lookup in Setup. Each Compute
// buys one share of the late security.
type lateListingStrategy struct {
	Funds universe.Universe `pvbt:"funds" default:"SPY,TQQQ"`

	Levered universe.Universe

	lookupDirect bool
	direct       asset.Asset
}

func (s *lateListingStrategy) Name() string { return "lateListing" }

func (s *lateListingStrategy) Setup(eng *engine.Engine) {
	s.Levered = eng.SpliceUniverse("TQQQ", universe.SplicePeriod{
		Ticker: "QLD",
		Before: ymd(2010, 2, 11),
	})

	if s.lookupDirect {
		s.direct = eng.Asset("TQQQ")
	}
}

func (s *lateListingStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: "0 16 * * 1-5", Benchmark: "SPY", Warmup: 5}
}

func (s *lateListingStrategy) Compute(ctx context.Context, _ *engine.Engine, _ portfolio.Portfolio, batch *portfolio.Batch) error {
	if !s.lookupDirect {
		return nil
	}

	return batch.Order(ctx, s.direct, portfolio.Buy, 1)
}

// makeListedTestData builds daily prices like makeDailyTestData, except that
// each asset has no data (NaN) before its listing date, as in pv-data.
func makeListedTestData(start time.Time, nDays int, testAssets []asset.Asset, metrics []data.Metric) *data.DataFrame {
	times := make([]time.Time, nDays)
	for dayIdx := range times {
		day := start.AddDate(0, 0, dayIdx)
		times[dayIdx] = time.Date(day.Year(), day.Month(), day.Day(), 16, 0, 0, 0, time.UTC)
	}

	columns := make([][]float64, 0, len(testAssets)*len(metrics))

	for _, testAsset := range testAssets {
		for _, metric := range metrics {
			column := make([]float64, nDays)

			for dayIdx, day := range times {
				switch {
				case !testAsset.Listed.IsZero() && day.Before(testAsset.Listed):
					column[dayIdx] = math.NaN()
				case metric == data.SplitFactor:
					column[dayIdx] = 1.0
				case metric == data.Dividend:
					column[dayIdx] = 0.0
				default:
					column[dayIdx] = 100.0 + float64(dayIdx)
				}
			}

			columns = append(columns, column)
		}
	}

	df, err := data.NewDataFrame(times, testAssets, metrics, data.Daily, columns)
	Expect(err).NotTo(HaveOccurred())

	return df
}

var _ = Describe("Resolving a ticker that lists after the run starts", func() {
	var (
		spy      asset.Asset
		qld      asset.Asset
		tqqq     asset.Asset
		registry []asset.Asset
		metrics  []data.Metric
	)

	BeforeEach(func() {
		spy = asset.Asset{CompositeFigi: "BBG000BDTBL9", Ticker: "SPY", AssetType: asset.AssetTypeETF, Listed: ymd(1993, 1, 29)}
		qld = asset.Asset{CompositeFigi: "BBG000BSMBM4", Ticker: "QLD", AssetType: asset.AssetTypeETF, Listed: ymd(2006, 6, 21)}
		tqqq = asset.Asset{CompositeFigi: "BBG000QB9Y48", Ticker: "TQQQ", AssetType: asset.AssetTypeETF, Listed: ymd(2010, 2, 11)}
		registry = []asset.Asset{spy, qld, tqqq}
		metrics = []data.Metric{data.MetricClose, data.AdjClose, data.Dividend, data.MetricHigh, data.MetricLow, data.SplitFactor, data.Volume}
	})

	run := func(strategy engine.Strategy, start, end time.Time) (portfolio.Portfolio, error) {
		df := makeListedTestData(ymd(2009, 11, 2), 200, registry, metrics)

		return engine.New(strategy,
			engine.WithDataProvider(data.NewTestProvider(metrics, df)),
			engine.WithAssetProvider(&mockAssetProvider{assets: registry}),
			engine.WithInitialDeposit(100_000.0),
		).Backtest(context.Background(), start, end)
	}

	It("runs, and the security trades only once it lists", func() {
		strategy := &lateListingStrategy{lookupDirect: true}

		acct, err := run(strategy, ymd(2010, 1, 4), ymd(2010, 3, 31))
		Expect(err).NotTo(HaveOccurred())

		Expect(strategy.direct).To(Equal(tqqq))
		Expect(strategy.Funds.Assets(ymd(2010, 1, 4))).To(Equal([]asset.Asset{spy, tqqq}))
		Expect(strategy.Levered.Assets(ymd(2010, 1, 15))).To(Equal([]asset.Asset{qld}))
		Expect(strategy.Levered.Assets(ymd(2010, 3, 1))).To(Equal([]asset.Asset{tqqq}))

		var buys []portfolio.Transaction

		for _, txn := range acct.Transactions() {
			if txn.Type == asset.BuyTransaction {
				buys = append(buys, txn)
			}
		}

		Expect(buys).NotTo(BeEmpty())

		for _, buy := range buys {
			Expect(buy.Asset).To(Equal(tqqq))
			Expect(buy.Date.Before(tqqq.Listed)).To(BeFalse(), "bought on %s, before TQQQ listed", buy.Date)
		}
	})

	It("does not resolve a splice segment that starts after the run ends", func() {
		strategy := &lateListingStrategy{}
		strategy.Funds = universe.NewStatic("SPY")

		_, err := run(strategy, ymd(2010, 1, 4), ymd(2010, 1, 29))
		Expect(err).NotTo(HaveOccurred())

		Expect(strategy.Levered.Assets(ymd(2010, 1, 15))).To(Equal([]asset.Asset{qld}))
	})

	It("fails when the ticker belongs to no security at any point in the run", func() {
		strategy := &lateListingStrategy{lookupDirect: true}
		strategy.Funds = universe.NewStatic("SPY")

		Expect(func() {
			_, _ = run(strategy, ymd(2010, 1, 4), ymd(2010, 1, 29))
		}).To(PanicWith(ContainSubstring(`no security held ticker "TQQQ" during 2010-01-04`)))
	})
})

// figiStrategy holds one asset parameter and does nothing else.
type figiStrategy struct {
	Fund asset.Asset `pvbt:"fund"`
}

func (s *figiStrategy) Name() string           { return "figi" }
func (s *figiStrategy) Setup(_ *engine.Engine) {}

func (s *figiStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{Schedule: "0 16 * * 1-5"}
}

func (s *figiStrategy) Compute(_ context.Context, _ *engine.Engine, _ portfolio.Portfolio, _ *portfolio.Batch) error {
	return nil
}

var _ = Describe("Resolving a FIGI that has used more than one ticker", func() {
	// pv-data's rows for Meta Platforms: one per ticker it has used, plus an
	// unrelated ETF that held META before the rename.
	var (
		fbRow     = asset.Asset{CompositeFigi: "BBG000MM2P62", Ticker: "FB", AssetType: asset.AssetTypeCommonStock, Listed: ymd(2012, 5, 18), Delisted: ymd(2022, 6, 9)}
		metaRow   = asset.Asset{CompositeFigi: "BBG000MM2P62", Ticker: "META", AssetType: asset.AssetTypeCommonStock, Listed: ymd(2022, 6, 9)}
		metaETF   = asset.Asset{CompositeFigi: "BBG011J1MN62", Ticker: "META", AssetType: asset.AssetTypeETF, Listed: ymd(2021, 6, 30), Delisted: ymd(2022, 1, 29)}
		metaWhole = asset.Asset{CompositeFigi: "BBG000MM2P62", Ticker: "META", AssetType: asset.AssetTypeCommonStock, Listed: ymd(2012, 5, 18)}
	)

	DescribeTable("resolves to the FIGI's whole record, whichever order the rows load in",
		func(ref string, registry []asset.Asset, start, end time.Time) {
			metrics := []data.Metric{data.MetricClose, data.AdjClose, data.Dividend, data.MetricHigh, data.MetricLow, data.SplitFactor, data.Volume}
			strategy := &figiStrategy{}

			eng := engine.New(strategy,
				engine.WithDataProvider(data.NewTestProvider(metrics, makeDailyTestData(start.AddDate(0, 0, -30), 120, []asset.Asset{metaWhole, metaETF}, metrics))),
				engine.WithAssetProvider(&mockAssetProvider{assets: registry}),
				engine.WithInitialDeposit(100_000.0),
			)
			Expect(engine.ApplyParams(eng, "", map[string]string{"fund": ref})).To(Succeed())

			_, err := eng.Backtest(context.Background(), start, end)
			Expect(err).NotTo(HaveOccurred())
			Expect(strategy.Fund).To(Equal(metaWhole))
		},
		Entry("bare FIGI, 2023 run", "BBG000MM2P62", []asset.Asset{metaRow, fbRow, metaETF}, ymd(2023, 2, 1), ymd(2023, 2, 28)),
		Entry("bare FIGI, 2013 run", "BBG000MM2P62", []asset.Asset{fbRow, metaRow, metaETF}, ymd(2013, 2, 1), ymd(2013, 2, 28)),
		Entry("META@FIGI, 2013 run", "META@BBG000MM2P62", []asset.Asset{metaRow, fbRow, metaETF}, ymd(2013, 2, 1), ymd(2013, 2, 28)),
		Entry("FB@FIGI, 2023 run", "FB@BBG000MM2P62", []asset.Asset{fbRow, metaRow, metaETF}, ymd(2023, 2, 1), ymd(2023, 2, 28)),
	)
})
