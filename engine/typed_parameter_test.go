package engine_test

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/engine"
	"github.com/penny-vault/pvbt/portfolio"
)

type typedParamStrategy struct {
	Holdings portfolio.WeightedAssetList `pvbt:"holdings" default:"SPY:1" suggest:"Balanced=SPY:0.6,IEF:0.4"`
	Extra    portfolio.WeightedAssetList `pvbt:"extra"`
	Period   string                      `pvbt:"period" default:"Weekly" choices:"Weekly|Monthly" suggest:"Broken=Daily"`
	Factors  []string                    `pvbt:"factors" default:"Value" choices:"Value|Momentum|Quality" suggest:"Balanced=Value,Quality"`
	Label    string                      `pvbt:"label"`
}

func (s *typedParamStrategy) Name() string           { return "TypedParam" }
func (s *typedParamStrategy) Setup(_ *engine.Engine) {}
func (s *typedParamStrategy) Compute(_ context.Context, _ *engine.Engine, _ portfolio.Portfolio, _ *portfolio.Batch) error {
	return nil
}
func (s *typedParamStrategy) Describe() engine.StrategyDescription {
	return engine.StrategyDescription{ShortCode: "typed"}
}

type badDefaultStrategy struct {
	typedParamBase
	Period string `pvbt:"period" default:"Daily" choices:"Weekly|Monthly"`
}

type badChoicesTypeStrategy struct {
	typedParamBase
	Count int `pvbt:"count" choices:"1|2"`
}

type badListDefaultStrategy struct {
	typedParamBase
	Factors []string `pvbt:"factors" default:"Value,Size" choices:"Value|Momentum"`
}

// typedParamBase supplies the Strategy methods for the invalid strategies.
type typedParamBase struct{}

func (typedParamBase) Name() string           { return "TypedParamBase" }
func (typedParamBase) Setup(_ *engine.Engine) {}
func (typedParamBase) Compute(_ context.Context, _ *engine.Engine, _ portfolio.Portfolio, _ *portfolio.Batch) error {
	return nil
}

