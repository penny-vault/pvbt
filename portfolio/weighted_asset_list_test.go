package portfolio_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/portfolio"
)

var _ = Describe("WeightedAssetList", func() {
	parse := func(text string) (portfolio.WeightedAssetList, error) {
		var weights portfolio.WeightedAssetList

		err := weights.UnmarshalText([]byte(text))

		return weights, err
	}

	DescribeTable("accepts valid holdings",
		func(text string, expected portfolio.WeightedAssetList) {
			weights, err := parse(text)
			Expect(err).NotTo(HaveOccurred())
			Expect(weights).To(Equal(expected))
		},
		Entry("in order, with a total of exactly 1", "SPY:0.6,IEF:0.4", portfolio.WeightedAssetList{
			{Asset: asset.Asset{Ticker: "SPY"}, Weight: 0.6},
			{Asset: asset.Asset{Ticker: "IEF"}, Weight: 0.4},
		}),
		Entry("with whitespace and lowercase tickers", " spy : 0.5 , tlt:0.25 ", portfolio.WeightedAssetList{
			{Asset: asset.Asset{Ticker: "SPY"}, Weight: 0.5},
			{Asset: asset.Asset{Ticker: "TLT"}, Weight: 0.25},
		}),
		Entry("with a zero weight", "SPY:0", portfolio.WeightedAssetList{
			{Asset: asset.Asset{Ticker: "SPY"}, Weight: 0},
		}),
	)

	It("allows rounding in the total", func() {
		_, err := parse("AA:0.33334,BB:0.33334,CC:0.33334")
		Expect(err).NotTo(HaveOccurred())
	})

	It("ignores empty entries", func() {
		weights, err := parse("SPY:0.5,,IEF:0.5,")
		Expect(err).NotTo(HaveOccurred())
		Expect(weights).To(HaveLen(2))
	})

	DescribeTable("rejects invalid holdings and names the pair",
		func(text, offender, reason string) {
			_, err := parse(text)
			Expect(err).To(MatchError(And(ContainSubstring(offender), ContainSubstring(reason))))
		},
		Entry("empty value", " ", "no assets", "TICKER:WEIGHT"),
		Entry("missing colon", "SPY:0.5,TLT", `"TLT"`, "expected TICKER:WEIGHT"),
		Entry("only commas", ",,", "no assets", "TICKER:WEIGHT"),
		Entry("empty ticker", "SPY:0.5,:0.1", `":0.1"`, "ticker is empty"),
		Entry("non-numeric weight", "SPY:half", `"SPY:half"`, "parsing weight"),
		Entry("NaN weight", "SPY:NaN", `"SPY:NaN"`, "finite"),
		Entry("infinite weight", "SPY:Inf", `"SPY:Inf"`, "finite"),
		Entry("negative weight", "SPY:-0.1", `"SPY:-0.1"`, "negative"),
		Entry("repeated ticker", "SPY:0.1,spy:0.2", `"spy:0.2"`, "repeated"),
		Entry("total above 1", "SPY:0.6,TLT:0.5", `"TLT:0.5"`, "above the maximum of 1"),
	)

	It("leaves the value unchanged when parsing fails", func() {
		weights, err := parse("SPY:1")
		Expect(err).NotTo(HaveOccurred())
		Expect(weights.UnmarshalText([]byte("TLT:2"))).NotTo(Succeed())
		Expect(weights).To(HaveLen(1))
		Expect(weights[0].Asset.Ticker).To(Equal("SPY"))
	})

	It("round-trips through MarshalText", func() {
		original, err := parse("SPY:0.3333333333,IEF:0.4")
		Expect(err).NotTo(HaveOccurred())

		text, err := original.MarshalText()
		Expect(err).NotTo(HaveOccurred())
		Expect(string(text)).To(Equal("SPY:0.3333333333,IEF:0.4"))

		restored, err := parse(string(text))
		Expect(err).NotTo(HaveOccurred())
		Expect(restored).To(Equal(original))
	})

	It("resolves assets and returns them as allocation members", func() {
		weights, err := parse("SPY:0.6,IEF:0.3")
		Expect(err).NotTo(HaveOccurred())

		resolve := func(ticker string) asset.Asset {
			return asset.Asset{Ticker: ticker, CompositeFigi: "FIGI-" + ticker}
		}
		Expect(weights.ResolveAssets(resolve)).To(Succeed())
		Expect(weights.Members()).To(Equal(map[asset.Asset]float64{
			resolve("SPY"): 0.6,
			resolve("IEF"): 0.3,
		}))
	})
})
