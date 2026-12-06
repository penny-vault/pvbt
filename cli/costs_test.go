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

package cli

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/penny-vault/pvbt/data"
	"github.com/spf13/cobra"
)

type stubFeeProvider struct {
	rates data.RegulatoryFeeRates
	err   error
	calls int
}

func (sp *stubFeeProvider) FetchRegulatoryFeeRates(_ context.Context, _ time.Time) (data.RegulatoryFeeRates, error) {
	sp.calls++

	return sp.rates, sp.err
}

var _ = Describe("cost flags", func() {
	var (
		cmd      *cobra.Command
		provider *stubFeeProvider
	)

	BeforeEach(func() {
		cmd = &cobra.Command{}
		registerCostFlags(cmd)

		provider = &stubFeeProvider{rates: data.RegulatoryFeeRates{SECPerMillion: 20.60, TAFPerShare: 0.000195, TAFMaxPerTrade: 9.79}}
	})

	It("reads fee rates by default and leaves the fill model alone", func() {
		opts, err := resolveCostOptions(context.Background(), cmd, provider)
		Expect(err).NotTo(HaveOccurred())
		Expect(opts).To(HaveLen(1))
		Expect(provider.calls).To(Equal(1))
	})

	It("fails when the fee rates cannot be read", func() {
		provider.err = errors.New("relation \"sec_fee_rates\" does not exist")

		_, err := resolveCostOptions(context.Background(), cmd, provider)
		Expect(err).To(MatchError(ContainSubstring("sec_fee_rates")))
	})

	It("reads no rates with --fee-model none", func() {
		Expect(cmd.Flags().Set("fee-model", "none")).To(Succeed())

		opts, err := resolveCostOptions(context.Background(), cmd, provider)
		Expect(err).NotTo(HaveOccurred())
		Expect(opts).To(BeEmpty())
		Expect(provider.calls).To(Equal(0))
	})

	It("rejects an unknown fee model", func() {
		Expect(cmd.Flags().Set("fee-model", "historical")).To(Succeed())

		_, err := resolveCostOptions(context.Background(), cmd, provider)
		Expect(err).To(MatchError(ContainSubstring("unknown --fee-model")))
	})

	It("adds a fill model when any fill flag is set", func() {
		Expect(cmd.Flags().Set("fee-model", "none")).To(Succeed())
		Expect(cmd.Flags().Set("spread-bps", "5")).To(Succeed())

		opts, err := resolveCostOptions(context.Background(), cmd, provider)
		Expect(err).NotTo(HaveOccurred())
		Expect(opts).To(HaveLen(1))
	})

	It("rejects unknown fill and impact models and a negative spread", func() {
		for flag, value := range map[string]string{
			"fill-model":    "open",
			"market-impact": "mega-cap",
			"spread-bps":    "-1",
			"slippage":      "abc",
		} {
			cmd = &cobra.Command{}
			registerCostFlags(cmd)
			Expect(cmd.Flags().Set(flag, value)).To(Succeed())

			_, err := resolveCostOptions(context.Background(), cmd, provider)
			Expect(err).To(HaveOccurred(), "%s=%s", flag, value)
		}
	})

	DescribeTable("parseSlippage",
		func(value string, price, expected float64) {
			opt, err := parseSlippage(value)
			Expect(err).NotTo(HaveOccurred())
			Expect(opt(price)).To(BeNumerically("~", expected, 1e-12))
		},
		Entry("percent of price", "0.05%", 200.0, 0.10),
		Entry("dollars per share", "0.01", 200.0, 0.01),
	)

	It("treats empty slippage as none", func() {
		opt, err := parseSlippage("")
		Expect(err).NotTo(HaveOccurred())
		Expect(opt).To(BeNil())
	})
})
