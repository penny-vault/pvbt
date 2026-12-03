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
package engine

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/tradecron"
)

// specialDays holds the one-off trading days a strategy requested during
// Setup, in addition to its regular schedule.
type specialDays struct {
	dates    []time.Time   // requested calendar dates, at midnight Eastern
	awaiting []asset.Asset // assets whose first trading day is not yet known
	closes   []time.Time   // closes at which Compute runs, set by resolve
}

// add requests a special day on the calendar date that date names in its own
// location.
func (sd *specialDays) add(date time.Time) {
	sd.dates = append(sd.dates, time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, nyc))
}

// resolve maps every requested date to the first close on or after both the
// date and start. Dates that share a close produce a single entry.
func (sd *specialDays) resolve(start time.Time) error {
	sd.closes = nil

	if len(sd.dates) == 0 {
		return nil
	}

	daily, err := tradecron.New("@close * * *", tradecron.RegularHours)
	if err != nil {
		return fmt.Errorf("engine: creating daily schedule for special days: %w", err)
	}

	for _, date := range sd.dates {
		if date.Before(start) {
			date = start
		}

		sd.closes = append(sd.closes, daily.Next(date.Add(-time.Nanosecond)))
	}

	slices.SortFunc(sd.closes, time.Time.Compare)
	sd.closes = slices.CompactFunc(sd.closes, time.Time.Equal)

	return nil
}

// nextFiring returns the first time after the given time at which Compute
// runs, whether for the regular schedule or a special day.
func (sd *specialDays) nextFiring(schedule *tradecron.TradeCron, after time.Time) time.Time {
	next := schedule.Next(after)

	for _, special := range sd.closes {
		if special.After(after) && special.Before(next) {
			return special
		}
	}

	return next
}

// setupStrategy calls the strategy's Setup, collecting the special days it
// requests into days.
func (e *Engine) setupStrategy(strategy Strategy, days *specialDays) {
	*days = specialDays{}
	e.setupDays = days

	defer func() { e.setupDays = nil }()

	strategy.Setup(e)
}

// ScheduleOnce runs the strategy's Compute once, at the close of the first
// trading day on or after date, in addition to its regular schedule. Only the
// calendar date matters; the time of day is ignored. A date before the start
// of the run fires on the first trading day of the run. Special days that
// coincide with each other or with a regular firing at the close run Compute
// once.
//
// In live mode a past date fires again on the first trading day after every
// restart, so Compute must be safe to repeat.
//
// ScheduleOnce must be called from Setup; it panics otherwise. Called from a
// child strategy's Setup, it applies to that child.
func (e *Engine) ScheduleOnce(date time.Time) {
	if e.setupDays == nil {
		panic("engine: ScheduleOnce must be called from Setup")
	}

	e.setupDays.add(date)
}

// ScheduleOnFirstTrade runs the strategy's Compute once, at the close of the
// first day the asset trades, following the same rules as ScheduleOnce. Unlike
// ScheduleOnce it also covers assets that have no price yet: in live mode the
// engine checks for a first price at every close and runs Compute when one
// appears. Closing prices are usually published after the close, so in live
// mode this is normally the asset's second trading day.
//
// ScheduleOnFirstTrade must be called from Setup; it panics otherwise.
func (e *Engine) ScheduleOnFirstTrade(target asset.Asset) {
	if e.setupDays == nil {
		panic("engine: ScheduleOnFirstTrade must be called from Setup")
	}

	e.setupDays.awaiting = append(e.setupDays.awaiting, target)
}

// FirstTradeDate returns the first day the asset has a closing price. The
// second result is false when the asset has no closing price yet. It reads the
// price history rather than asset.Listed, and may be called from Setup.
//
// Like Asset, it panics if the lookup itself fails.
func (e *Engine) FirstTradeDate(target asset.Asset) (time.Time, bool) {
	date, found, err := e.lookupFirstTrade(context.Background(), target)
	if err != nil {
		panic(err.Error())
	}

	return date, found
}

// earliestPriceDate precedes the start of any price history.
var earliestPriceDate = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)

// lookupFirstTrade finds the asset's first closing price. It queries the
// provider directly because the data cache is not available during Setup.
func (e *Engine) lookupFirstTrade(ctx context.Context, target asset.Asset) (time.Time, bool, error) {
	provider, ok := e.metricProvider[data.MetricClose]
	if !ok {
		return time.Time{}, false, fmt.Errorf("engine: first trade date of %s: no provider registered for metric %q",
			target.Ticker, data.MetricClose)
	}

	df, err := provider.Fetch(ctx, data.DataRequest{
		Assets:    []asset.Asset{target},
		Metrics:   []data.Metric{data.MetricClose},
		Start:     earliestPriceDate,
		End:       time.Now(),
		Frequency: data.Daily,
	})
	if err != nil {
		return time.Time{}, false, fmt.Errorf("engine: first trade date of %s: %w", target.Ticker, err)
	}

	if err := df.Err(); err != nil {
		return time.Time{}, false, fmt.Errorf("engine: first trade date of %s: %w", target.Ticker, err)
	}

	times := df.Times()

	for idx, price := range df.Column(target, data.MetricClose) {
		if !math.IsNaN(price) {
			return times[idx], true, nil
		}
	}

	return time.Time{}, false, nil
}

// resolveFirstTrades schedules a special day for each awaited asset that has
// started trading and reports whether there were any. Assets without a price
// remain awaited.
func (e *Engine) resolveFirstTrades(ctx context.Context, days *specialDays) (bool, error) {
	var (
		waiting []asset.Asset
		dates   []time.Time
	)

	for _, target := range days.awaiting {
		date, found, err := e.lookupFirstTrade(ctx, target)
		if err != nil {
			return false, err
		}

		if found {
			dates = append(dates, date)
		} else {
			waiting = append(waiting, target)
		}
	}

	days.awaiting = waiting

	for _, date := range dates {
		days.add(date)
	}

	return len(dates) > 0, nil
}

// resolveSpecialDays determines when the special days of the strategy and its
// children fire in a run that begins at start.
func (e *Engine) resolveSpecialDays(ctx context.Context, start time.Time) error {
	all := []*specialDays{&e.specialDays}
	for _, child := range e.children {
		all = append(all, &child.specialDays)
	}

	for _, days := range all {
		if _, err := e.resolveFirstTrades(ctx, days); err != nil {
			return err
		}

		if err := days.resolve(start); err != nil {
			return err
		}
	}

	return nil
}
