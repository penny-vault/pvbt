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
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/penny-vault/pvbt/asset"
	"github.com/penny-vault/pvbt/broker"
	"github.com/penny-vault/pvbt/data"
	"github.com/penny-vault/pvbt/portfolio"
	"github.com/penny-vault/pvbt/tradecron"
	"github.com/penny-vault/pvbt/universe"

	"github.com/rs/zerolog"
)

// Engine orchestrates data access, computation scheduling, and portfolio
// management for both backtesting and live trading.
type Engine struct {
	strategy      Strategy
	providers     []data.DataProvider
	assetProvider data.AssetProvider
	schedule      *tradecron.TradeCron
	specialDays   specialDays
	setupDays     *specialDays // receives ScheduleOnce calls; nil outside Setup
	benchmark     asset.Asset

	// Risk-free rate (DGS3MO) state.
	riskFreeResolved   bool
	riskFreeAssetDGS   asset.Asset
	riskFreeCumulative float64
	riskFreeTimes      []time.Time
	riskFreeValues     []float64
	riskFreeIndex      map[time.Time]int // date -> index into riskFreeValues, built once during init

	// configuration (set via options, used during init)
	cacheMaxBytes            int64
	initialDeposit           float64
	broker                   broker.Broker
	snapshot                 portfolio.PortfolioSnapshot
	dateRangeMode            DateRangeMode
	warmup                   int
	benchmarkTicker          string
	maxLeverage              float64
	grossMaintenanceLeverage float64
	marginModel              *portfolio.RegT
	fillBaseModel            broker.BaseModel
	fillAdjusters            []broker.Adjuster
	regulatoryFees           broker.RegulatoryFees
	middlewareConfig         *MiddlewareConfig
	fundamentalDimension     string
	progressCallback         ProgressCallback

	// userParams names strategy fields the caller has explicitly set
	// (via CLI flags, presets, ApplyParams). hydrateFields skips applying
	// struct-tag defaults to these fields, so an explicit zero value
	// survives instead of being silently re-defaulted.
	userParams map[string]struct{}

	account portfolio.PortfolioManager

	// populated during initialization
	//
	// assetsByTicker holds every asset known for a ticker. Tickers are
	// reused over time, so one ticker can map to several securities;
	// lookupAsset picks one for the whole run.
	assetsByTicker map[string][]asset.Asset
	// assetsByFigi holds every asset in the registry by composite FIGI, so
	// a strategy can name a security by FIGI instead of by ticker.
	assetsByFigi map[string]asset.Asset
	// runFirstDay and runLastDay bound the dates tickers resolve against:
	// the backtest's first and last days, or from the wall clock onward
	// in live mode (runLastDay zero). runFirstDay is zero until a run
	// begins.
	runFirstDay    time.Time
	runLastDay     time.Time
	cache          *dataCache
	intradayFill   *intradayFillCache // per-firing next-minute-bar window cache; keyed by currentTime
	currentDate    time.Time
	currentTime    time.Time // intra-day firing timestamp; equals currentDate (end-of-day) outside of intra-day Compute calls
	start          time.Time
	end            time.Time
	metricProvider map[data.Metric]data.BatchProvider
	predicting     bool
	// predictedFrom is the last simulated date while predicting: the
	// latest date with real data. Zero otherwise.
	predictedFrom         time.Time
	measurementsEvaluated int

	children       []*childEntry
	childrenByName map[string]*childEntry
}

// New creates a new engine for the given strategy.
func New(strategy Strategy, opts ...Option) *Engine {
	eng := &Engine{
		strategy:       strategy,
		assetsByTicker: make(map[string][]asset.Asset),
		assetsByFigi:   make(map[string]asset.Asset),
	}
	// Lets callers invoke a strategy's Setup directly, outside a run.
	eng.setupDays = &eng.specialDays

	for _, opt := range opts {
		opt(eng)
	}

	return eng
}

// MarkUserParams records strategy field names (kebab-case) that the
// caller has explicitly set. hydrateFields uses this set to skip
// applying struct-tag defaults to those fields, so an explicit zero
// override survives. Names not matching any strategy field are stored
// without effect.
func (e *Engine) MarkUserParams(names ...string) {
	if len(names) == 0 {
		return
	}

	if e.userParams == nil {
		e.userParams = make(map[string]struct{}, len(names))
	}

	for _, name := range names {
		e.userParams[name] = struct{}{}
	}
}

// IsUserParam reports whether the named field has been marked as
// explicitly set by the caller. A nil receiver is treated as "no
// fields marked", which keeps hydrateFields safe to call without
// an engine in white-box tests.
func (e *Engine) IsUserParam(name string) bool {
	if e == nil {
		return false
	}

	_, ok := e.userParams[name]

	return ok
}

// createAccount builds a portfolio.Account from the engine's configuration.
// If a snapshot is set, the account is restored from it; otherwise a fresh
// account is created with the initial deposit.
// createAccount builds a portfolio.Account from the engine's configuration.
// If a snapshot is set, the account is restored from it; otherwise a fresh
// account is created with the initial deposit. If no broker was provided
// via WithBroker, a SimulatedBroker is created and stored on e.broker.
// Returns an error if the resulting account would have no funding (no
// pre-built account, no snapshot, and a non-positive initial deposit).
func (e *Engine) createAccount(start time.Time) (portfolio.PortfolioManager, error) {
	if e.broker == nil {
		sb := NewSimulatedBroker()
		if e.fillBaseModel != nil {
			sb.SetFillPipeline(broker.NewPipeline(e.fillBaseModel, e.fillAdjusters))
		}

		sb.SetRegulatoryFees(e.regulatoryFees)

		e.broker = sb
	}

	// Use pre-configured account if provided.
	if e.account != nil {
		if e.initialDeposit != 0 || e.snapshot != nil {
			zerolog.Ctx(context.Background()).Warn().Msg("WithAccount set: ignoring WithInitialDeposit and WithPortfolioSnapshot")
		}

		if !e.account.HasBroker() {
			e.account.SetBroker(e.broker)
		}

		return e.account, nil
	}

	var opts []portfolio.Option
	if e.snapshot != nil {
		opts = append(opts, portfolio.WithPortfolioSnapshot(e.snapshot))
	} else {
		if e.initialDeposit <= 0 {
			return nil, fmt.Errorf("engine: initial deposit must be positive when no account or snapshot is provided; pass engine.WithInitialDeposit(amount) or engine.WithAccount(acct)")
		}

		opts = append(opts, portfolio.WithCash(e.initialDeposit, start))
	}

	opts = append(opts, portfolio.WithBroker(e.broker))

	return portfolio.New(opts...), nil
}

// validDimensions lists the accepted fundamental dimension codes.
var validDimensions = map[string]bool{
	"ARQ": true, "ARY": true, "ART": true,
	"MRQ": true, "MRY": true, "MRT": true,
}

// SetFundamentalDimension configures the fundamental data dimension used
// by this engine. Valid values: "ARQ", "ARY", "ART", "MRQ", "MRY", "MRT".
// Call this from Strategy.Setup. If not called, defaults to "ARQ".
func (e *Engine) SetFundamentalDimension(dim string) {
	e.fundamentalDimension = dim
}

// SetBenchmark sets the benchmark asset for performance comparison.
// Typically called by the runner (CLI) rather than the strategy itself.
// Strategies should suggest a benchmark via Describe() instead.
func (e *Engine) SetBenchmark(a asset.Asset) {
	e.benchmark = a
}

// Asset looks up a security in the pre-loaded registry. The reference is a
// ticker, a composite FIGI, or both as TICKER@FIGI. Panics if the reference
// cannot be resolved.
//
// A reference names one security for the whole run. A FIGI, alone or after
// a ticker, names that security exactly. A bare ticker names the last
// security to hold it during the run, so strategies should give the FIGI
// when a ticker has belonged to more than one security. Before the security
// lists, and after it delists, it has no data and cannot be traded.
func (e *Engine) Asset(ref string) asset.Asset {
	resolved, err := e.lookupAsset(ref)
	if err != nil {
		panic(fmt.Sprintf("engine: %v", err))
	}

	return resolved
}

