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
	"sort"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/broker"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/tradecron"
	"github.com/rs/zerolog"
)

// Backtest executes a full backtest over [start, end] using the engine's
// configured strategy and data providers. It returns the portfolio
// after running every scheduled trading date.
func (e *Engine) Backtest(ctx context.Context, start, end time.Time) (portfolio.Portfolio, error) {
	// The daily equity schedule stamps each trading day at the 16:00 ET
	// close, so date enumeration must treat end as inclusive of the end
	// date's own close. A date-only end (e.g. the --end flag) parses to
	// midnight, which would otherwise drop that day's 16:00 close and stop
	// the backtest on the prior trading day. Extend the enumeration boundary
	// to the final instant of the end date's New York trading day; the
	// caller's requested end is preserved separately for reporting.
	requestedEnd := end

	endLocal := end.In(nyc)
	end = time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(),
		23, 59, 59, int(time.Second-time.Nanosecond), nyc)

	// PHASE 1: INITIALIZATION

	// 1. Load asset registry from assetProvider.
	if e.assetProvider == nil {
		return nil, fmt.Errorf("engine: assetProvider is required for Backtest")
	}

	// 1b. Load market holidays from the first provider that supports it.
	if hp := e.findHolidayProvider(); hp != nil {
		if err := data.LoadMarketHolidays(ctx, hp); err != nil {
			return nil, fmt.Errorf("engine: %w", err)
		}
	}

	// The run begins on the first trading day on or after the requested start.
	start = tradecron.FirstTradingDay(start)

	// Tickers named before the first step resolve against the start date.
	if err := e.loadAssetRegistry(ctx, start); err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}

	// 1c. Discover child strategies before hydrating parent.
	e.childrenByName = make(map[string]*childEntry)
	if err := e.discoverChildren(e.strategy, make(map[uintptr]bool)); err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}

	// 2. Hydrate strategy fields from default tags.
	if err := hydrateFields(e, e.strategy); err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}

	// 3. Build provider routing table.
	if err := e.buildProviderRouting(); err != nil {
		return nil, fmt.Errorf("engine: building provider routing: %w", err)
	}

	// 4. Call strategy.Setup.
	e.setupStrategy(e.strategy, &e.specialDays)

	// 4b. If Setup did not set schedule/benchmark, try Describe().
	if desc, ok := e.strategy.(Descriptor); ok {
		description := desc.Describe()

		if e.schedule == nil && description.Schedule != "" {
			tc, tcErr := tradecron.New(description.Schedule, tradecron.RegularHours)
			if tcErr != nil {
				return nil, fmt.Errorf("engine: parsing schedule from Describe(): %w", tcErr)
			}

			e.schedule = tc
		}

		if e.benchmark == (asset.Asset{}) && description.Benchmark != "" {
			benchmark, err := e.resolveBenchmark(description.Benchmark)
			if err != nil {
				return nil, fmt.Errorf("engine: %w", err)
			}

			e.benchmark = benchmark
		}
	}

	// 4c. CLI benchmark override (WithBenchmarkTicker) takes priority.
	if e.benchmarkTicker != "" {
		benchmark, err := e.resolveBenchmark(e.benchmarkTicker)
		if err != nil {
			return nil, fmt.Errorf("engine: %w", err)
		}

		e.benchmark = benchmark
	}

	// 4d. Validate and wire fundamental dimension if set by Setup.
	if e.fundamentalDimension != "" {
		if !validDimensions[e.fundamentalDimension] {
			return nil, fmt.Errorf("engine: invalid fundamental dimension %q; valid values: ARQ, ARY, ART, MRQ, MRY, MRT", e.fundamentalDimension)
		}

		for _, provider := range e.providers {
			if pvProvider, ok := provider.(interface{ SetDimension(string) }); ok {
				pvProvider.SetDimension(e.fundamentalDimension)
			}
		}
	}

	// 4e. Initialize child strategies.
	for _, child := range e.children {
		if err := hydrateFields(e, child.strategy); err != nil {
			return nil, fmt.Errorf("engine: hydrating child %q: %w", child.name, err)
		}

		e.setupStrategy(child.strategy, &child.specialDays)

		// Extract schedule from Describe().
		if desc, ok := child.strategy.(Descriptor); ok {
			description := desc.Describe()
			if description.Schedule != "" {
				tc, tcErr := tradecron.New(description.Schedule, tradecron.RegularHours)
				if tcErr != nil {
					return nil, fmt.Errorf("engine: child %q schedule: %w", child.name, tcErr)
				}

				child.schedule = tc
			}
		}

		if child.schedule == nil {
			return nil, fmt.Errorf("engine: child strategy %q did not set a schedule", child.name)
		}

		// Create child portfolio with simulated broker. The broker needs
		// the child's own portfolio so housekeeping (dividends, delist
		// sells, borrow fees) is generated from the child's holdings.
		childBroker := NewSimulatedBroker()
		childBroker.SetRegulatoryFees(e.regulatoryFees)
		child.broker = childBroker
		child.account = portfolio.New(
			portfolio.WithCash(100, start),
			portfolio.WithBroker(childBroker),
		)
		childBroker.SetPortfolio(child.account)
	}

	// 5. Validate: error if schedule is nil.
	if e.schedule == nil {
		return nil, fmt.Errorf("engine: strategy %q did not set a schedule during Setup", e.strategy.Name())
	}

	// 5b. Initialize data cache early so validateWarmup can use fetchRange.
	e.cache = newDataCache(e.cacheMaxBytes)

	// Resolve special days against the requested start so warmup validation
	// covers the first Compute.
	if err := e.resolveSpecialDays(ctx, start); err != nil {
		return nil, err
	}

	// 5c. Validate warmup data availability; may adjust start in permissive mode.
	adjustedStart, warmupErr := e.validateWarmup(ctx, start, end)
	if warmupErr != nil {
		return nil, warmupErr
	}

	// Warmup validation may have moved the start past some special days.
	if !adjustedStart.Equal(start) {
		start = adjustedStart

		if err := e.resolveSpecialDays(ctx, start); err != nil {
			return nil, err
		}
	}

	// 5d. Trim end to the latest trading day for which EOD data should be
	// available given the current wall-clock time. This keeps the step loop
	// from reaching dates whose end-of-day bars the data feed has not had a
	// chance to publish, which would otherwise drive the broker's missing-
	// close path into a phantom delisting.
	end = e.adjustEndForExpectedEOD(ctx, end, time.Now())

	// reportedEnd is what we surface via metadata and progress events: the
	// end the caller requested, unless EOD-availability trimming forced an
	// earlier last fully-priced trading day.
	reportedEnd := requestedEnd
	if end.Before(requestedEnd) {
		reportedEnd = end
	}

	// 6. Create and configure account.
	acct, acctErr := e.createAccount(start)
	if acctErr != nil {
		return nil, acctErr
	}

	e.account = acct
	if e.benchmark != (asset.Asset{}) {
		acct.SetBenchmark(e.benchmark)
	}

	applyMarginConfig(e, acct)

	// 6b. Apply config-driven middleware if provided.
	if e.middlewareConfig != nil {
		if err := e.buildMiddlewareFromConfig(); err != nil {
			return nil, fmt.Errorf("engine: building middleware from config: %w", err)
		}
	}

	info := DescribeStrategy(e.strategy)
	if info.Name != "" {
		acct.SetMetadata(portfolio.MetaStrategyName, info.Name)
	}

	if info.ShortCode != "" {
		acct.SetMetadata(portfolio.MetaStrategyShortCode, info.ShortCode)
	}

	if info.Version != "" {
		acct.SetMetadata(portfolio.MetaStrategyVersion, info.Version)
	}

	if info.Description != "" {
		acct.SetMetadata(portfolio.MetaStrategyDesc, info.Description)
	}

	if info.Benchmark != "" {
		acct.SetMetadata(portfolio.MetaStrategyBenchmark, info.Benchmark)
	}

	// 7. Resolve DGS3MO as the system risk-free rate. The FRED: namespace
	// routes the lookup to the economic_indicators view in pvdb.
	dgs3mo, rfErr := e.assetProvider.LookupAsset(ctx, "FRED:DGS3MO")
	if rfErr != nil {
		zerolog.Ctx(ctx).Warn().Msg("risk-free rate data (FRED:DGS3MO) not available, using 0%")
	} else {
		e.riskFreeResolved = true
		e.riskFreeAssetDGS = dgs3mo
	}

	// Pre-fetch the raw risk-free yield series extending before the backtest
	// start so strategies with lookback windows have risk-free data available.
	if e.riskFreeResolved {
		rfStart := start.AddDate(-2, 0, 0)

		rfDF, rfFetchErr := e.fetchRange(ctx, []asset.Asset{e.riskFreeAssetDGS}, []data.Metric{data.MetricClose}, rfStart, end)
		if rfFetchErr == nil && rfDF.Len() > 0 {
			rfCol := rfDF.Column(e.riskFreeAssetDGS, data.MetricClose)
			e.riskFreeTimes = make([]time.Time, rfDF.Len())
			copy(e.riskFreeTimes, rfDF.Times())
			e.riskFreeValues = make([]float64, rfDF.Len())
			copy(e.riskFreeValues, rfCol)
			e.riskFreeIndex = make(map[time.Time]int, rfDF.Len())

			for idx, t := range e.riskFreeTimes {
				e.riskFreeIndex[time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)] = idx
			}
		}
	}

	e.riskFreeCumulative = 0

	// 8. Store start/end on engine.
	e.start = start
	e.end = reportedEnd
	e.measurementsEvaluated = 0

	// Wire portfolio to simulated broker for margin checks.
	if sb, ok := e.broker.(*SimulatedBroker); ok {
		sb.SetPortfolio(acct)
		sb.SetBorrowRate(acct.BorrowRate())
		sb.SetMaxLeverage(acct.MaxLeverage())
	}

	// Connect the broker (no-op for SimulatedBroker, authenticates for live brokers).
	if err := e.broker.Connect(ctx); err != nil {
		return nil, fmt.Errorf("engine: broker connect: %w", err)
	}

	// PHASE 2: DATE ENUMERATION

	// 9. Create a daily schedule for equity recording on every trading day.
	dailySchedule, dailyErr := tradecron.New("@close * * *", tradecron.RegularHours)
	if dailyErr != nil {
		return nil, fmt.Errorf("engine: creating daily equity schedule: %w", dailyErr)
	}

	// Collect parent strategy firing timestamps grouped by calendar date.
	// A schedule with hour/minute components (e.g. "0 10,14 * * MON-FRI")
	// emits multiple firings per date; the loop below invokes Compute
	// once per firing, advancing engine.currentTime to each timestamp.
	parentFiringsByDate := make(map[string][]time.Time)
	cur := e.specialDays.nextFiring(e.schedule, start.Add(-time.Nanosecond))

	for !cur.After(end) {
		key := cur.Format("2006-01-02")
		parentFiringsByDate[key] = append(parentFiringsByDate[key], cur)
		cur = e.specialDays.nextFiring(e.schedule, cur.Add(time.Nanosecond))
	}

	// Metrics are computed only on dates the regular schedule fires.
	regularDates := make(map[string]bool)

	cur = e.schedule.Next(start.Add(-time.Nanosecond))
	for !cur.After(end) {
		regularDates[cur.Format("2006-01-02")] = true
		cur = e.schedule.Next(cur.Add(time.Nanosecond))
	}

	// Collect child strategy firing timestamps grouped by calendar date.
	childFiringsByDate := make(map[string]map[string][]time.Time)

	for _, child := range e.children {
		if child.schedule == nil {
			continue
		}

		firings := make(map[string][]time.Time)

		childCur := child.specialDays.nextFiring(child.schedule, start.Add(-time.Nanosecond))
		for !childCur.After(end) {
			key := childCur.Format("2006-01-02")
			firings[key] = append(firings[key], childCur)
			childCur = child.specialDays.nextFiring(child.schedule, childCur.Add(time.Nanosecond))
		}

		childFiringsByDate[child.name] = firings
	}

	// Walk all trading days via the daily schedule. Each step carries
	// the trading date plus, if any, the parent and child firing
	// timestamps that occur on that date.
	type backtestStep struct {
		date          time.Time
		parentFirings []time.Time
		regular       bool                   // the regular schedule fires on this date
		childFirings  map[string][]time.Time // child name -> firings within this date
	}

	var steps []backtestStep

	cur = dailySchedule.Next(start.Add(-time.Nanosecond))
	for !cur.After(end) {
		calKey := cur.Format("2006-01-02")

		var childFires map[string][]time.Time

		for _, child := range e.children {
			if firings := childFiringsByDate[child.name][calKey]; len(firings) > 0 {
				if childFires == nil {
					childFires = make(map[string][]time.Time)
				}

				childFires[child.name] = firings
			}
		}

		steps = append(steps, backtestStep{
			date:          cur,
			parentFirings: parentFiringsByDate[calKey],
			regular:       regularDates[calKey],
			childFirings:  childFires,
		})
		cur = dailySchedule.Next(cur.Add(time.Nanosecond))
	}

	// PHASE 3: STEP LOOP

	for stepIdx, step := range steps {
		// 10. Check context cancellation.
		if err := ctx.Err(); err != nil {
			return acct, err
		}

		date := step.date
		hasParentFiring := len(step.parentFirings) > 0

		// 11. Set current date. currentTime resets to currentDate at the
		// start of each step; intra-day Compute calls bump it to the
		// firing timestamp.
		e.currentDate = date
		e.currentTime = date

		// 12. Build step context with zerolog.
		stepLogger := zerolog.Ctx(ctx).With().
			Str("strategy", e.strategy.Name()).
			Time("date", date).
			Int("step", stepIdx+1).
			Int("total", len(steps)).
			Bool("strategy_day", hasParentFiring).
			Int("parent_firings", len(step.parentFirings)).
			Logger()
		stepCtx := stepLogger.WithContext(ctx)

		// Evaluate pending bracket/OCO orders against intrabar prices.
		if sb, ok := e.broker.(*SimulatedBroker); ok {
			sb.SetPriceProvider(e, date)
			sb.SetDataFetcher(e)
			sb.EvaluatePending()
		}

		// Prefetch housekeeping prices for all held assets so that
		// Transactions, setMarginPrices, and updateAccountPrices hit cache.
		if err := e.prefetchHousekeepingPrices(stepCtx, acct, date, e.benchmark); err != nil {
			return nil, fmt.Errorf("engine: prefetch housekeeping prices on %v: %w", date, err)
		}

		// 13-14b. Housekeep parent account (dividends + fill draining).
		if err := e.housekeepAccount(stepCtx, acct, e.broker, date); err != nil {
			return nil, err
		}

		// Set prices for margin computation. The housekeeping step above
		// fetched close prices so this call hits the cache. SetPrices
		// stores the price DataFrame without recording an equity point;
		// the full UpdatePrices call later handles equity recording.
		if err := e.setMarginPrices(stepCtx, acct, date); err != nil {
			return nil, err
		}

		// Check margin and handle margin calls (runs every trading day).
		if err := e.checkAndHandleMarginCall(stepCtx, acct, date); err != nil {
			return nil, fmt.Errorf("engine: margin call on %v: %w", date, err)
		}

		// Run scheduled child strategies (children before parent). Each
		// child fires once per scheduled timestamp on this date.
		for childName, childFirings := range step.childFirings {
			child := e.childrenByName[childName]

			for _, fireTime := range childFirings {
				e.currentTime = fireTime
				child.broker.SetPriceProvider(e, date)

				if err := e.markIntradayPrices(stepCtx, child.account); err != nil {
					return nil, fmt.Errorf("engine: child %q mark intraday prices on %v: %w", childName, fireTime, err)
				}

				child.broker.EvaluatePending()

				if err := child.account.CancelOpenOrders(stepCtx); err != nil {
					return nil, fmt.Errorf("engine: child %q cancel orders on %v: %w", childName, fireTime, err)
				}

				childBatch := child.account.NewBatch(fireTime)
				if err := child.strategy.Compute(stepCtx, e, child.account, childBatch); err != nil {
					return nil, fmt.Errorf("engine: child %q compute on %v: %w", childName, fireTime, err)
				}

				if err := e.prefetchBrokerPrices(stepCtx, childBatch.Orders); err != nil {
					return nil, fmt.Errorf("engine: child %q prefetch broker prices on %v: %w", childName, fireTime, err)
				}

				if err := child.account.ExecuteBatch(stepCtx, childBatch); err != nil {
					return nil, fmt.Errorf("engine: child %q execute batch on %v: %w", childName, fireTime, err)
				}

				if err := e.reconcileBatch(stepCtx, child.strategy, child.account, childBatch); err != nil {
					return nil, fmt.Errorf("engine: child %q reconcile batch on %v: %w", childName, fireTime, err)
				}
			}

			e.currentTime = date
		}

		// 15-16. Run parent strategy once per firing on strategy dates.
		if hasParentFiring {
			for _, fireTime := range step.parentFirings {
				e.currentTime = fireTime

				if sb, ok := e.broker.(*SimulatedBroker); ok {
					sb.SetPriceProvider(e, date)
				}

				if err := e.markIntradayPrices(stepCtx, acct); err != nil {
					return nil, fmt.Errorf("engine: mark intraday prices on %v: %w", fireTime, err)
				}

				if err := acct.CancelOpenOrders(stepCtx); err != nil {
					return nil, fmt.Errorf("engine: cancel open orders on %v: %w", fireTime, err)
				}

				batch := acct.NewBatch(fireTime)
				if err := e.strategy.Compute(stepCtx, e, acct, batch); err != nil {
					return nil, fmt.Errorf("engine: strategy %q compute on %v: %w",
						e.strategy.Name(), fireTime, err)
				}

				if err := e.prefetchBrokerPrices(stepCtx, batch.Orders); err != nil {
					return nil, fmt.Errorf("engine: prefetch broker prices on %v: %w", fireTime, err)
				}

				if err := acct.ExecuteBatch(stepCtx, batch); err != nil {
					return nil, fmt.Errorf("engine: execute batch on %v: %w", fireTime, err)
				}

				if err := e.reconcileBatch(stepCtx, e.strategy, acct, batch); err != nil {
					return nil, fmt.Errorf("engine: reconcile batch on %v: %w", fireTime, err)
				}
			}

			e.currentTime = date
		}

		// 17-18. Update parent account prices once per date (end-of-day
		// equity recording is independent of intra-day firing cadence).
		if err := e.updateAccountPrices(stepCtx, acct, date, e.benchmark); err != nil {
			return nil, err
		}

		// Housekeep and update prices for all child portfolios at every step.
		for _, child := range e.children {
			// The child broker needs the current date and price provider
			// even on non-firing days so dividends and delist sells are
			// generated from the child's own holdings.
			child.broker.SetPriceProvider(e, date)

			if err := e.prefetchHousekeepingPrices(stepCtx, child.account, date, asset.Asset{}); err != nil {
				return nil, fmt.Errorf("engine: child %q prefetch housekeeping on %v: %w", child.name, date, err)
			}

			if err := e.housekeepAccount(stepCtx, child.account, child.broker, date); err != nil {
				return nil, fmt.Errorf("engine: child %q housekeeping on %v: %w", child.name, date, err)
			}

			if err := e.updateAccountPrices(stepCtx, child.account, date, asset.Asset{}); err != nil {
				return nil, fmt.Errorf("engine: child %q price update on %v: %w", child.name, date, err)
			}
		}

		// 18b. Compute registered metrics only on regular strategy dates;
		// special days add no metric rows.
		if step.regular {
			if statsProvider, ok := acct.(portfolio.PortfolioStats); ok {
				e.measurementsEvaluated += computeMetrics(statsProvider, date, acct.RegisteredMetrics(), acct.AppendMetric)
			}
		}

		// 19. Evict old cache data.
		e.cache.evictBefore(date)

		// 20. Notify any registered progress observer that this step is done.
		if e.progressCallback != nil {
			e.progressCallback(ProgressEvent{
				Step:                  stepIdx + 1,
				TotalSteps:            len(steps),
				Date:                  date,
				Start:                 e.start,
				End:                   e.end,
				MeasurementsEvaluated: e.measurementsEvaluated,
			})
		}
	}

	// PHASE 4: PREDICTION AND RETURN

	// Run the strategy against the next scheduled trade date so the saved
	// results include the upcoming bucket's trades and holdings. Skipped
	// when the window contained no trading days, since there is then no
	// current date to predict from.
	if len(steps) > 0 {
		if err := e.recordPrediction(ctx, acct); err != nil {
			return nil, fmt.Errorf("engine: predicting next trade date: %w", err)
		}
	}

	acct.SetMetadata(portfolio.MetaRunMode, "backtest")
	acct.SetMetadata(portfolio.MetaRunStart, start.Format(time.RFC3339))
	acct.SetMetadata(portfolio.MetaRunEnd, reportedEnd.Format(time.RFC3339))

	return acct, nil
}

