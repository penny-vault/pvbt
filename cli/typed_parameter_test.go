package cli

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/cobra"

	"github.com/penny-vault/pvbt/engine"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/universe"
)

type typedFlagStrategy struct {
	Holdings portfolio.WeightedAssetList `pvbt:"holdings" desc:"target holdings" default:"SPY:1"`
	Extra    portfolio.WeightedAssetList `pvbt:"extra"`
	Period   string                      `pvbt:"period" default:"Weekly" choices:"Weekly|Monthly" suggest:"Broken=Daily"`
	Mode     string                      `pvbt:"mode" choices:"Fast|Slow"`
	Factors  []string                    `pvbt:"factors" default:"Value" choices:"Value|Momentum"`
	Lookback int                         `pvbt:"lookback" default:"5"`
	Score    int                         `pvbt:"score" min:"1" max:"9"`
	RiskOn   universe.Universe           `pvbt:"risk-on" default:"SPY"`
}

func (s *typedFlagStrategy) Name() string           { return "typedFlag" }
func (s *typedFlagStrategy) Setup(_ *engine.Engine) {}
func (s *typedFlagStrategy) Compute(_ context.Context, _ *engine.Engine, _ portfolio.Portfolio, _ *portfolio.Batch) error {
	return nil
}

var _ = Describe("Typed parameter flags", func() {
	var strategy *typedFlagStrategy

	BeforeEach(func() {
		strategy = &typedFlagStrategy{}
	})

	run := func(args ...string) error {
		rootCmd, _ := buildTestCmd(strategy, nil)
		rootCmd.SilenceUsage = true
		rootCmd.SilenceErrors = true
		rootCmd.SetArgs(append([]string{"backtest"}, args...))

		return rootCmd.Execute()
	}

	It("registers a string flag with the default", func() {
		cmd := &cobra.Command{Use: "test"}
		registerStrategyFlags(cmd, strategy)

		flag := cmd.Flags().Lookup("holdings")
		Expect(flag).NotTo(BeNil())
		Expect(flag.Value.Type()).To(Equal("string"))
		Expect(flag.DefValue).To(Equal("SPY:1"))
		Expect(flag.Usage).To(Equal("target holdings"))
	})

	It("uses the current value as the flag default when there is no default tag", func() {
		Expect(strategy.Extra.UnmarshalText([]byte("TLT:0.5"))).To(Succeed())

		cmd := &cobra.Command{Use: "test"}
		registerStrategyFlags(cmd, strategy)
		Expect(cmd.Flags().Lookup("extra").DefValue).To(Equal("TLT:0.5"))
	})

	It("applies defaults and leaves parameters without one unset", func() {
		Expect(run()).To(Succeed())
		Expect(strategy.Holdings).To(HaveLen(1))
		Expect(strategy.Extra).To(BeNil())
		Expect(strategy.Mode).To(BeEmpty())
		Expect(strategy.Factors).To(Equal([]string{"Value"}))
	})

	It("applies values from the command line", func() {
		Expect(run("--holdings", "SPY:0.5,TLT:0.5", "--period", "Monthly", "--factors", "Value,Momentum")).To(Succeed())
		Expect(strategy.Holdings).To(HaveLen(2))
		Expect(strategy.Holdings[1].Asset.Ticker).To(Equal("TLT"))
		Expect(strategy.Period).To(Equal("Monthly"))
		Expect(strategy.Factors).To(Equal([]string{"Value", "Momentum"}))
	})

	DescribeTable("fails on an invalid value and names the flag",
		func(flagName string, args ...string) {
			Expect(run(args...)).To(MatchError(ContainSubstring(flagName)))
		},
		Entry("holdings", "--holdings", "--holdings", "SPY:2"),
		Entry("blank holdings that have a default", "--holdings", "--holdings", ""),
		Entry("choice", "--period", "--period", "Daily"),
		Entry("blank choice that has a default", "--period", "--period", ""),
		Entry("choice list", "--factors", "--factors", "Value,Size"),
		Entry("preset outside the choices", "--period", "--preset", "Broken"),
		Entry("number above its maximum", "--score", "--score", "10"),
		Entry("explicit zero below its minimum", "--score", "--score", "0"),
	)

	It("treats a blank value as unset when there is no default", func() {
		Expect(run("--extra", "", "--mode", "")).To(Succeed())
		Expect(strategy.Extra).To(BeNil())
		Expect(strategy.Mode).To(BeEmpty())
	})

	It("writes the text form to the run metadata", func() {
		Expect(run("--holdings", "SPY:0.5,TLT:0.5", "--factors", "Value,Momentum")).To(Succeed())

		params, err := strategyParams(strategy)
		Expect(err).NotTo(HaveOccurred())
		Expect(params).To(HaveKeyWithValue("holdings", "SPY:0.5,TLT:0.5"))
		Expect(params).To(HaveKeyWithValue("factors", "Value,Momentum"))
	})

	Context("in a study", func() {
		var cmd *cobra.Command

		BeforeEach(func() {
			cmd = &cobra.Command{Use: "test"}
			registerStrategyFlagsForSweep(cmd, strategy)
		})

		It("rejects a sweep over WeightedAssetList", func() {
			Expect(cmd.Flags().Set("holdings", "0:1:0.1")).To(Succeed())

			_, err := collectParamSweeps(cmd, strategy)
			Expect(err).To(MatchError(And(ContainSubstring(`"holdings" cannot be swept`), ContainSubstring("portfolio.WeightedAssetList"))))
		})

		It("passes a fixed value through while sweeping another parameter", func() {
			Expect(cmd.Flags().Set("holdings", "TLT:1")).To(Succeed())
			Expect(cmd.Flags().Set("risk-on", "QQQ,IWM")).To(Succeed())
			Expect(cmd.Flags().Set("lookback", "1:5:1")).To(Succeed())

			sweeps, err := collectParamSweeps(cmd, strategy)
			Expect(err).NotTo(HaveOccurred())
			Expect(sweeps).To(HaveLen(1))

			fixed, err := collectFixedParams(cmd, strategy, sweeps)
			Expect(err).NotTo(HaveOccurred())
			Expect(fixed).To(Equal(map[string]string{"holdings": "TLT:1", "risk-on": "QQQ,IWM"}))
		})

		It("rejects a range that goes past a parameter's limits", func() {
			Expect(cmd.Flags().Set("score", "1:12:1")).To(Succeed())

			_, err := collectParamSweeps(cmd, strategy)
			Expect(err).To(MatchError(And(ContainSubstring("--score"), ContainSubstring("maximum of 9"))))
		})

		It("rejects invalid fixed values before any run starts", func() {
			Expect(cmd.Flags().Set("period", "1:3:1")).To(Succeed())

			sweeps, err := collectParamSweeps(cmd, strategy)
			Expect(err).NotTo(HaveOccurred())

			_, err = collectFixedParams(cmd, strategy, sweeps)
			Expect(err).To(MatchError(ContainSubstring("--period")))
		})
	})
})
