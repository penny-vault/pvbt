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

package portfolio

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/penny-vault/pvbt/asset"
)

// maxTotalWeight is slightly above 1 so that weights rounded by hand, such as
// three of 0.33334, are accepted.
const maxTotalWeight = 1.0001

// WeightedAsset is an asset and its weight in a WeightedAssetList.
type WeightedAsset struct {
	Asset  asset.Asset
	Weight float64
}

// WeightedAssetList is a strategy parameter that assigns a weight to each of
// a list of assets, written as "SPY:0.6,IEF:0.4". Weights must be >= 0 and sum
// to at most 1. When used as an allocation, the rest is held in cash.
type WeightedAssetList []WeightedAsset

// UnmarshalText parses comma-separated TICKER:WEIGHT pairs, ignoring empty
// ones. The parsed assets carry only a ticker until ResolveAssets is called.
func (list *WeightedAssetList) UnmarshalText(text []byte) error {
	pairs := strings.Split(string(text), ",")
	parsed := make(WeightedAssetList, 0, len(pairs))
	seen := make(map[string]struct{}, len(pairs))

	var total float64

	for _, pair := range pairs {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}

		rawTicker, rawWeight, found := strings.Cut(pair, ":")
		if !found {
			return fmt.Errorf("invalid entry %q: expected TICKER:WEIGHT", pair)
		}

		ticker := strings.ToUpper(strings.TrimSpace(rawTicker))
		if ticker == "" {
			return fmt.Errorf("invalid entry %q: ticker is empty", pair)
		}

		weight, err := strconv.ParseFloat(strings.TrimSpace(rawWeight), 64)
		if err != nil {
			return fmt.Errorf("invalid entry %q: parsing weight: %w", pair, err)
		}

		if math.IsNaN(weight) || math.IsInf(weight, 0) {
			return fmt.Errorf("invalid entry %q: weight must be a finite number", pair)
		}

		if weight < 0 {
			return fmt.Errorf("invalid entry %q: weight must not be negative", pair)
		}

		if _, duplicate := seen[ticker]; duplicate {
			return fmt.Errorf("invalid entry %q: ticker %s is repeated", pair, ticker)
		}

		seen[ticker] = struct{}{}

		total += weight
		if total > maxTotalWeight {
			return fmt.Errorf("invalid entry %q: it brings the total weight to %g, above the maximum of 1", pair, total)
		}

		parsed = append(parsed, WeightedAsset{Asset: asset.Asset{Ticker: ticker}, Weight: weight})
	}

	if len(parsed) == 0 {
		return fmt.Errorf("no assets specified (expected TICKER:WEIGHT pairs)")
	}

	*list = parsed

	return nil
}

// MarshalText writes the list in the form UnmarshalText reads.
func (list WeightedAssetList) MarshalText() ([]byte, error) {
	pairs := make([]string, len(list))
	for idx, weighted := range list {
		pairs[idx] = weighted.Asset.Ticker + ":" + strconv.FormatFloat(weighted.Weight, 'f', -1, 64)
	}

	return []byte(strings.Join(pairs, ",")), nil
}

// ResolveAssets replaces each asset with the result of looking up its ticker.
// The engine calls it before Setup.
func (list WeightedAssetList) ResolveAssets(resolve func(ticker string) asset.Asset) error {
	for idx := range list {
		list[idx].Asset = resolve(list[idx].Asset.Ticker)
	}

	return nil
}

// Members returns the weights keyed by asset, as Allocation.Members expects.
func (list WeightedAssetList) Members() map[asset.Asset]float64 {
	members := make(map[asset.Asset]float64, len(list))
	for _, weighted := range list {
		members[weighted.Asset] += weighted.Weight
	}

	return members
}