// recordPrediction runs PredictedPortfolio for the next regular or special trade date
// and stores the resulting trades and holdings on acct so they are persisted
// with the rest of the portfolio state.
func (e *Engine) recordPrediction(ctx context.Context, acct portfolio.PortfolioManager) error {
	predictedDate := e.specialDays.nextFiring(e.schedule, e.currentDate)
	baseTxnCount := len(acct.Transactions())
	baseAnnCount := len(acct.Annotations())

	predicted, err := e.PredictedPortfolio(ctx)
	if err != nil {
		return err
	}

	// The prediction clone shares the account's transaction history, so
	// everything past the pre-prediction count is a predicted trade.
	allTxns := predicted.Transactions()
	predictedTxns := make([]portfolio.Transaction, len(allTxns)-baseTxnCount)
	copy(predictedTxns, allTxns[baseTxnCount:])

	// The same holds for annotations: entries past the pre-prediction
	// count were recorded by the strategy during the prediction run.
	allAnns := predicted.Annotations()
	predictedAnns := make([]portfolio.Annotation, len(allAnns)-baseAnnCount)
	copy(predictedAnns, allAnns[baseAnnCount:])

	holdings := predicted.Holdings()

	predictedHoldings := make([]portfolio.PredictedHolding, 0, len(holdings))
	for ast, qty := range holdings {
		predictedHoldings = append(predictedHoldings, portfolio.PredictedHolding{
			Asset:       ast,
			Quantity:    qty,
			MarketValue: predicted.PositionValue(ast),
		})
	}

	sort.Slice(predictedHoldings, func(ii, jj int) bool {
		if predictedHoldings[ii].Asset.Ticker != predictedHoldings[jj].Asset.Ticker {
			return predictedHoldings[ii].Asset.Ticker < predictedHoldings[jj].Asset.Ticker
		}

		return predictedHoldings[ii].Asset.CompositeFigi < predictedHoldings[jj].Asset.CompositeFigi
	})

	acct.SetPrediction(&portfolio.Prediction{
		Date:         predictedDate,
		Transactions: predictedTxns,
		Holdings:     predictedHoldings,
		Annotations:  predictedAnns,
		Targets:      predictedTargets(acct, predicted),
	})

	return nil
}