// lookupAsset is Asset for references supplied by the user, where an
// unknown reference is an error rather than a panic. It resolves against
// every day of the run.
func (e *Engine) lookupAsset(ref string) (asset.Asset, error) {
	if e.runFirstDay.IsZero() {
		return asset.Asset{}, fmt.Errorf("cannot resolve asset %q before the run dates are known", ref)
	}

	return e.resolveAssetDuring(ref, e.runFirstDay, e.runLastDay)
}

// resolveAssetDuring resolves ref against the days from first to last,
// inclusive. A zero first or last leaves that side unbounded.
func (e *Engine) resolveAssetDuring(ref string, first, last time.Time) (asset.Asset, error) {
	span := newDaySpan(first, last)

	if ticker, figi, explicit := strings.Cut(ref, "@"); explicit {
		return e.resolveTickerFigi(ref, ticker, figi, span)
	}

	if security, ok := e.assetsByFigi[ref]; ok {
		if !span.holds(security) {
			return asset.Asset{}, fmt.Errorf("security %s (%s) was not listed during %s",
				ref, describeCandidates([]asset.Asset{security}), span.label)
		}

		return security, nil
	}

	candidates, err := e.tickerCandidates(ref)
	if err != nil {
		return asset.Asset{}, err
	}

	return resolveTickerDuring(ref, candidates, span)
}

// resolveTickerFigi resolves a TICKER@FIGI reference: the security with that
// FIGI among those that used the ticker, which must be listed during span.
func (e *Engine) resolveTickerFigi(ref, ticker, figi string, span daySpan) (asset.Asset, error) {
	if ticker == "" || figi == "" {
		return asset.Asset{}, fmt.Errorf("asset %q must have the form TICKER@FIGI", ref)
	}

	candidates, err := e.tickerCandidates(ticker)
	if err != nil {
		return asset.Asset{}, err
	}

	for _, candidate := range candidates {
		if candidate.CompositeFigi != figi {
			continue
		}

		// The ticker belonged to the FIGI; use the FIGI's whole record, not
		// just the period it held this ticker.
		if merged, ok := e.assetsByFigi[figi]; ok {
			candidate = merged
		}

		if !span.holds(candidate) {
			return asset.Asset{}, fmt.Errorf("security %s (%s) was not listed during %s",
				ref, describeCandidates([]asset.Asset{candidate}), span.label)
		}

		return candidate, nil
	}

	return asset.Asset{}, fmt.Errorf("ticker %q never belonged to FIGI %s (known securities: %s)",
		ticker, figi, describeCandidates(candidates))
}

// tickerCandidates returns every security known to have used ticker. Tickers
// missing from the bulk-loaded registry (such as FRED series) fall back to
// the asset provider's LookupAsset.
func (e *Engine) tickerCandidates(ticker string) ([]asset.Asset, error) {
	if candidates, ok := e.assetsByTicker[ticker]; ok {
		return candidates, nil
	}

	if e.assetProvider == nil {
		return nil, fmt.Errorf("unknown asset ticker %q", ticker)
	}

	resolved, err := e.assetProvider.LookupAsset(context.Background(), ticker)
	if err != nil {
		return nil, fmt.Errorf("unknown asset ticker %q: %w", ticker, err)
	}

	candidates := []asset.Asset{resolved}
	e.assetsByTicker[ticker] = candidates

	return candidates, nil
}

// resolveParamAsset resolves an asset named by a strategy parameter. Before a
// run begins (ApplyParams is called ahead of Backtest) the run dates are not
// yet known, so it checks that the ticker exists and returns an asset
// carrying only the reference; hydration at the start of the run resolves it
// against the run dates. A bare composite FIGI cannot be checked until the
// registry loads, so it is checked then.
func (e *Engine) resolveParamAsset(ref string) (asset.Asset, error) {
	if e.runFirstDay.IsZero() {
		ticker, _, explicit := strings.Cut(ref, "@")
		if _, err := e.tickerCandidates(ticker); err != nil && (explicit || !isCompositeFigiShaped(ref)) {
			return asset.Asset{}, err
		}

		return asset.Asset{Ticker: ref}, nil
	}

	return e.lookupAsset(ref)
}

// mergeFigiRows combines two registry rows for the same FIGI. The registry
// holds one row per ticker a security has used (FB, then META), each listed
// only while it held that ticker. The merged record takes its ticker and
// other fields from the more recently listed row, is listed from the
// earliest listing, and is delisted only if every row is, on the latest
// delisting. A zero listed date means unknown, so it counts as earliest.
func mergeFigiRows(first, second asset.Asset) asset.Asset {
	merged := first
	if second.Listed.After(first.Listed) {
		merged = second
	}

	merged.Listed = first.Listed
	if second.Listed.Before(first.Listed) {
		merged.Listed = second.Listed
	}

	switch {
	case first.Delisted.IsZero() || second.Delisted.IsZero():
		merged.Delisted = time.Time{}
	case second.Delisted.After(first.Delisted):
		merged.Delisted = second.Delisted
	default:
		merged.Delisted = first.Delisted
	}

	return merged
}

// isCompositeFigiShaped reports whether ref has the form of a composite
// FIGI: 12 upper-case letters and digits. No ticker is that long.
func isCompositeFigiShaped(ref string) bool {
	const figiLength = 12

	if len(ref) != figiLength {
		return false
	}

	for _, char := range ref {
		if (char < 'A' || char > 'Z') && (char < '0' || char > '9') {
			return false
		}
	}

	return true
}

// loadAssetRegistry bulk-loads every known asset from the asset provider,
// grouped by ticker and by FIGI, and sets the run days references resolve
// against. A zero last day means the run has no end (live trading).
func (e *Engine) loadAssetRegistry(ctx context.Context, first, last time.Time) error {
	allAssets, err := e.assetProvider.Assets(ctx)
	if err != nil {
		return fmt.Errorf("loading asset registry: %w", err)
	}

	byTicker := make(map[string][]asset.Asset)
	byFigi := make(map[string]asset.Asset, len(allAssets))

	for _, item := range allAssets {
		byTicker[item.Ticker] = append(byTicker[item.Ticker], item)

		if item.CompositeFigi == "" {
			continue
		}

		if existing, ok := byFigi[item.CompositeFigi]; ok {
			byFigi[item.CompositeFigi] = mergeFigiRows(existing, item)
		} else {
			byFigi[item.CompositeFigi] = item
		}
	}

	e.assetsByTicker = byTicker
	e.assetsByFigi = byFigi
	e.runFirstDay = first
	e.runLastDay = last

	return nil
}

// resolveBenchmark resolves the benchmark ticker the same way as any other
// ticker the strategy names.
func (e *Engine) resolveBenchmark(ticker string) (asset.Asset, error) {
	resolved, err := e.lookupAsset(ticker)
	if err != nil {
		return asset.Asset{}, fmt.Errorf("resolving benchmark: %w", err)
	}

	return resolved, nil
}

// resolveTickerDuring picks the last candidate to hold ticker during span:
// of the candidates listed on any day of span, the one still listed latest.
// It is an error if none was listed during span, or if more than one was
// still listed on that latest day.
func resolveTickerDuring(ticker string, candidates []asset.Asset, span daySpan) (asset.Asset, error) {
	var latest []asset.Asset

	latestDay := math.MinInt

	for _, candidate := range candidates {
		if !span.holds(candidate) {
			continue
		}

		day := span.lastHeldDay(candidate)

		switch {
		case day > latestDay:
			latest = []asset.Asset{candidate}
			latestDay = day
		case day == latestDay:
			latest = append(latest, candidate)
		}
	}

	switch len(latest) {
	case 1:
		return latest[0], nil
	case 0:
		return asset.Asset{}, fmt.Errorf("no security held ticker %q during %s (known securities: %s)",
			ticker, span.label, describeCandidates(candidates))
	default:
		return asset.Asset{}, fmt.Errorf("more than one security held ticker %q at the same time during %s: %s; name one as %s@<FIGI>",
			ticker, span.label, describeCandidates(latest), ticker)
	}
}

// daySpan is a range of calendar days, inclusive at both ends, that a
// reference resolves against. Unbounded ends are math.MinInt and
// math.MaxInt.
type daySpan struct {
	first int
	last  int
	label string
}

// newDaySpan builds the span from first to last, inclusive. A zero first or
// last leaves that side unbounded. Dates compare as calendar days, each in
// its own location: simulation dates are already in New York time.
func newDaySpan(first, last time.Time) daySpan {
	span := daySpan{first: math.MinInt, last: math.MaxInt}
	from := "the earliest data"
	through := "the present"

	if !first.IsZero() {
		span.first = calendarDay(first)
		from = first.Format(time.DateOnly)
	}

	if !last.IsZero() {
		span.last = calendarDay(last)
		through = last.Format(time.DateOnly)
	}

	span.label = from + " to " + through

	return span
}

