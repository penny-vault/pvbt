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

package broker_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/broker"
)

var _ = Describe("RegulatoryFees", func() {
	var (
		fees  broker.RegulatoryFees
		stock asset.Asset
	)

	BeforeEach(func() {
		fees = broker.RegulatoryFees{SECPerMillion: 20.60, TAFPerShare: 0.000195, TAFMaxPerTrade: 9.79}
		stock = asset.Asset{CompositeFigi: "FIGI-AAPL", Ticker: "AAPL", AssetType: asset.AssetTypeCommonStock}
	})

	It("rounds each fee up to the next cent", func() {
		// SEC: $1,000 x 20.60 / 1M = $0.0206 -> $0.03.
		// TAF: 10 x 0.000195 = $0.00195 -> $0.01.
		Expect(fees.SellFees(stock, 10, 100)).To(BeNumerically("~", 0.04, 1e-9))
	})

	It("does not round up an amount that is already whole cents", func() {
		onlySEC := broker.RegulatoryFees{SECPerMillion: 20}
		// $1,500 x 20 / 1M = $0.03 exactly.
		Expect(onlySEC.SellFees(stock, 15, 100)).To(BeNumerically("~", 0.03, 1e-9))
	})

	It("caps the TAF per trade", func() {
		onlyTAF := broker.RegulatoryFees{TAFPerShare: 0.000195, TAFMaxPerTrade: 9.79}
		Expect(onlyTAF.SellFees(stock, 1_000_000, 1)).To(BeNumerically("~", 9.79, 1e-9))
	})

	It("charges a short sale like any other sale", func() {
		Expect(fees.SellFees(stock, -10, 100)).To(BeNumerically("~", 0.04, 1e-9))
	})

	It("charges ETFs", func() {
		etf := asset.Asset{CompositeFigi: "FIGI-SPY", Ticker: "SPY", AssetType: asset.AssetTypeETF}
		Expect(fees.SellFees(etf, 10, 100)).To(BeNumerically("~", 0.04, 1e-9))
	})

	It("charges nothing on a mutual fund", func() {
		fund := asset.Asset{CompositeFigi: "FIGI-VFIAX", Ticker: "VFIAX", AssetType: asset.AssetTypeMutualFund}
		Expect(fees.SellFees(fund, 10, 100)).To(Equal(0.0))
	})

	It("charges nothing with the zero value", func() {
		Expect(broker.RegulatoryFees{}.SellFees(stock, 10, 100)).To(Equal(0.0))
	})
})