// targetWeightsProvider is implemented by portfolios that track the
// strategy's target book, such as *portfolio.Account.
type targetWeightsProvider interface {
	TargetWeights() (map[asset.Asset]float64, int)
}

// predictedTargets returns the target book the prediction run set, or nil
// when the run set no targets. The prediction clone shares the account's
// batch history, so the run set targets only if its latest target book
// comes from a batch newer than the account's.
func predictedTargets(acct portfolio.PortfolioManager, predicted portfolio.Portfolio) map[asset.Asset]float64 {
	predictedProvider, ok := predicted.(targetWeightsProvider)
	if !ok {
		return nil
	}

	baseBatchID := 0
	if baseProvider, ok := acct.(targetWeightsProvider); ok {
		_, baseBatchID = baseProvider.TargetWeights()
	}

	targets, batchID := predictedProvider.TargetWeights()
	if batchID <= baseBatchID {
		return nil
	}

	return targets
}

// housekeepAccount records dividends for held assets and drains broker fills
// for the given account on date. Transactions are fetched from brk, which
// must be the broker attached to acct: syncing another account's broker
// would credit this account with dividends sized by that account's holdings.
// Price prefetching, including the benchmark, is handled separately by
// prefetchHousekeepingPrices.
func (eng *Engine) housekeepAccount(ctx context.Context, acct portfolio.PortfolioManager, brk broker.Broker, date time.Time) error {
	// Drain fills from previous step (before syncing transactions).
	if acct.HasBroker() {
		if drainErr := acct.DrainFills(ctx); drainErr != nil {
			return fmt.Errorf("engine: drain fills on %v: %w", date, drainErr)
		}
	}

	// Sync broker-reported transactions (dividends, splits, borrow fees).
	brokerTxns, txnErr := brk.Transactions(ctx, date.Add(-24*time.Hour))
	if txnErr != nil {
		return fmt.Errorf("engine: broker transactions on %v: %w", date, txnErr)
	}

	if syncErr := acct.SyncTransactions(brokerTxns); syncErr != nil {
		return fmt.Errorf("engine: sync transactions on %v: %w", date, syncErr)
	}

	return nil
}