// holds reports whether security was listed on any day of the span: listed
// on or before its last day and not delisted on or before its first day,
// matching the definition the active-assets universe uses.
func (span daySpan) holds(security asset.Asset) bool {
	if !security.Listed.IsZero() && calendarDay(security.Listed) > span.last {
		return false
	}

	if !security.Delisted.IsZero() && calendarDay(security.Delisted) <= span.first {
		return false
	}

	return true
}

// lastHeldDay returns the last day of the span on which security was listed.
// The day before a delisting is returned as the delisting day minus one,
// which may not be a real date but still sorts correctly.
func (span daySpan) lastHeldDay(security asset.Asset) int {
	if security.Delisted.IsZero() {
		return span.last
	}

	return min(calendarDay(security.Delisted)-1, span.last)
}

// calendarDay returns the year, month and day of t as a sortable integer,
// using t's own location.
func calendarDay(t time.Time) int {
	return t.Year()*10000 + int(t.Month())*100 + t.Day()
}

// describeCandidates lists each asset's composite FIGI and listing range for
// error messages.
func describeCandidates(candidates []asset.Asset) string {
	parts := make([]string, len(candidates))

	for idx, candidate := range candidates {
		listed := "unknown"
		if !candidate.Listed.IsZero() {
			listed = candidate.Listed.Format(time.DateOnly)
		}

		delisted := "present"
		if !candidate.Delisted.IsZero() {
			delisted = candidate.Delisted.Format(time.DateOnly)
		}

		parts[idx] = fmt.Sprintf("%s listed %s to %s", candidate.CompositeFigi, listed, delisted)
	}

	return strings.Join(parts, "; ")
}

// findHolidayProvider returns the first registered provider that implements
// HolidayProvider, or nil if none do.
func (e *Engine) findHolidayProvider() data.HolidayProvider {
	for _, provider := range e.providers {
		if hp, ok := provider.(data.HolidayProvider); ok {
			return hp
		}
	}

	if hp, ok := e.assetProvider.(data.HolidayProvider); ok {
		return hp
	}

	return nil
}

// Universe creates a static universe wired to this engine for data fetching.
func (e *Engine) Universe(assets ...asset.Asset) universe.Universe {
	return universe.NewStaticWithSource(assets, e)
}

// RatedUniverse creates a universe whose membership is determined by analyst
// ratings. The engine finds a RatingProvider from its registered providers,
// creates the universe, and wires it with the engine's data source.
func (e *Engine) RatedUniverse(analyst string, filter data.RatingFilter) universe.Universe {
	for _, p := range e.providers {
		if rp, ok := p.(data.RatingProvider); ok {
			u := universe.NewRated(rp, analyst, filter)
			u.SetDataSource(e)

			return u
		}
	}

	panic(fmt.Sprintf("engine: no provider implements RatingProvider (needed for analyst %q)", analyst))
}

// ActiveUniverse creates a universe whose membership is every asset active
// (listed and not yet delisted) on the simulation date. Unlike IndexUniverse,
// it applies no index or curation filter, so it spans the full set of live
// instruments and re-resolves as assets list and delist over the backtest. The
// engine finds an ActiveAssetProvider from its registered providers, creates
// the universe, and wires it with the engine's data source.
func (e *Engine) ActiveUniverse() universe.Universe {
	for _, p := range e.providers {
		if ap, ok := p.(data.ActiveAssetProvider); ok {
			u := universe.NewActive(ap)
			u.SetDataSource(e)

			return u
		}
	}

	if ap, ok := e.assetProvider.(data.ActiveAssetProvider); ok {
		u := universe.NewActive(ap)
		u.SetDataSource(e)

		return u
	}

	panic("engine: no provider implements ActiveAssetProvider (needed for the active-assets universe)")
}

// IndexUniverse creates a universe whose membership is determined by index
// composition (e.g. S&P 500, Nasdaq 100). The engine finds an IndexProvider
// from its registered providers, creates the universe, and wires it with the
// engine's data source.
func (e *Engine) IndexUniverse(indexName string) universe.Universe {
	for _, p := range e.providers {
		if ip, ok := p.(data.IndexProvider); ok {
			u := universe.NewIndex(ip, indexName)
			u.SetDataSource(e)

			return u
		}
	}

	panic(fmt.Sprintf("engine: no provider implements IndexProvider (needed for index %q)", indexName))
}

// SpliceUniverse creates a single-asset universe that substitutes proxy
// tickers for dates before the primary's listing. This lets backtests of
// strategies that name a recent ticker (e.g. TQQQ, listed in 2010) extend
// further into history by transparently using a proxy (e.g. QLD) for
// pre-listing bars. Each fallback covers dates strictly before its Before
// cutoff. Order routing and reporting use whichever ticker is live on the
// order date, so positions migrate naturally when the simulation crosses
// a cutoff. Each ticker resolves against the dates its segment covers, as
// Asset describes; a segment that starts after the run ends is never used
// and is not resolved. Panics if a segment cannot be resolved.
func (e *Engine) SpliceUniverse(primary string, fallbacks ...universe.SplicePeriod) universe.Universe {
	splice := universe.NewSplice(primary, fallbacks...)
	if err := splice.ResolveSegments(e.resolveSpliceSegment); err != nil {
		panic(fmt.Sprintf("engine: %v", err))
	}

	splice.SetDataSource(e)

	return splice
}

// resolveSpliceSegment resolves a splice segment's reference against the
// days the segment covers, from start (inclusive) to end (exclusive), up to
// the run's last day. The segment's earlier days are not limited to the run,
// because lookback windows reach back before the run starts.
func (e *Engine) resolveSpliceSegment(ref string, start, end time.Time) (asset.Asset, error) {
	if e.runFirstDay.IsZero() {
		return asset.Asset{}, fmt.Errorf("cannot resolve asset %q before the run dates are known", ref)
	}

	if !start.IsZero() && !e.runLastDay.IsZero() && calendarDay(start) > calendarDay(e.runLastDay) {
		return asset.Asset{Ticker: ref}, nil
	}

	last := e.runLastDay

	if !end.IsZero() {
		segmentLast := end.AddDate(0, 0, -1)
		if last.IsZero() || calendarDay(segmentLast) < calendarDay(last) {
			last = segmentLast
		}
	}

	return e.resolveAssetDuring(ref, start, last)
}

// CurrentDate returns the current simulation date (calendar date, with
// the time-of-day component set to the trading-day boundary used by the
// engine for end-of-day operations like dividend posting and equity
// recording).
func (e *Engine) CurrentDate() time.Time {
	return e.currentDate
}

// Now returns the current simulation timestamp. For daily-only strategies
// this matches CurrentDate(). For strategies firing intra-day on a cron
// schedule with hour/minute components, Now() returns the precise firing
// timestamp during a Compute call (e.g. 2026-05-13 10:00:00 ET); outside
// of an intra-day Compute it falls back to the end-of-day boundary.
func (e *Engine) Now() time.Time {
	if e.currentTime.IsZero() {
		return e.currentDate
	}

	return e.currentTime
}

// periodToTime returns base minus the given period.
func periodToTime(base time.Time, period portfolio.Period) time.Time {
	return period.Before(base)
}

// buildProviderRouting populates e.metricProvider by iterating e.providers
// and mapping each metric to the BatchProvider that serves it.
// Returns an error if a provider does not implement BatchProvider.
func (e *Engine) buildProviderRouting() error {
	e.metricProvider = make(map[data.Metric]data.BatchProvider)
	for _, provider := range e.providers {
		batchProvider, ok := provider.(data.BatchProvider)
		if !ok {
			return fmt.Errorf("engine: provider %T does not implement BatchProvider", provider)
		}

		for _, metric := range provider.Provides() {
			e.metricProvider[metric] = batchProvider
		}
	}

	return nil
}

