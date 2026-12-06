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

package broker

import (
	"math"

	"github.com/penny-vault/pvbt/asset"
)

// RegulatoryFees holds the SEC Section 31 fee and the FINRA Trading
// Activity Fee (TAF) that brokers pass on when a security is sold,
// including a short sale. Each fee is rounded up to the next cent per
// trade, as brokers charge them. Mutual funds pay neither. A zero rate
// turns that fee off; the zero value charges nothing.
type RegulatoryFees struct {
	// SECPerMillion is the SEC fee in dollars per $1,000,000 of sale
	// proceeds.
	SECPerMillion float64

	// TAFPerShare is the TAF in dollars per share sold.
	TAFPerShare float64

	// TAFMaxPerTrade caps the TAF for one trade. Zero means no cap.
	TAFMaxPerTrade float64
}

// SellFees returns the total fees, in dollars, charged on selling qty
// shares of ast at price. It returns 0 for a mutual fund.
func (rf RegulatoryFees) SellFees(ast asset.Asset, qty, price float64) float64 {
	if ast.AssetType == asset.AssetTypeMutualFund {
		return 0
	}

	qty = math.Abs(qty)
	if qty == 0 || price <= 0 || math.IsNaN(qty) || math.IsNaN(price) {
		return 0
	}

	total := 0.0

	if rf.SECPerMillion > 0 {
		total += roundUpToCent(qty * price * rf.SECPerMillion / 1_000_000)
	}

	if rf.TAFPerShare > 0 {
		taf := roundUpToCent(qty * rf.TAFPerShare)
		if rf.TAFMaxPerTrade > 0 && taf > rf.TAFMaxPerTrade {
			taf = rf.TAFMaxPerTrade
		}

		total += taf
	}

	return total
}

// roundUpToCent rounds a dollar amount up to the next cent. A tolerance
// keeps amounts that are already whole cents, such as 0.03 computed as
// 0.030000000000000002, from rounding up a further cent.
func roundUpToCent(amount float64) float64 {
	return math.Ceil(amount*100-1e-6) / 100
}