// updateAccountPrices fetches current prices and updates equity for the given
// account on date. benchmark controls whether the benchmark asset is included
// in the price fetch; pass asset.Asset{} for child accounts. The risk-free
// rate logic (DGS3MO yield to cumulative conversion) only runs when benchmark
// is non-zero, matching the behavior of the parent account.
func (eng *Engine) updateAccountPrices(ctx context.Context, acct portfolio.PortfolioManager, date time.Time, benchmark asset.Asset) error {
	priceMetrics := []data.Metric{data.MetricClose, data.AdjClose, data.MetricHigh, data.MetricLow}

	holdings := acct.Holdings()

	priceAssets := make([]asset.Asset, 0, len(holdings))
	for ast := range holdings {
		priceAssets = append(priceAssets, ast)
	}

	if benchmark != (asset.Asset{}) {
		priceAssets = append(priceAssets, benchmark)
	}

	// Convert DGS3MO yield to cumulative risk-free value (parent account only).
	if benchmark != (asset.Asset{}) && eng.riskFreeResolved {
		rfDF, rfFetchErr := eng.FetchAt(ctx, []asset.Asset{eng.riskFreeAssetDGS}, date, []data.Metric{data.MetricClose})
		if rfFetchErr == nil {
			yield := rfDF.Value(eng.riskFreeAssetDGS, data.MetricClose)
			if !math.IsNaN(yield) && yield > 0 {
				eng.riskFreeCumulative = portfolio.YieldToCumulative(yield, eng.riskFreeCumulative)
			} else if eng.riskFreeCumulative == 0 {
				eng.riskFreeCumulative = 100.0
			}
		}
	}

	acct.SetRiskFreeValue(eng.riskFreeCumulative)

	if len(priceAssets) > 0 {
		priceDF, fetchErr := eng.FetchAt(ctx, priceAssets, date, priceMetrics)
		if fetchErr != nil {
			return fmt.Errorf("engine: price fetch on %v: %w", date, fetchErr)
		}

		acct.UpdatePrices(priceDF)
		acct.UpdateExcursions(priceDF)
	} else {
		// No assets to price -- record cash-only portfolio value.
		cashDF, cashErr := data.NewDataFrame([]time.Time{date}, nil, nil, data.Daily, nil)
		if cashErr != nil {
			return fmt.Errorf("engine: cash-only DataFrame on %v: %w", date, cashErr)
		}

		acct.UpdatePrices(cashDF)
		acct.UpdateExcursions(cashDF)
	}

	return nil
}
