package engine_test

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/engine"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/universe"
)

type assetParamStrategy struct {
	typedParamBase
	Bench   asset.Asset                 `pvbt:"bench" default:"SPY"`
	RiskOn  universe.Universe           `pvbt:"risk-on" default:"SPY" suggest:"Bonds=IEF,TLT"`
	Levered universe.Universe           `pvbt:"levered"`
	Weights portfolio.WeightedAssetList `pvbt:"weights"`
	TopN    int
}

func (s *assetParamStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{ShortCode: "assets"}
}

var _ = Describe("ApplyParams with asset and universe fields", func() {
	var (
		spy, ief, tlt asset.Asset
		strategy      *assetParamStrategy
		eng           *engine.Engine
	)

	BeforeEach(func() {
		spy = asset.Asset{CompositeFigi: "FIGI-SPY", Ticker: "SPY"}
		ief = asset.Asset{CompositeFigi: "FIGI-IEF", Ticker: "IEF"}
		tlt = asset.Asset{CompositeFigi: "FIGI-TLT", Ticker: "TLT"}
		strategy = &assetParamStrategy{}
		eng = engine.New(strategy, engine.WithAssetProvider(&mockAssetProvider{assets: []asset.Asset{spy, ief, tlt}}))
		Expect(engine.LoadAssetRegistryForTest(eng, time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC))).To(Succeed())
	})

	Context("before the run date is known", func() {
		BeforeEach(func() {
			eng = engine.New(strategy, engine.WithAssetProvider(&mockAssetProvider{assets: []asset.Asset{spy, ief, tlt}}))
		})

		It("leaves tickers for the run to resolve", func() {
			Expect(engine.ApplyParams(eng, "", map[string]string{"bench": "ief", "risk-on": "IEF, TLT"})).To(Succeed())
			Expect(strategy.Bench).To(Equal(asset.Asset{Ticker: "IEF"}))
			Expect(strategy.RiskOn.Assets(time.Time{})).To(Equal([]asset.Asset{{Ticker: "IEF"}, {Ticker: "TLT"}}))
		})

		It("still returns an error for an unknown ticker", func() {
			Expect(engine.ApplyParams(eng, "", map[string]string{"bench": "NOPE"})).
				To(MatchError(ContainSubstring(`unknown asset ticker "NOPE"`)))
		})
	})

	It("applies overrides, with or without a default tag", func() {
		Expect(engine.ApplyParams(eng, "", map[string]string{
			"bench": "ief", "risk-on": "IEF, TLT", "levered": "TLT",
		})).To(Succeed())
		Expect(strategy.Bench).To(Equal(ief))
		Expect(strategy.RiskOn.Assets(time.Time{})).To(Equal([]asset.Asset{ief, tlt}))
		Expect(strategy.Levered.Assets(time.Time{})).To(Equal([]asset.Asset{tlt}))
	})

	It("applies presets", func() {
		Expect(engine.ApplyParams(eng, "Bonds", nil)).To(Succeed())
		Expect(strategy.RiskOn.Assets(time.Time{})).To(Equal([]asset.Asset{ief, tlt}))
		Expect(strategy.Bench).To(Equal(spy))
	})

	It("uses the default when the value is empty", func() {
		Expect(engine.ApplyParams(eng, "", map[string]string{"bench": "", "risk-on": ""})).To(Succeed())
		Expect(strategy.Bench).To(Equal(spy))
		Expect(strategy.RiskOn.Assets(time.Time{})).To(Equal([]asset.Asset{spy}))
	})

	DescribeTable("returns an error for an unknown ticker",
		func(name, value string) {
			Expect(engine.ApplyParams(eng, "", map[string]string{name: value})).
				To(MatchError(ContainSubstring(`unknown asset ticker "NOPE"`)))
		},
		Entry("asset", "bench", "NOPE"),
		Entry("universe", "risk-on", "SPY,NOPE"),
		Entry("weighted assets", "weights", "NOPE:1"),
	)

	Context("when a command-line flag set a field that has no default tag", func() {
		It("connects the universe to the engine", func() {
			strategy.Levered = universe.NewStatic("TLT")
			eng.MarkUserParams("levered")

			Expect(engine.HydrateFieldsForTest(eng, strategy)).To(Succeed())
			Expect(strategy.Levered).To(Equal(eng.Universe(tlt)))
		})

		It("returns an error for an unknown ticker", func() {
			strategy.Levered = universe.NewStatic("NOPE")
			eng.MarkUserParams("levered")

			Expect(engine.HydrateFieldsForTest(eng, strategy)).
				To(MatchError(ContainSubstring(`unknown asset ticker "NOPE"`)))
		})
	})

	It("finds an untagged multi-word field by its parameter name", func() {
		Expect(engine.ApplyParams(eng, "", map[string]string{"top-n": "5"})).To(Succeed())
		Expect(strategy.TopN).To(Equal(5))
		Expect(engine.ApplyParams(eng, "", map[string]string{"topn": "7"})).To(Succeed())
		Expect(strategy.TopN).To(Equal(7))
	})

	It("rejects several tickers for a single asset", func() {
		Expect(engine.ApplyParams(eng, "", map[string]string{"bench": "SPY,IEF"})).
			To(MatchError(ContainSubstring("single ticker")))
	})
})