// Fetch implements data.DataSource.
func (e *Engine) Fetch(ctx context.Context, assets []asset.Asset, lookback portfolio.Period, metrics []data.Metric) (*data.DataFrame, error) {
	log := zerolog.Ctx(ctx)

	if e.cache == nil {
		e.cache = newDataCache(e.cacheMaxBytes)
	}

	// Intraday access patterns route around the year-chunk Postgres
	// path. The lookback type (MinuteBars or DailyAtTime) carries the
	// access shape; the engine forwards to whichever provider satisfies
	// intraday metrics.
	if lookback.IsIntraday() {
		return e.fetchIntraday(ctx, assets, lookback, metrics)
	}

	rangeStart := periodToTime(e.currentDate, lookback)
	rangeEnd := e.capDailyRangeEnd(e.currentDate)

	// A prediction sees no data after the last simulated date; the
	// forward-fill below carries that date's row to the predicted date.
	if e.predictingPastData(rangeEnd) {
		rangeEnd = e.predictedFrom
		rangeStart = minTime(rangeStart, rangeEnd)
	}

	tickers := make([]string, len(assets))

	figis := make([]string, len(assets))
	for i, a := range assets {
		tickers[i] = a.Ticker
		figis[i] = a.CompositeFigi
	}

	log.Debug().
		Strs("tickers", tickers).
		Strs("figis", figis).
		Int("metrics", len(metrics)).
		Time("rangeStart", rangeStart).
		Time("rangeEnd", rangeEnd).
		Time("currentDate", e.currentDate).
		Msg("engine.Fetch")

	assembled, fetchErr := e.fetchRange(ctx, assets, metrics, rangeStart, rangeEnd)
	if fetchErr != nil {
		return nil, fetchErr
	}

	if e.predicting && assembled.Len() > 0 && assembled.End().Before(e.currentDate) {
		filled, fillErr := ForwardFillTo(assembled, e.currentDate)
		if fillErr != nil {
			return nil, fmt.Errorf("engine: forward-fill in Fetch: %w", fillErr)
		}

		assembled = filled
	}

	if e.riskFreeResolved && len(e.riskFreeTimes) > 0 && assembled.Len() > 0 {
		rfSlice := e.sliceRiskFree(assembled.Times())
		if rfSlice != nil {
			if err := assembled.SetRiskFreeRates(rfSlice); err != nil {
				return nil, fmt.Errorf("engine: set risk-free rates on assembled frame: %w", err)
			}
		}
	}

	assembled.SetSource(e)

	return assembled, nil
}

// FetchAt implements data.DataSource.
func (e *Engine) FetchAt(ctx context.Context, assets []asset.Asset, timestamp time.Time, metrics []data.Metric) (*data.DataFrame, error) {
	if !e.predicting && !e.currentDate.IsZero() && timestamp.After(e.currentDate) {
		return nil, fmt.Errorf("FetchAt: requested future date %s (current simulation date is %s)",
			timestamp.Format("2006-01-02"), e.currentDate.Format("2006-01-02"))
	}

	if e.cache == nil {
		e.cache = newDataCache(e.cacheMaxBytes)
	}

	timestamp = e.capDailyRangeEnd(timestamp)

	// A prediction sees no data after the last simulated date: fetch that
	// date's row and carry it forward to the predicted date.
	fetchDate := timestamp
	if e.predictingPastData(timestamp) {
		fetchDate = e.predictedFrom
	}

	result, err := e.fetchRange(ctx, assets, metrics, fetchDate, fetchDate)
	if err != nil {
		return nil, err
	}

	if e.predicting && result.Len() > 0 {
		if result.End().Before(timestamp) {
			filled, fillErr := ForwardFillTo(result, timestamp)
			if fillErr != nil {
				return nil, fmt.Errorf("engine: forward-fill in FetchAt: %w", fillErr)
			}

			result = filled
		}

		result = result.Last()
	}

	if e.riskFreeResolved && len(e.riskFreeTimes) > 0 && result.Len() > 0 {
		rfSlice := e.sliceRiskFree(result.Times())
		if rfSlice != nil {
			if err := result.SetRiskFreeRates(rfSlice); err != nil {
				return nil, fmt.Errorf("engine: set risk-free rates on result frame: %w", err)
			}
		}
	}

	result.SetSource(e)

	return result, nil
}

// FundamentalsByDateKeyOption configures a call to
// Engine.FetchFundamentalsByDateKey.
type FundamentalsByDateKeyOption func(*fundamentalsByDateKeyOpts)

type fundamentalsByDateKeyOpts struct {
	asOfDate    time.Time
	asOfDateSet bool
}

// WithAsOfDate caps which filings are considered available to the call.
// Only filings with event_date <= asOfDate are returned. This lets
// strategies emulate a "formation date" earlier than the current
// rebalance date -- for example, screening on prior-year fundamentals
// that were available by March 31 even when the rebalance runs in June.
//
// asOfDate must be non-zero and not later than Engine.CurrentDate();
// otherwise the fetch returns an error. When the option is not set,
// Engine.CurrentDate() is used as the cap.
func WithAsOfDate(asOfDate time.Time) FundamentalsByDateKeyOption {
	return func(opts *fundamentalsByDateKeyOpts) {
		opts.asOfDate = asOfDate
		opts.asOfDateSet = true
	}
}

// FetchFundamentalsByDateKey returns fundamental data for a specific
// reporting period. dateKey identifies the normalized quarter boundary
// (e.g. 2024-03-31 for Q1 2024). All metrics must be fundamentals;
// non-fundamental metrics produce an error. Subject to point-in-time
// correctness: only filings with event_date <= eng.CurrentDate() are
// included by default, overridable via WithAsOfDate. Assets that have
// not filed for dateKey as of that cap get NaN values.
//
// This call bypasses the engine's column cache and issues a fresh provider
// query each time. Strategies that need the result across multiple Compute
// invocations should cache it themselves.
func (e *Engine) FetchFundamentalsByDateKey(
	ctx context.Context,
	assets []asset.Asset,
	metrics []data.Metric,
	dateKey time.Time,
	options ...FundamentalsByDateKeyOption,
) (*data.DataFrame, error) {
	for _, mm := range metrics {
		if !data.IsFundamental(mm) {
			return nil, fmt.Errorf("FetchFundamentalsByDateKey: metric %q is not a fundamental metric", mm)
		}
	}

	opts := fundamentalsByDateKeyOpts{}
	for _, apply := range options {
		apply(&opts)
	}

	maxEventDate := e.currentDate

	if opts.asOfDateSet {
		if opts.asOfDate.IsZero() {
			return nil, fmt.Errorf("FetchFundamentalsByDateKey: as-of date must be non-zero")
		}

		if opts.asOfDate.After(e.currentDate) {
			return nil, fmt.Errorf("FetchFundamentalsByDateKey: as-of date %s is after CurrentDate %s (would leak future data)",
				opts.asOfDate.Format("2006-01-02"), e.currentDate.Format("2006-01-02"))
		}

		maxEventDate = opts.asOfDate
	}

	// A prediction sees no filings after the last simulated date.
	if e.predictingPastData(maxEventDate) {
		maxEventDate = e.predictedFrom
	}

	dimension := e.fundamentalDimension
	if dimension == "" {
		dimension = "ARQ"
	}

	for _, provider := range e.providers {
		if dp, ok := provider.(data.FundamentalsByDateKeyProvider); ok {
			df, err := dp.FetchFundamentalsByDateKey(ctx, assets, metrics, dateKey, dimension, maxEventDate)
			if err != nil {
				return nil, fmt.Errorf("FetchFundamentalsByDateKey: %w", err)
			}

			df.SetSource(e)

			return df, nil
		}
	}

	return nil, fmt.Errorf("FetchFundamentalsByDateKey: no provider supports FundamentalsByDateKeyProvider")
}

// sliceRiskFree returns the cumulative risk-free values for the given
// timestamps. Returns nil if no risk-free series is available or if
// timestamps fall outside the precomputed range. Uses the pre-built
// riskFreeIndex for O(1) lookups with binary-search forward-fill fallback.
func (e *Engine) sliceRiskFree(timestamps []time.Time) []float64 {
	if len(e.riskFreeTimes) == 0 || len(timestamps) == 0 {
		return nil
	}

	result := make([]float64, len(timestamps))

	for tsIdx, t := range timestamps {
		key := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
		if idx, ok := e.riskFreeIndex[key]; ok {
			result[tsIdx] = e.riskFreeValues[idx]
		} else {
			// Forward-fill: binary search for the most recent prior date.
			searchKey := key
			bestIdx := sort.Search(len(e.riskFreeTimes), func(j int) bool {
				rfDate := e.riskFreeTimes[j]
				return rfDate.After(searchKey)
			}) - 1

			if bestIdx >= 0 {
				result[tsIdx] = e.riskFreeValues[bestIdx]
			} else {
				result[tsIdx] = math.NaN()
			}
		}
	}

	return result
}

