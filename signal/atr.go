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

package signal

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/universe"
)

// ATRSignal is the metric name for ATR signal output.
const ATRSignal data.Metric = "ATR"

// ATR computes the Average True Range for each asset in the universe using
// Wilder's smoothing method: the seed average covers the first period.N true
// ranges and Wilder's smoothing runs over the remaining fetched history.
// Extra warm-up bars are fetched (over-fetching calendar days to cover
// weekends and holidays) so the smoothing has data to run on. It uses High,
// Low, and Close by default; pass data.AdjClose to use split- and
// dividend-adjusted high, low, and close instead, so a split inside the window
// does not register as a huge true range. Bars with a missing high, low, or
// prior close are skipped. Returns a single-row DataFrame with ATRSignal.
func ATR(ctx context.Context, assetUniverse universe.Universe, period portfolio.Period, metrics ...data.Metric) *data.DataFrame {
	highMetric, lowMetric, closeMetric := data.MetricHigh, data.MetricLow, data.MetricClose

	if len(metrics) > 0 {
		switch metrics[0] {
		case data.MetricClose:
		case data.AdjClose:
			highMetric, lowMetric, closeMetric = data.AdjHigh, data.AdjLow, data.AdjClose
		default:
			return data.WithErr(fmt.Errorf("ATR: price metric must be MetricClose or AdjClose, got %s", metrics[0]))
		}
	}

	// Fetch two extra periods (plus the +1 bar needed for the first true
	// range) of warm-up history so Wilder's smoothing converges past its
	// SMA seed.
	df, baseBars, err := extendedWindow(ctx, assetUniverse, period, 2*period.N+1, highMetric, lowMetric, closeMetric)
	if err != nil {
		return data.WithErr(fmt.Errorf("ATR: %w", err))
	}

	numRows := df.Len()
	if numRows < 2 {
		return data.WithErr(fmt.Errorf("ATR: need at least 2 data points, got %d", numRows))
	}

	// Clamp the smoothing period when history is shorter than requested.
	atrPeriod := min(baseBars, numRows-1)
	if atrPeriod < 1 {
		return data.WithErr(fmt.Errorf("ATR: period must cover at least 1 bar, got %d", atrPeriod))
	}

	assets := df.AssetList()
	times := df.Times()
	lastTime := []time.Time{times[len(times)-1]}

	atrCols := make([][]float64, len(assets))

	for ii, aa := range assets {
		atrCols[ii] = []float64{wilderATR(df.Column(aa, highMetric), df.Column(aa, lowMetric), df.Column(aa, closeMetric), atrPeriod)}
	}

	result, err := data.NewDataFrame(lastTime, assets, []data.Metric{ATRSignal}, df.Frequency(), atrCols)
	if err != nil {
		return data.WithErr(fmt.Errorf("ATR: %w", err))
	}

	return result
}

// wilderATR is the Wilder-smoothed average true range of the series: an SMA
// seed over the first period true ranges, then Wilder's recursion over the
// rest. A bar whose high, low, or prior close is NaN (a halt or missing day)
// is skipped rather than poisoning the recursion. When fewer than period
// true ranges remain, the seed covers all of them; with none it returns NaN.
func wilderATR(highs, lows, closes []float64, period int) float64 {
	trs := make([]float64, 0, len(closes))

	for jj := 1; jj < len(closes); jj++ {
		high, low, prevClose := highs[jj], lows[jj], closes[jj-1]
		if math.IsNaN(high) || math.IsNaN(low) || math.IsNaN(prevClose) {
			continue
		}

		trs = append(trs, math.Max(high-low, math.Max(math.Abs(high-prevClose), math.Abs(low-prevClose))))
	}

	period = min(period, len(trs))
	if period < 1 {
		return math.NaN()
	}

	avgTR := 0.0
	for _, tr := range trs[:period] {
		avgTR += tr
	}

	avgTR /= float64(period)

	for _, tr := range trs[period:] {
		avgTR = (avgTR*float64(period-1) + tr) / float64(period)
	}

	return avgTR
}