var _ = Describe("Typed parameters", func() {
	var (
		spy, ief asset.Asset
		strategy *typedParamStrategy
		eng      *engine.Engine
	)

	BeforeEach(func() {
		spy = asset.Asset{CompositeFigi: "FIGI-SPY", Ticker: "SPY"}
		ief = asset.Asset{CompositeFigi: "FIGI-IEF", Ticker: "IEF"}
		strategy = &typedParamStrategy{}
		eng = engine.New(strategy, engine.WithAssetProvider(&mockAssetProvider{assets: []asset.Asset{spy, ief}}))
		Expect(engine.LoadAssetRegistryForTest(eng, time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC))).To(Succeed())
	})

	Context("WeightedAssetList", func() {
		It("applies the default and resolves its assets", func() {
			Expect(engine.HydrateFieldsForTest(eng, strategy)).To(Succeed())
			Expect(strategy.Holdings.Members()).To(Equal(map[asset.Asset]float64{spy: 1}))
			Expect(strategy.Extra).To(BeNil())
		})

		It("lets a preset override the default and ApplyParams override the preset", func() {
			Expect(engine.ApplyParams(eng, "Balanced", nil)).To(Succeed())
			Expect(strategy.Holdings.Members()).To(Equal(map[asset.Asset]float64{spy: 0.6, ief: 0.4}))

			Expect(engine.ApplyParams(eng, "Balanced", map[string]string{"holdings": "IEF:0.5"})).To(Succeed())
			Expect(strategy.Holdings.Members()).To(Equal(map[asset.Asset]float64{ief: 0.5}))
		})

		It("keeps and resolves values set by the caller, with or without a default tag", func() {
			strategy.Holdings = portfolio.WeightedAssetList{{Asset: asset.Asset{Ticker: "IEF"}, Weight: 0.2}}
			strategy.Extra = portfolio.WeightedAssetList{{Asset: asset.Asset{Ticker: "SPY"}, Weight: 0.1}}

			Expect(engine.HydrateFieldsForTest(eng, strategy)).To(Succeed())
			Expect(strategy.Holdings.Members()).To(Equal(map[asset.Asset]float64{ief: 0.2}))
			Expect(strategy.Extra.Members()).To(Equal(map[asset.Asset]float64{spy: 0.1}))
		})

		It("names the parameter when a value is invalid", func() {
			err := engine.ApplyParams(eng, "", map[string]string{"holdings": "SPY"})
			Expect(err).To(MatchError(And(ContainSubstring(`parameter "holdings"`), ContainSubstring("TICKER:WEIGHT"))))
		})
	})

	Context("choices", func() {
		It("accepts a listed value and rejects any other", func() {
			Expect(engine.ApplyParams(eng, "", map[string]string{"period": "Monthly"})).To(Succeed())
			Expect(strategy.Period).To(Equal("Monthly"))

			err := engine.ApplyParams(eng, "", map[string]string{"period": "Daily"})
			Expect(err).To(MatchError(And(ContainSubstring("period"), ContainSubstring("Weekly, Monthly"))))
		})

		It("rejects a preset value outside the list", func() {
			Expect(engine.ApplyParams(eng, "Broken", nil)).To(MatchError(ContainSubstring("Weekly, Monthly")))
		})

		It("selects several values on a []string field", func() {
			Expect(engine.HydrateFieldsForTest(eng, strategy)).To(Succeed())
			Expect(strategy.Factors).To(Equal([]string{"Value"}))

			Expect(engine.ApplyParams(eng, "Balanced", nil)).To(Succeed())
			Expect(strategy.Factors).To(Equal([]string{"Value", "Quality"}))

			Expect(engine.ApplyParams(eng, "", map[string]string{"factors": "Momentum, Value"})).To(Succeed())
			Expect(strategy.Factors).To(Equal([]string{"Momentum", "Value"}))
		})

		It("keeps an explicitly empty selection instead of applying the default", func() {
			Expect(engine.ApplyParams(eng, "", map[string]string{"factors": ""})).To(Succeed())
			Expect(strategy.Factors).To(BeEmpty())
		})

		It("rejects unlisted values on a []string field", func() {
			Expect(engine.ApplyParams(eng, "", map[string]string{"factors": "Value,Size"})).
				To(MatchError(And(ContainSubstring(`"Size"`), ContainSubstring("Value, Momentum, Quality"))))
		})

		It("ignores case, whitespace, and empty or repeated list values", func() {
			Expect(engine.ApplyParams(eng, "", map[string]string{
				"period":  " monthly ",
				"factors": "value,,VALUE, quality,",
			})).To(Succeed())
			Expect(strategy.Period).To(Equal("Monthly"))
			Expect(strategy.Factors).To(Equal([]string{"Value", "Quality"}))
		})

		DescribeTable("panics on an invalid tag when described or hydrated",
			func(invalid engine.Strategy, message string) {
				Expect(func() { engine.DescribeStrategy(invalid) }).To(PanicWith(ContainSubstring(message)))
				Expect(func() { _ = engine.HydrateFieldsForTest(engine.New(invalid), invalid) }).
					To(PanicWith(ContainSubstring(message)))
			},
			Entry("default outside the list", &badDefaultStrategy{}, "field Period: invalid default"),
			Entry("default outside the list on a []string field", &badListDefaultStrategy{}, "field Factors: invalid default"),
			Entry("unsupported field type", &badChoicesTypeStrategy{}, "field Count: choices tag requires"),
		)

		It("panics on an empty choice or a comma in a []string choice", func() {
			type invalid struct {
				Empty string   `choices:"Weekly|"`
				Comma []string `choices:"A,B|C"`
			}

			fields := reflect.TypeOf(invalid{})
			Expect(func() { engine.ParameterChoices(fields.Field(0)) }).To(PanicWith(ContainSubstring("empty choice")))
			Expect(func() { engine.ParameterChoices(fields.Field(1)) }).To(PanicWith(ContainSubstring("comma")))
		})
	})

	It("describes the types and lists choices only where declared", func() {
		info := engine.DescribeStrategy(strategy)

		byName := make(map[string]engine.ParameterInfo)
		for _, param := range info.Parameters {
			byName[param.Name] = param
		}

		Expect(byName["holdings"].Type).To(Equal("portfolio.WeightedAssetList"))
		Expect(byName["period"].Choices).To(Equal([]string{"Weekly", "Monthly"}))
		Expect(byName["factors"].Type).To(Equal("[]string"))
		Expect(byName["factors"].Choices).To(Equal([]string{"Value", "Momentum", "Quality"}))

		encoded, err := json.Marshal(byName["label"])
		Expect(err).NotTo(HaveOccurred())
		Expect(string(encoded)).NotTo(ContainSubstring("choices"))
	})
})