// fetchRange is the shared implementation for Fetch and FetchAt.
// It checks the per-column cache, bulk-fetches misses grouped by
// calendar-year chunk, and assembles the result.
func (e *Engine) fetchRange(ctx context.Context, assets []asset.Asset, metrics []data.Metric, rangeStart, rangeEnd time.Time) (*data.DataFrame, error) {
	log := zerolog.Ctx(ctx)

	years := chunkYears(rangeStart, rangeEnd)

	// Identify cache misses grouped by chunk year.
	type chunkMiss struct {
		assets  map[string]asset.Asset // figi -> asset
		metrics map[data.Metric]bool
	}

	misses := make(map[int64]*chunkMiss)

	for _, year := range years {
		for _, assetItem := range assets {
			for _, metric := range metrics {
				key := colCacheKey{figi: assetItem.CompositeFigi, metric: metric, chunkStart: year}
				if _, ok := e.cache.get(key); !ok {
					cacheMiss, exists := misses[year]
					if !exists {
						cacheMiss = &chunkMiss{
							assets:  make(map[string]asset.Asset),
							metrics: make(map[data.Metric]bool),
						}
						misses[year] = cacheMiss
					}

					cacheMiss.assets[assetItem.CompositeFigi] = assetItem
					cacheMiss.metrics[metric] = true
				}
			}
		}
	}

	// Fetch misses: one bulk call per provider per chunk year. Each provider
	// is fetched independently so that providers with different time axes
	// (e.g. sparse fundamental filing dates vs. dense daily close prices)
	// do not need to share a common timestamp grid at fetch time. The slab
	// assembly below builds the union time axis from cached column entries.
	for year, cacheMiss := range misses {
		missAssets := make([]asset.Asset, 0, len(cacheMiss.assets))
		for _, assetItem := range cacheMiss.assets {
			missAssets = append(missAssets, assetItem)
		}

		missMetrics := make([]data.Metric, 0, len(cacheMiss.metrics))
		for metric := range cacheMiss.metrics {
			missMetrics = append(missMetrics, metric)
		}

		chunkStart := time.Unix(year, 0).In(nyc)
		chunkEnd := time.Date(chunkStart.Year()+1, 1, 1, 0, 0, 0, 0, nyc).Add(-time.Nanosecond)

		log.Debug().
			Int("missAssets", len(missAssets)).
			Int("missMetrics", len(missMetrics)).
			Time("chunkStart", chunkStart).
			Time("chunkEnd", chunkEnd).
			Msg("engine.fetchRange cache miss")

		// Group miss metrics by provider so each provider is fetched once.
		type providerFetch struct {
			provider data.BatchProvider
			metrics  []data.Metric
		}

		providerMap := make(map[data.BatchProvider]*providerFetch)

		for _, metric := range missMetrics {
			bp, ok := e.metricProvider[metric]
			if !ok {
				return nil, fmt.Errorf("engine: no provider registered for metric %q", metric)
			}

			pf, exists := providerMap[bp]
			if !exists {
				pf = &providerFetch{provider: bp}
				providerMap[bp] = pf
			}

			pf.metrics = append(pf.metrics, metric)
		}

		// Cache metrics that could not be fetched (not in any miss) as empty
		// so we record them as checked and don't re-fetch on subsequent calls.
		cachedMetrics := make(map[data.Metric]bool, len(missMetrics))

		// Fetch from all providers concurrently. Each provider uses its
		// own DB connection so there is no contention. Results are
		// collected and then decomposed into the cache sequentially.
		type fetchResult struct {
			provFetch *providerFetch
			frame     *data.DataFrame
			err       error
		}

		results := make([]fetchResult, 0, len(providerMap))

		if len(providerMap) == 1 {
			// Common case: skip goroutine overhead when only one provider.
			for _, pf := range providerMap {
				req := data.DataRequest{
					Assets:    missAssets,
					Metrics:   pf.metrics,
					Start:     chunkStart,
					End:       chunkEnd,
					Frequency: data.Daily,
				}

				df, fetchErr := pf.provider.Fetch(ctx, req)
				results = append(results, fetchResult{provFetch: pf, frame: df, err: fetchErr})
			}
		} else {
			ch := make(chan fetchResult, len(providerMap))

			for _, pf := range providerMap {
				go func(pf *providerFetch) {
					req := data.DataRequest{
						Assets:    missAssets,
						Metrics:   pf.metrics,
						Start:     chunkStart,
						End:       chunkEnd,
						Frequency: data.Daily,
					}

					df, fetchErr := pf.provider.Fetch(ctx, req)
					ch <- fetchResult{provFetch: pf, frame: df, err: fetchErr}
				}(pf)
			}

			for range len(providerMap) {
				results = append(results, <-ch)
			}
		}

		// Decompose fetched DataFrames into the column cache.
		for _, fr := range results {
			if fr.err != nil {
				return nil, fmt.Errorf("engine: provider fetch: %w", fr.err)
			}

			dfTimes := fr.frame.Times()
			if len(dfTimes) == 0 {
				empty := &colCacheEntry{}

				for _, assetItem := range missAssets {
					for _, metric := range fr.provFetch.metrics {
						key := colCacheKey{figi: assetItem.CompositeFigi, metric: metric, chunkStart: year}
						e.cache.put(key, empty)

						cachedMetrics[metric] = true
					}
				}
			} else {
				timesCopy := make([]time.Time, len(dfTimes))
				copy(timesCopy, dfTimes)

				for _, assetItem := range fr.frame.AssetList() {
					for _, metric := range fr.frame.MetricList() {
						col := fr.frame.Column(assetItem, metric)
						if col == nil {
							continue
						}

						colCopy := make([]float64, len(col))
						copy(colCopy, col)

						key := colCacheKey{figi: assetItem.CompositeFigi, metric: metric, chunkStart: year}
						e.cache.put(key, &colCacheEntry{times: timesCopy, values: colCopy})

						cachedMetrics[metric] = true
					}
				}
			}
		}

		// Any miss metric not placed into the cache (because its provider
		// returned an empty result without listing it in MetricList) needs an
		// empty sentinel so we don't re-fetch it on the next call.
		for _, assetItem := range missAssets {
			for _, metric := range missMetrics {
				if cachedMetrics[metric] {
					continue
				}

				key := colCacheKey{figi: assetItem.CompositeFigi, metric: metric, chunkStart: year}
				if _, already := e.cache.get(key); !already {
					e.cache.put(key, &colCacheEntry{})
				}
			}
		}
	}

	// Fast path: point-in-time queries (rangeStart == rangeEnd) skip the
	// union-time-axis rebuild and binary-search cached year chunks directly.
	if rangeStart.Equal(rangeEnd) {
		hasFundamental := slices.ContainsFunc(metrics, data.IsFundamental)

		result, pitErr := e.assemblePointInTime(assets, metrics, rangeEnd, hasFundamental)
		if pitErr != nil {
			return nil, fmt.Errorf("engine: assemble point-in-time: %w", pitErr)
		}

		log.Debug().
			Int("len", result.Len()).
			Int("assets", len(result.AssetList())).
			Int("metrics", len(result.MetricList())).
			Msg("engine.fetchRange fast path")

		return result, nil
	}

	// Assemble the requested DataFrame from cached columns.
	// Build the union time axis.
	timeSet := make(map[int64]time.Time)

	for _, year := range years {
		for _, assetItem := range assets {
			for _, metric := range metrics {
				key := colCacheKey{figi: assetItem.CompositeFigi, metric: metric, chunkStart: year}

				entry, ok := e.cache.get(key)
				if !ok {
					continue
				}

				for _, t := range entry.times {
					timeSet[t.Unix()] = t
				}
			}
		}
	}

	// Point-in-time queries (rangeStart == rangeEnd, used by FetchAt) on
	// fundamental data must always represent the requested timestamp in the
	// grid so the forward-fill pass below can populate values from the most
	// recent prior filing. Otherwise, asking for fundamentals on a calendar
	// date that happens to fall on a weekend or holiday returns an empty
	// frame because no provider emitted data on that exact day.
	hasFundamental := slices.ContainsFunc(metrics, data.IsFundamental)

	if hasFundamental && rangeStart.Equal(rangeEnd) {
		timeSet[rangeEnd.Unix()] = rangeEnd
	}

	if len(timeSet) == 0 {
		return data.NewDataFrame(nil, nil, nil, data.Daily, nil)
	}

	// Sort times.
	unionTimes := make([]time.Time, 0, len(timeSet))
	for _, t := range timeSet {
		unionTimes = append(unionTimes, t)
	}

	sort.Slice(unionTimes, func(i, j int) bool {
		return unionTimes[i].Before(unionTimes[j])
	})

	// Build time index.
	timeIdx := make(map[int64]int, len(unionTimes))
	for i, t := range unionTimes {
		timeIdx[t.Unix()] = i
	}

	// Allocate slab and fill with NaN.
	numTimes := len(unionTimes)
	numMetrics := len(metrics)

	slab := make([]float64, numTimes*len(assets)*numMetrics)
	for i := range slab {
		slab[i] = math.NaN()
	}

	// Scatter cached values into slab.
	for aIdx, a := range assets {
		for mIdx, m := range metrics {
			colStart := (aIdx*numMetrics + mIdx) * numTimes

			for _, year := range years {
				key := colCacheKey{figi: a.CompositeFigi, metric: m, chunkStart: year}

				entry, ok := e.cache.get(key)
				if !ok {
					continue
				}

				for ii, t := range entry.times {
					ti, ok := timeIdx[t.Unix()]
					if !ok {
						continue
					}

					slab[colStart+ti] = entry.values[ii]
				}
			}
		}
	}

	// Forward-fill fundamental metric columns. Fundamentals are sparse
	// (quarterly filing dates) but represent step-function data: the
	// value holds until the next filing supersedes it.
	for mIdx, metric := range metrics {
		if !data.IsFundamental(metric) {
			continue
		}

		for aIdx := range assets {
			colStart := (aIdx*numMetrics + mIdx) * numTimes

			for ti := 1; ti < numTimes; ti++ {
				if math.IsNaN(slab[colStart+ti]) && !math.IsNaN(slab[colStart+ti-1]) {
					slab[colStart+ti] = slab[colStart+ti-1]
				}
			}
		}
	}

	assembled, err := data.NewDataFrame(unionTimes, assets, metrics, data.Daily,
		data.SlabToColumns(slab, len(assets)*len(metrics), len(unionTimes)))
	if err != nil {
		return nil, fmt.Errorf("engine: assemble cached data: %w", err)
	}

	result := assembled.Between(rangeStart, rangeEnd)
	log.Debug().
		Int("len", result.Len()).
		Int("assets", len(result.AssetList())).
		Int("metrics", len(result.MetricList())).
		Msg("engine.Fetch final result")

	return result, nil
}

