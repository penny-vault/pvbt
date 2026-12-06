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
	"math"
	"time"

	"github.com/penny-vault/pvbt/engine"
	"github.com/rs/zerolog"
)

const (
	// progressLogInterval is the longest time between progress log lines.
	progressLogInterval = time.Minute

	// progressLogStep is the completion fraction between progress log lines.
	progressLogStep = 0.05
)

// progressLogger writes occasional progress lines to the log for backtests
// whose stderr is not a terminal, where the interactive progress bar is not
// drawn. It logs when completion crosses the next step, when the interval has
// passed since the last line, and on the final step.
type progressLogger struct {
	logger   zerolog.Logger
	now      func() time.Time
	started  time.Time
	lastLog  time.Time
	nextPct  float64
	interval time.Duration
	step     float64
}

func newProgressLogger(logger zerolog.Logger, now func() time.Time) *progressLogger {
	started := now()

	return &progressLogger{
		logger:   logger,
		now:      now,
		started:  started,
		lastLog:  started,
		nextPct:  progressLogStep,
		interval: progressLogInterval,
		step:     progressLogStep,
	}
}

// Progress is an engine.ProgressCallback.
func (pl *progressLogger) Progress(ev engine.ProgressEvent) {
	pct := progressFraction(ev)
	current := pl.now()
	final := ev.TotalSteps > 0 && ev.Step >= ev.TotalSteps

	if !final && pct < pl.nextPct && current.Sub(pl.lastLog) < pl.interval {
		return
	}

	elapsed := current.Sub(pl.started)
	eta := time.Duration(computeEtaMS(elapsed, pct)) * time.Millisecond

	pl.logger.Info().
		Float64("pct", math.Round(pct*1000)/10).
		Str("date", ev.Date.Format("2006-01-02")).
		Int("step", ev.Step).
		Int("total_steps", ev.TotalSteps).
		Str("elapsed", elapsed.Round(time.Second).String()).
		Str("eta", eta.Round(time.Second).String()).
		Msg("backtest progress")

	pl.lastLog = current
	pl.nextPct = (math.Floor(pct/pl.step) + 1) * pl.step
}
