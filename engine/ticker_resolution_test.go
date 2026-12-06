package engine_test

import (
	"context"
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

	It("resolves a ticker named during Compute on the simulation date", func() {
		// VEA changes hands in the middle of the run.
		before := asset.Asset{CompositeFigi: "FIGI-VEA-A", Ticker: "VEA", Listed: ymd(2020, 1, 2), Delisted: ymd(2024, 2, 15)}
		after := asset.Asset{CompositeFigi: "FIGI-VEA-B", Ticker: "VEA", Listed: ymd(2024, 2, 15)}
		strategy := &reusedTickerStrategy{}

		_, err := run(strategy, []asset.Asset{before, after}, ymd(2024, 2, 1), ymd(2024, 2, 29))
		Expect(err).NotTo(HaveOccurred())

		Expect(strategy.Fund).To(Equal(before))
		Expect(strategy.firstComputeHit).To(Equal(before))
		Expect(strategy.lastComputeHit).To(Equal(after))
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
			ContainSubstring(`no security held ticker "VEA" on 2005-03-01`),
			ContainSubstring("BBG000QVFB47"),
			ContainSubstring("PVGZGQKZT203"),
		)))
	})

	It("fails, naming the ticker and FIGIs, when more than one security held the ticker", func() {
		overlapping := asset.Asset{CompositeFigi: "FIGI-VEA-DUP", Ticker: "VEA", Listed: ymd(2020, 1, 2)}

		_, err := run(&reusedTickerStrategy{}, []asset.Asset{etf, overlapping}, ymd(2024, 2, 1), ymd(2024, 2, 29))
		Expect(err).To(MatchError(And(
			ContainSubstring(`more than one security held ticker "VEA" on 2024-02-01`),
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