// assemblePointInTime builds a one-row DataFrame for a point-in-time query
// by binary-searching cached year chunks instead of rebuilding the full union
// time axis. Semantics match the slab path exactly: non-fundamental metrics
// require an exact date-key match; fundamental metrics forward-fill from the
// most recent filing within the same year chunk.
func (e *Engine) assemblePointInTime(assets []asset.Asset, metrics []data.Metric, target time.Time, hasFundamental bool) (*data.DataFrame, error) {
	targetKey := data.DateKey(target)
	years := chunkYears(target, target)
	numMetrics := len(metrics)
	numCols := len(assets) * numMetrics

	slab := make([]float64, numCols)
	for idx := range slab {
		slab[idx] = math.NaN()
	}

	anyMatch := false

	for aIdx, currentAsset := range assets {
		for mIdx, metric := range metrics {
			isFund := data.IsFundamental(metric)
			slabIdx := aIdx*numMetrics + mIdx

			for _, year := range years {
				key := colCacheKey{figi: currentAsset.CompositeFigi, metric: metric, chunkStart: year}

				entry, ok := e.cache.get(key)
				if !ok || len(entry.times) == 0 {
					continue
				}

				if isFund {
					// Binary-search for the greatest index with dateKey <= targetKey,
					// then walk backwards to find the most recent non-NaN value.
					// The cache entry shares a union time axis with other metrics
					// from the same provider fetch, so fundamental columns are
					// sparse (NaN on non-filing dates). This walk mirrors the slab
					// path's forward-fill which propagates the last non-NaN value.
					bestIdx := sort.Search(len(entry.times), func(idx int) bool {
						return data.DateKey(entry.times[idx]) > targetKey
					}) - 1

					for walkIdx := bestIdx; walkIdx >= 0; walkIdx-- {
						if !math.IsNaN(entry.values[walkIdx]) {
							slab[slabIdx] = entry.values[walkIdx]
							anyMatch = true

							break
						}
					}
				} else {
					// Exact date-key match via binary search.
					lo := sort.Search(len(entry.times), func(idx int) bool {
						return data.DateKey(entry.times[idx]) >= targetKey
					})

					if lo < len(entry.times) && data.DateKey(entry.times[lo]) == targetKey {
						slab[slabIdx] = entry.values[lo]
						anyMatch = true
					}
				}
			}
		}
	}

	if !anyMatch && !hasFundamental {
		return data.NewDataFrame(nil, assets, metrics, data.Daily, nil)
	}

	// One-row DataFrame anchored at the target timestamp.
	cols := make([][]float64, numCols)
	for colIdx := range cols {
		cols[colIdx] = slab[colIdx : colIdx+1 : colIdx+1]
	}

	return data.NewDataFrame([]time.Time{target}, assets, metrics, data.Daily, cols)
}

// Close releases all resources held by the engine, including closing
// the broker and all registered data providers.
func (e *Engine) Close() error {
	var firstErr error

	// Close the broker.
	if e.broker != nil {
		if err := e.broker.Close(); err != nil {
			firstErr = err
		}
	}

	for _, p := range e.providers {
		if err := p.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}

	return firstErr
}

// Prices implements broker.PriceProvider. It returns close, high, low,
// and volume prices plus dividend/split data for the requested assets at
// the engine's current simulation date. High and low are needed by
// EvaluatePending for intrabar bracket order evaluation. Volume is needed
// by the MarketImpact fill adjuster.
//
// When the engine is mid intra-day firing (currentTime carries an
// hour/minute component beyond the day boundary), Prices returns the
// next 1-minute bar after currentTime so that orders placed during the
// firing fill at the immediate next bar, consistent with daily next-bar
// fill semantics. Dividend and SplitFactor are NaN at minute resolution.
func (e *Engine) Prices(ctx context.Context, assets ...asset.Asset) (*data.DataFrame, error) {
	if e.isIntradayFiring() {
		return e.nextMinuteBar(ctx, assets)
	}

	return e.FetchAt(ctx, assets, e.currentDate, []data.Metric{
		data.MetricClose, data.MetricHigh, data.MetricLow,
		data.Volume, data.Dividend, data.SplitFactor,
	})
}

// predictingPastData reports whether the engine is predicting and date is
// after the last simulated date, so data for it must not be used.
func (e *Engine) predictingPastData(date time.Time) bool {
	return e.predicting && !e.predictedFrom.IsZero() && date.After(e.predictedFrom)
}

// minTime returns the earlier of two times.
func minTime(first, second time.Time) time.Time {
	if second.Before(first) {
		return second
	}

	return first
}

// capDailyRangeEnd caps the end of a daily data request during an
// intra-day firing. The engine's currentDate is the day's close boundary,
// but mid-session that close has not printed yet; serving it to the
// strategy would be lookahead bias. Requests for the firing day are
// shifted to the previous day (marks and fills stay anchored to the
// firing moment via the intraday paths). Outside intra-day firings the
// timestamp is returned unchanged.
func (e *Engine) capDailyRangeEnd(ts time.Time) time.Time {
	if !e.isIntradayFiring() {
		return ts
	}

	local := ts.In(nyc)
	cur := e.currentDate.In(nyc)

	if local.Year() == cur.Year() && local.YearDay() == cur.YearDay() {
		return ts.AddDate(0, 0, -1)
	}

	return ts
}

