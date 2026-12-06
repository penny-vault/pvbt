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
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/penny-vault/pvbt/broker"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/engine"
	"github.com/spf13/cobra"
)

// Trading-cost model names accepted on the command line.
const (
	feeModelFixed = "fixed"
	feeModelNone  = "none"

	fillModelClose = "close"
	fillModelVWAP  = "vwap"

	impactNone     = "none"
	impactLargeCap = "large-cap"
	impactSmallCap = "small-cap"
	impactMicroCap = "micro-cap"
)

// registerCostFlags adds the fee and fill-model flags to a backtest
// command. Live trading pays whatever the real broker charges, so these
// apply only to the simulated broker.
func registerCostFlags(cmd *cobra.Command) {
	cmd.Flags().String("fee-model", feeModelFixed,
		"Regulatory fees on sales: 'fixed' (SEC and FINRA TAF rates in effect today, from the database) or 'none'")
	cmd.Flags().String("fill-model", fillModelClose,
		"Base fill price: 'close' or 'vwap'")
	cmd.Flags().String("slippage", "",
		"Slippage against the trade on every fill: a percent of price such as '0.05%', or dollars per share such as '0.01'. Empty for none.")
	cmd.Flags().Int("spread-bps", 0,
		"Half-spread in basis points paid on every fill when the data has no bid and ask. 0 for none.")
	cmd.Flags().String("market-impact", impactNone,
		"Market impact preset: 'none', 'large-cap', 'small-cap' or 'micro-cap'")
}

// resolveCostOptions reads the fee and fill-model flags and returns the
// engine options for them. The fixed fee model reads the rates in effect
// today from provider and fails if it has none.
func resolveCostOptions(ctx context.Context, cmd *cobra.Command, provider data.RegulatoryFeeProvider) ([]engine.Option, error) {
	var opts []engine.Option

	feeOpt, err := resolveFeeModel(ctx, cmd, provider)
	if err != nil {
		return nil, err
	}

	if feeOpt != nil {
		opts = append(opts, feeOpt)
	}

	fillOpt, err := resolveFillModel(cmd)
	if err != nil {
		return nil, err
	}

	if fillOpt != nil {
		opts = append(opts, fillOpt)
	}

	return opts, nil
}

func resolveFeeModel(ctx context.Context, cmd *cobra.Command, provider data.RegulatoryFeeProvider) (engine.Option, error) {
	model, err := cmd.Flags().GetString("fee-model")
	if err != nil {
		return nil, err
	}

	switch strings.ToLower(strings.TrimSpace(model)) {
	case feeModelNone:
		return nil, nil
	case feeModelFixed:
		rates, err := provider.FetchRegulatoryFeeRates(ctx, time.Now())
		if err != nil {
			return nil, fmt.Errorf("--fee-model fixed: %w", err)
		}

		return engine.WithRegulatoryFees(broker.RegulatoryFees{
			SECPerMillion:  rates.SECPerMillion,
			TAFPerShare:    rates.TAFPerShare,
			TAFMaxPerTrade: rates.TAFMaxPerTrade,
		}), nil
	default:
		return nil, fmt.Errorf("unknown --fee-model %q (expected %q or %q)", model, feeModelFixed, feeModelNone)
	}
}

// resolveFillModel returns nil when every fill-model flag is at its
// default, so the engine keeps its own close-price pipeline.
func resolveFillModel(cmd *cobra.Command) (engine.Option, error) {
	baseName, err := cmd.Flags().GetString("fill-model")
	if err != nil {
		return nil, err
	}

	baseName = strings.ToLower(strings.TrimSpace(baseName))

	var base broker.BaseModel

	switch baseName {
	case fillModelClose:
		base = broker.FillAtClose()
	case fillModelVWAP:
		base = broker.VWAP()
	default:
		return nil, fmt.Errorf("unknown --fill-model %q (expected %q or %q)", baseName, fillModelClose, fillModelVWAP)
	}

	var adjusters []broker.Adjuster

	slippage, err := cmd.Flags().GetString("slippage")
	if err != nil {
		return nil, err
	}

	if slippageOpt, err := parseSlippage(slippage); err != nil {
		return nil, err
	} else if slippageOpt != nil {
		adjusters = append(adjusters, broker.Slippage(slippageOpt))
	}

	spreadBPS, err := cmd.Flags().GetInt("spread-bps")
	if err != nil {
		return nil, err
	}

	switch {
	case spreadBPS < 0:
		return nil, fmt.Errorf("--spread-bps must not be negative, got %d", spreadBPS)
	case spreadBPS > 0:
		adjusters = append(adjusters, broker.SpreadAware(broker.SpreadBPS(spreadBPS)))
	}

	impact, err := cmd.Flags().GetString("market-impact")
	if err != nil {
		return nil, err
	}

	switch strings.ToLower(strings.TrimSpace(impact)) {
	case impactNone:
	case impactLargeCap:
		adjusters = append(adjusters, broker.MarketImpact(broker.LargeCap))
	case impactSmallCap:
		adjusters = append(adjusters, broker.MarketImpact(broker.SmallCap))
	case impactMicroCap:
		adjusters = append(adjusters, broker.MarketImpact(broker.MicroCap))
	default:
		return nil, fmt.Errorf("unknown --market-impact %q (expected %q, %q, %q or %q)",
			impact, impactNone, impactLargeCap, impactSmallCap, impactMicroCap)
	}

	if baseName == fillModelClose && len(adjusters) == 0 {
		return nil, nil
	}

	return engine.WithFillModel(base, adjusters...), nil
}

// parseSlippage reads a --slippage value: "0.05%" is a percent of price
// and "0.01" is dollars per share. Empty means no slippage.
func parseSlippage(value string) (broker.SlippageOption, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}

	if pctStr, ok := strings.CutSuffix(value, "%"); ok {
		pct, err := strconv.ParseFloat(strings.TrimSpace(pctStr), 64)
		if err != nil || pct < 0 {
			return nil, fmt.Errorf("invalid --slippage %q: expected a non-negative percent such as '0.05%%'", value)
		}

		return broker.Percent(pct / 100), nil
	}

	dollars, err := strconv.ParseFloat(value, 64)
	if err != nil || dollars < 0 {
		return nil, fmt.Errorf("invalid --slippage %q: expected a percent such as '0.05%%' or dollars per share such as '0.01'", value)
	}

	return broker.Fixed(dollars), nil
}