// isIntradayFiring reports whether the engine is currently inside a
// Compute call fired at an intra-day timestamp (one that is meaningfully
// different from the trading-day close used by the engine's daily walk).
// The check is conservative: it requires that an IntradayProvider is
// registered (otherwise no intra-day data path exists) and that the firing
// time falls strictly inside the trading session -- after the 09:30 open
// and before the 16:00 close. Firings at the open or close correspond to
// the authoritative EOD open/close bars, so they use the daily price path
// rather than the intraday next-minute-bar lookup.
func (e *Engine) isIntradayFiring() bool {
	if e.currentTime.IsZero() {
		return false
	}

	if e.currentTime.Equal(e.currentDate) {
		return false
	}

	if e.findIntradayProvider() == nil {
		return false
	}

	// The 09:30 open and 16:00 close are EOD session boundaries with
	// authoritative open/close bars in the daily store. Only firings
	// strictly between them need the intraday next-minute-bar lookup;
	// routing the open or close here would fill those EOD bars from
	// ClickHouse minute data.
	const (
		marketOpenMinutes  = 9*60 + 30 // 09:30 Eastern
		marketCloseMinutes = 16 * 60   // 16:00 Eastern
	)

	local := e.currentTime.In(nyc)
	minutes := local.Hour()*60 + local.Minute()

	return minutes > marketOpenMinutes && minutes < marketCloseMinutes
}

// ErrNoMinuteBar reports that no intra-day minute bar is available to fill an
// order at the firing moment -- for example an asset whose intraday data
// coverage begins after the backtest date. It is a recoverable, per-order
// condition: the broker resolves the order as failed rather than aborting the
// simulation, so callers must test for it with errors.Is.
var ErrNoMinuteBar = errors.New("engine: no minute bar available for order fill")

// nextMinuteBar returns the 1-minute bar that opens immediately after
// e.currentTime. Used by Prices during intra-day firings so that order
// fills land at the next-minute-bar's close (mirrors daily next-bar
// fill behaviour at a finer cadence).
func (e *Engine) nextMinuteBar(ctx context.Context, assets []asset.Asset) (*data.DataFrame, error) {
	provider := e.findIntradayProvider()
	if provider == nil {
		return nil, fmt.Errorf(
			"engine: intra-day firing requires an IntradayProvider for order fills; " +
				"none registered")
	}

	// Pull a small window after the firing time. We ask for up to 5
	// minutes ahead so we tolerate the boundary minute being missing
	// (e.g. a tradecron firing at exactly 9:30 ET when the 9:30 bar
	// is the first available row).
	start := e.currentTime.Add(time.Minute)
	end := e.currentTime.Add(6 * time.Minute)

	// The fill path re-enters nextMinuteBar once per order plus once for the
	// batch prefetch, all within a single firing for the same window. Serve
	// every call after the first from a per-firing cache so a remote source
	// sees one round-trip instead of N+1.
	window, err := e.intradayFillWindow(ctx, provider, assets,
		[]data.Metric{data.MetricClose, data.MetricHigh, data.MetricLow, data.Volume},
		start, end)
	if err != nil {
		return nil, err
	}

	// Slice the window to the requested assets and return the earliest bar
	// at which any of them traded. A direct per-asset IntradayFetch builds
	// its time axis from only that asset's bars, so its first row is the
	// asset's first bar; selecting the earliest non-empty bar out of the
	// shared window reproduces that row exactly, changing only the number
	// of provider round-trips, not the returned values.
	sliced := window.Assets(assets...)

	for _, ts := range sliced.Times() {
		for _, want := range assets {
			if !math.IsNaN(sliced.ValueAt(want, data.MetricClose, ts)) {
				earliest := sliced.At(ts)
				earliest.SetSource(e)

				return earliest, nil
			}
		}
	}

	return nil, fmt.Errorf("%w: after %s",
		ErrNoMinuteBar, e.currentTime.Format(time.RFC3339))
}

// markBarLookback bounds how far back markBar searches for each asset's most
// recent minute bar before the firing moment.
const markBarLookback = 6 * time.Minute

// markBar builds a single-row price frame that marks each asset to its most
// recent 1-minute bar at or before e.currentTime -- the just-closed minute as
// of the firing moment. Each asset is marked independently: minute bars are
// sparse, so within one fetch window two held assets routinely have their
// latest bar at different timestamps, and a thinly-traded name may have no bar
// at the firing minute at all. For an asset with no bar in the window, markBar
// carries forward its prior mark (from prior) rather than dropping it -- a
// dropped asset would be silently valued at zero. An asset with neither a
// window bar nor a prior mark is a hard error.
//
// This is distinct from nextMinuteBar, which returns the next bar after
// currentTime for order fills; the small mark-vs-fill gap is realistic
// slippage matching live-trading next-tick behaviour.
func (e *Engine) markBar(ctx context.Context, assets []asset.Asset, prior *data.DataFrame) (*data.DataFrame, error) {
	provider := e.findIntradayProvider()
	if provider == nil {
		return nil, fmt.Errorf(
			"engine: intra-day firing requires an IntradayProvider for live marks; " +
				"none registered")
	}

	metrics := []data.Metric{data.MetricClose, data.MetricHigh, data.MetricLow, data.Volume}

	window, err := provider.IntradayFetch(ctx, assets, metrics,
		e.currentTime.Add(-markBarLookback), e.currentTime, nil)
	if err != nil {
		return nil, fmt.Errorf("engine: fetch mark bar: %w", err)
	}

	times := window.Times()

	cols := make([][]float64, len(assets)*len(metrics))

	for assetIdx, held := range assets {
		// Find this asset's latest window timestamp with a real close.
		markIdx := -1

		for timeIdx := len(times) - 1; timeIdx >= 0; timeIdx-- {
			if !math.IsNaN(window.ValueAt(held, data.MetricClose, times[timeIdx])) {
				markIdx = timeIdx

				break
			}
		}

		if markIdx < 0 && (prior == nil || math.IsNaN(prior.Value(held, data.MetricClose))) {
			return nil, fmt.Errorf(
				"engine: no minute bar at or before %s and no prior mark for %s",
				e.currentTime.Format(time.RFC3339), held.Ticker)
		}

		for metricIdx, metric := range metrics {
			value := math.NaN()
			if markIdx >= 0 {
				value = window.ValueAt(held, metric, times[markIdx])
			} else if prior != nil {
				// Carry the asset's last known mark forward; it did not
				// trade in the window but must remain in the valuation.
				value = prior.Value(held, metric)
			}

			cols[assetIdx*len(metrics)+metricIdx] = []float64{value}
		}
	}

	marked, err := data.NewDataFrame([]time.Time{e.currentTime}, assets, metrics, data.Tick, cols)
	if err != nil {
		return nil, fmt.Errorf("engine: build mark bar frame: %w", err)
	}

	marked.SetSource(e)

	return marked, nil
}

// markIntradayPrices marks the account to the live minute-bar prices as of
// e.currentTime when the engine is mid intra-day firing, so that Value,
// PositionValue, Prices, margin checks, and batch order sizing reflect the
// firing moment rather than the prior end-of-day close. It is a no-op for
// daily firings; the end-of-day updateAccountPrices restores close marks and
// records the equity point, so daily backtests and the equity curve are
// unaffected.
func (e *Engine) markIntradayPrices(ctx context.Context, acct portfolio.PortfolioManager) error {
	if !e.isIntradayFiring() {
		return nil
	}

	holdings := acct.Holdings()
	if len(holdings) == 0 {
		return nil
	}

	heldAssets := make([]asset.Asset, 0, len(holdings))
	for held := range holdings {
		heldAssets = append(heldAssets, held)
	}

	markDF, err := e.markBar(ctx, heldAssets, acct.Prices())
	if err != nil {
		return fmt.Errorf("engine: mark intraday prices: %w", err)
	}

	acct.SetPrices(markDF)

	return nil
}

// prefetchBrokerPrices batch-fetches price data for all unique assets
// in the given orders, warming the year-chunk cache so that subsequent
// per-order Prices calls in Submit are cache hits.
func (e *Engine) prefetchBrokerPrices(ctx context.Context, orders []broker.Order) error {
	if len(orders) == 0 {
		return nil
	}

	assetSet := make(map[string]asset.Asset, len(orders))
	for idx := range orders {
		assetSet[orders[idx].Asset.CompositeFigi] = orders[idx].Asset
	}

	assets := make([]asset.Asset, 0, len(assetSet))
	for _, held := range assetSet {
		assets = append(assets, held)
	}

	_, err := e.Prices(ctx, assets...)
	if err != nil {
		// This call only warms the price cache; per-order Submit resolves
		// each order individually. When no order asset has a minute bar at
		// the firing moment there is nothing to warm, and the missing-bar
		// condition is handled per order (failed fill) rather than aborting.
		if errors.Is(err, ErrNoMinuteBar) {
			return nil
		}

		return fmt.Errorf("prefetch broker prices: %w", err)
	}

	return nil
}

// prefetchHousekeepingPrices batch-fetches all metrics needed by the
// housekeeping callers (Transactions, setMarginPrices, updateAccountPrices)
// for all held assets, warming the year-chunk cache so each caller's
// individual FetchAt calls are cache hits.
func (e *Engine) prefetchHousekeepingPrices(ctx context.Context, acct portfolio.Portfolio, date time.Time, benchmark asset.Asset) error {
	holdings := acct.Holdings()
	if len(holdings) == 0 && benchmark == (asset.Asset{}) {
		return nil
	}

	assets := make([]asset.Asset, 0, len(holdings)+1)
	for ast := range holdings {
		assets = append(assets, ast)
	}

	if benchmark != (asset.Asset{}) {
		assets = append(assets, benchmark)
	}

	_, err := e.FetchAt(ctx, assets, date, []data.Metric{
		data.MetricClose, data.AdjClose, data.MetricHigh, data.MetricLow,
		data.Volume, data.Dividend, data.SplitFactor,
	})
	if err != nil {
		return fmt.Errorf("prefetch housekeeping prices: %w", err)
	}

	return nil
}

// PredictedPortfolio runs the strategy's Compute against a shadow copy of the
// current portfolio using the next regular or special trade date. Data is forward-filled
// from the last available date to the predicted date. The strategy is unaware
// it is a prediction run. Child strategy accounts are also cloned so that
// ChildAllocations returns correct weights during the prediction run.
func (e *Engine) PredictedPortfolio(ctx context.Context) (portfolio.Portfolio, error) {
	if e.schedule == nil {
		return nil, fmt.Errorf("engine: PredictedPortfolio requires a schedule")
	}

	if e.account == nil {
		return nil, fmt.Errorf("engine: PredictedPortfolio requires an initialized account")
	}

	// Determine the next trade date.
	predictedDate := e.specialDays.nextFiring(e.schedule, e.currentDate)

	// Clone the current account.
	clone := e.account.Clone()

	// Set up the shadow broker.
	shadowBroker := NewSimulatedBroker()
	shadowBroker.SetRegulatoryFees(e.regulatoryFees)
	clone.SetBroker(shadowBroker)

	// Save original children so we can restore them after the prediction run.
	savedChildren := e.children
	savedChildrenByName := e.childrenByName

	// Clone children for prediction so ChildAllocations uses shadow state.
	if len(e.children) > 0 {
		clonedChildren := make([]*childEntry, len(e.children))
		clonedByName := make(map[string]*childEntry, len(e.childrenByName))

		for idx, child := range e.children {
			clonedAccount := child.account.Clone()
			clonedBroker := NewSimulatedBroker()
			clonedBroker.SetRegulatoryFees(e.regulatoryFees)
			clonedAccount.SetBroker(clonedBroker)

			clonedChildren[idx] = &childEntry{
				strategy:    child.strategy,
				name:        child.name,
				weight:      child.weight,
				schedule:    child.schedule,
				specialDays: child.specialDays,
				account:     clonedAccount,
				broker:      clonedBroker,
			}
			clonedByName[child.name] = clonedChildren[idx]
		}

		e.children = clonedChildren
		e.childrenByName = clonedByName
	}

	// Save and restore engine state (including children). currentTime must
	// track the predicted firing timestamp so Now() and intra-day fetch
	// windows are consistent during the prediction Compute.
	savedDate := e.currentDate
	savedTime := e.currentTime
	e.predicting = true
	e.predictedFrom = savedDate
	e.currentDate = predictedDate
	e.currentTime = predictedDate

	defer func() {
		e.currentDate = savedDate
		e.currentTime = savedTime
		e.predicting = false
		e.predictedFrom = time.Time{}
		e.children = savedChildren
		e.childrenByName = savedChildrenByName
	}()

	// Set the parent shadow broker's price provider.
	shadowBroker.SetPriceProvider(e, predictedDate)

	// Build compute context.
	computeLogger := zerolog.Ctx(ctx).With().
		Str("strategy", e.strategy.Name()).
		Time("date", predictedDate).
		Logger()
	computeCtx := computeLogger.WithContext(ctx)

	// Run any child strategies that are scheduled on the predicted date so that
	// ChildAllocations reflects up-to-date child portfolios.
	for _, child := range e.children {
		if child.schedule == nil {
			continue
		}

		nextChildDate := child.specialDays.nextFiring(child.schedule, predictedDate.Add(-time.Nanosecond))
		if nextChildDate.Format("2006-01-02") != predictedDate.Format("2006-01-02") {
			continue
		}

		child.broker.SetPriceProvider(e, predictedDate)

		childBatch := child.account.NewBatch(predictedDate)
		if err := child.strategy.Compute(computeCtx, e, child.account, childBatch); err != nil {
			return nil, fmt.Errorf("engine: PredictedPortfolio child %q compute on %v: %w",
				child.name, predictedDate, err)
		}

		if err := child.account.ExecuteBatch(computeCtx, childBatch); err != nil {
			return nil, fmt.Errorf("engine: PredictedPortfolio child %q execute on %v: %w",
				child.name, predictedDate, err)
		}
	}

	// Run the parent strategy Compute on the cloned account.
	batch := clone.NewBatch(predictedDate)
	if err := e.strategy.Compute(computeCtx, e, clone, batch); err != nil {
		return nil, fmt.Errorf("engine: PredictedPortfolio compute on %v: %w",
			predictedDate, err)
	}

	if err := clone.ExecuteBatch(computeCtx, batch); err != nil {
		return nil, fmt.Errorf("engine: PredictedPortfolio execute batch on %v: %w",
			predictedDate, err)
	}

	return clone, nil
}

// Compile-time check that Engine implements data.DataSource.
var _ data.DataSource = (*Engine)(nil)

// Compile-time check that Engine implements broker.PriceProvider.
var _ broker.PriceProvider = (*Engine)(nil)

// Compile-time check that Engine implements broker.DataFetcher.
var _ broker.DataFetcher = (*Engine)(nil)

// ForwardFillTo extends a DataFrame by copying the last row's values forward
// to the target date, spaced according to the DataFrame's frequency. Returns
// the original DataFrame unchanged if it already covers the target date.
// Returns an error for Tick frequency since it has no regular interval.
func ForwardFillTo(df *data.DataFrame, targetDate time.Time) (*data.DataFrame, error) {
	if df.Len() == 0 {
		return df, nil
	}

	if !df.End().Before(targetDate) {
		return df, nil
	}

	freq := df.Frequency()
	if freq == data.Tick {
		return nil, fmt.Errorf("cannot forward-fill tick-frequency data: no regular interval")
	}

	// Extract the last row's values.
	assets := df.AssetList()
	metrics := df.MetricList()

	lastRow := make([]float64, len(assets)*len(metrics))
	for assetIdx, currentAsset := range assets {
		for metricIdx, metric := range metrics {
			lastRow[assetIdx*len(metrics)+metricIdx] = df.Value(currentAsset, metric)
		}
	}

	// Generate fill timestamps and append rows.
	cursor := df.End()
	for {
		cursor = nextTimestamp(cursor, freq)
		if cursor.After(targetDate) {
			break
		}

		if err := df.AppendRow(cursor, lastRow); err != nil {
			return nil, fmt.Errorf("forward-fill append at %v: %w", cursor, err)
		}
	}

	return df, nil
}

// nextTimestamp advances a timestamp by one frequency step.
func nextTimestamp(current time.Time, freq data.Frequency) time.Time {
	switch freq {
	case data.Daily:
		return current.AddDate(0, 0, 1)
	case data.Weekly:
		return current.AddDate(0, 0, 7)
	case data.Monthly:
		return current.AddDate(0, 1, 0)
	case data.Quarterly:
		return current.AddDate(0, 3, 0)
	case data.Yearly:
		return current.AddDate(1, 0, 0)
	default:
		return current.AddDate(0, 0, 1)
	}
}
