# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Strategies can name a security by composite FIGI, either alone or as `TICKER@FIGI` (for example `VEA@BBG000QVFB47`), anywhere a ticker is accepted: parameter defaults, presets, `--benchmark`, `Engine.Asset` and `universe.NewStatic`. This pins a reused ticker to one company, and the strategy guide now recommends it.

### Fixed

- A backtest no longer crashes when a security the strategy names lists after the run starts, such as TQQQ, STIP or VOO in a run from 2010-01-04. A bare ticker now resolves to the last security to hold it during the run, the same one in `Setup` and `Compute`, and has no data or fills until it lists. The run fails only if no security held the ticker on any day of the run, and splice fallbacks resolve against the dates they cover.

## [0.16.0] - 2026-12-06

### Added

- The account records the strategy's target weights after every batch that calls `RebalanceTo`, `Allocate` or `Liquidate`, including batches that place no trades. These are the weights the strategy asked for, before whole-share rounding. `Account.TargetWeights` returns the current set, the prediction carries the set for the next trade date, and backtest output files store them in new `targets` and `predicted_targets` tables (schema version 10). Files from earlier versions still open, with no targets.

## [0.15.1] - 2026-12-06

### Fixed

- A ticker that pv-data assigns to more than one security over time now resolves to the security that held it on the simulation date, for strategy parameters, `Engine.Asset` lookups and the benchmark alike. Before, such a ticker could land on a different security with no price data, so the strategy failed or never traded. A backtest now stops with an error naming the ticker and its FIGIs when no security, or more than one, held the ticker on that date, and an unknown benchmark ticker is an error instead of being silently accepted.

## [0.15.0] - 2026-12-06

### Added

- Strategies can declare an active-assets universe that holds every instrument listed and not yet delisted on the simulation date, re-resolving as assets list and delist over the backtest.
- Daily `AdjOpen`, `AdjHigh` and `AdjLow` prices from pv-data, adjusted by the same split and dividend factor as `AdjClose`. Before, only intraday data offered them.
- `signal.ATR` takes an optional price metric: pass `data.AdjClose` to compute it from adjusted high, low and close, so a split inside the window does not show up as one huge true range.
- Transactions have a `Fees` field for charges on a trade beyond shares times price, such as commissions and regulatory fees. `Amount` includes them, and backtest output files store them in a new `fees` column (schema version 9). Files from earlier versions still open, with fees of zero.
- The simulated broker can charge the SEC Section 31 fee and the FINRA Trading Activity Fee on every sale, rounded up to the cent per trade, with the TAF capped per trade. Mutual funds are exempt. Set the rates with `engine.WithRegulatoryFees`.
- `pvbt backtest --fee-model` picks the fees: `fixed` (the default) reads the rates in effect today from pv-data's `sec_fee_rates` and `finra_taf_rates` tables and fails if they are missing; `none` charges nothing.
- `pvbt backtest` flags for the fill model: `--fill-model close|vwap`, `--slippage` (a percent such as `0.05%` or dollars per share), `--spread-bps` and `--market-impact none|large-cap|small-cap|micro-cap`. The defaults fill at the close with no adjustment, as before.
- `pvbt backtest` logs a progress line (percent complete, simulation date, elapsed time and ETA) every 5% or every minute when its output goes to a file instead of a terminal, where the interactive progress bar is not drawn. `--no-progress` turns these lines off too.

### Changed

- `pvbt backtest` now charges SEC and FINRA fees on sales by default, so sale proceeds are slightly lower than before. It needs pv-data with the fee rate tables. Pass `--fee-model none` for the old behavior.
- Rebalancing a portfolio with many positions is much faster: target weights are compared against projected holdings computed once per rebalance instead of once per position.
- Loading end-of-day prices from pv-data is faster: prices are converted to floating point in the database rather than decoded from decimal one value at a time.

### Fixed

- `signal.ATR` and `signal.KeltnerChannels` skip a bar with a missing high, low or close, such as a trading halt, instead of returning NaN for that asset.
- Predicted holdings weights are a share of total equity and include a cash row, so they add up to 100% instead of growing past it when the portfolio holds a short.
- Reports rendered from a saved backtest show the final portfolio value instead of only the cash balance.
- The report header names the benchmark the run was measured against, so a `--benchmark` override shows instead of the strategy's default.
- Reports rendered from a saved backtest show the trade summary (win rate, average win and loss, holding period, profit factor) instead of zeros. Backtest output now saves completed trades, and files from earlier versions still open but have no trade summary.
- The monthly returns table includes the first month of a run, so the Year column matches the actual return.
- Backtests apply the leverage cap and short margin check to a whole batch of orders at once. A sell now frees room for a buy later in the same rebalance, so fully invested rebalances under a 1x cap no longer have their buys rejected, and several buys in one batch can no longer each pass alone while together exceeding the cap.
- Rebalancing to target weights no longer overshoots them. Sells round down to whole shares, so they often leave a little more held than the target; buys are now scaled to fit what the allocation asks for, so a fully invested rebalance under a 1x leverage cap fills instead of having its last buy rejected.

## [0.14.1] - 2026-12-04

### Changed

- Intraday bars load from pv-data whether it stores prices and volume as floating-point numbers or as decimals, so backtests that use minute bars keep working when pv-data moves its intraday table to decimals.

## [0.14.0] - 2026-12-03

### Added

- Strategies can trade on one-off days outside their regular schedule with `ScheduleOnce` and `ScheduleOnFirstTrade`, and look up when an asset began trading with `FirstTradeDate`.

### Changed

- Backtests begin on the first trading day on or after the requested start date, and the initial deposit and reported start use that day.

### Fixed

- Live trading loads the market holiday calendar at startup instead of crashing.

## [0.13.0] - 2026-12-02

### Added

- Strategies can take a list of weighted assets with `portfolio.WeightedAssetList`, limit a parameter to allowed values with the `choices` tag or to a range with the `min` and `max` tags, and define their own parameter types.

### Fixed

- Studies and child strategies apply presets and overrides to asset and universe parameters instead of ignoring them.
- Universe flags work for parameters that have no default value.
- Studies and child strategies can set parameters whose names are derived from multi-word field names.

## [0.12.3] - 2026-12-02

### Security

- Updated third-party dependencies fix known vulnerabilities in WebSocket connections, decompression, and text handling.

## [0.12.2] - 2026-07-14

### Added

- Predictions now capture the annotations the strategy recorded during the prediction run; they are available on `Prediction()` and stored in a new `predicted_annotations` table in the output file.

### Changed

- The backtest output file schema version is now 7; files written by earlier releases must be regenerated to be read.

## [0.12.1] - 2026-07-14

### Changed

- Updated all third-party dependencies to their latest versions.

## [0.12.0] - 2026-07-14

### Added

- Every backtest now predicts the trades the strategy would place on the next scheduled trade date, shows them at the end of the summary report, and stores the result in the output file (`prediction`, `predicted_transactions`, and `predicted_holdings` tables); the new `Prediction()` portfolio method returns it in code.

### Changed

- The backtest output file schema version is now 6; files written by earlier releases must be regenerated to be read.

## [0.11.1] - 2026-07-02

### Fixed

- `@monthbegin` and `@quarterbegin` schedules fire once per period instead of also firing on the following trading day.
- Market-hours and trading-day checks evaluate times in Eastern time, so live trading works on hosts in any timezone.
- Strategies scheduled intraday no longer see the current day's not-yet-printed close in daily data requests.
- In live mode, intraday schedules fire at their scheduled times instead of collapsing into the daily close firing.
- Child strategies in meta-strategies receive dividends, splits, and delist sells from their own holdings instead of the parent portfolio's.
- The drawdown circuit breaker measures the current drawdown from peak rather than latching permanently on the worst historical drawdown, and no longer oversells positions into unintended shorts when triggered.
- The max-position-count middleware ranks positions by absolute value and closes shorts with buy orders instead of negative-quantity sells.
- The volatility scaler measures realized volatility over the configured number of trading days rather than calendar days.
- Batches with more than 1024 orders no longer deadlock the backtest.
- Orders skipped by a fill adjuster error now surface as failed fills instead of silently vanishing.
- Technical indicators (Stochastic, MACD, MFI, RSI, ATR, Keltner) fetch enough trading days of history to compute; previously most errored or silently used too little data whenever the window spanned a weekend.
- RSI, ATR, and Keltner Channels apply Wilder/EMA smoothing as documented instead of returning simple averages.
- Bollinger Bands use the population standard deviation per the standard definition.
- PairsRatio and PairsResidual align the two assets' time axes instead of pairing bars from different dates or panicking on mismatched history.
- Wash-sale basis adjustments on a rebuy apply only to the matched shares instead of the whole lot.
- Trade details attribute entry price, date, and PnL to the lots actually consumed under LIFO and HighestCost lot selection.
- Windowed portfolio views compute tax, trade, withdrawal, and all risk metrics over the view's date range; several risk fields previously returned zero and the rest used full history.
- MWRR computed over a window (1yr, ytd, mtd) reflects that window instead of the since-inception rate.
- Calmar, Recovery Factor, Keller Ratio, Treynor, and Active Return no longer count deposits and withdrawals as investment return.
- Benchmark-relative TWRR, CAGR, and MWRR no longer subtract the portfolio's deposits from the benchmark's return.
- Realized gain, after-tax, and tax-metric calculations handle short round trips and stock splits correctly.
- Trade Capture Ratio computes the correct sign for short trades.
- Probabilistic Sharpe Ratio uses the published Bailey & López de Prado standard-error formula; confidence was previously overstated.
- K-Ratio is normalized by observation count per the 2003 revision so values are comparable across window lengths.
- The StdDev metric's series is an expanding annualized standard deviation instead of mislabeled raw returns.
- Drawdowns over an absolute date window measure from peaks within the window, matching relative-period windows.
- Cloned accounts keep their margin configuration and no longer panic on price updates, so prediction runs see the same leverage limits as real runs.
- OCO order pairs cancel the surviving leg on brokers without native group support.
- Writing a backtest over an existing output file succeeds instead of failing after the run completes.
- Saved backtests reload benchmark gaps as missing data instead of zeros, and accounts restored from a database no longer panic when new activity is recorded.
- `RebalanceTo` in a batch no longer sells positions twice when earlier orders in the same batch already sold them.
- Fills are matched to their orders by ID, so partial fills and queued fills from earlier orders are recorded against the correct order.
- Parameter sweeps include the documented max endpoint for fractional steps and no longer hang on a zero or negative step; walk-forward splits validate their durations.
- Bayesian optimization learns from all evaluated combinations instead of only the previous batch, and failed runs no longer poison the surrogate model.
- Walk-forward duration flags such as `--test-len 6m` parse as months instead of minutes.
- Quitting the backtest progress view reports an interruption instead of crashing.
- The library browser acts on the strategy row that is highlighted; previously the cursor and the displayed list could diverge.
- Buy and sell rows in the recent-trades table are colored again.
- Intraday adjusted prices include each split and dividend's own adjustment; bars before an event were previously missing exactly that event's factor.
- Rated universes use the most recent rating on or before the query date instead of requiring an exact date match.
- Snapshot recording and replay honor the strategy's fundamental dimension, and replaying fundamentals with date-key metrics no longer errors.
- Parallel studies sharing one data provider no longer crash on concurrent index-membership lookups or corrupt each other's index cursors.
- `Downsample(Daily)` groups intraday bars by calendar day instead of treating every bar as its own period.
- Stress-test rankings omit scenarios the data does not cover instead of reporting them as flat results.
- Numerous live-broker fixes: Schwab and TradeStation token refresh no longer deadlocks, and TradeStation no longer loses its refresh token; TradeStation API paths, response decoding, and order-side mapping match the v3 API; IBKR performs its OAuth handshake and session keepalive and no longer double-counts partial fills; E*TRADE signs query parameters, tracks fill deltas, and guards credentials during rotation; Alpaca recovers fills missed during a disconnect without duplicating them and formats GTD expirations in UTC; Tradier sandbox delivers completing and repeated partial fills; Webull order placement includes the account ID; tastytrade can open and cover short positions, closes its fill stream cleanly, and dollar-amount orders too small for one share return an error everywhere instead of vanishing; VWAP fills skip missing intraday bars instead of filling at NaN.

## [0.11.0] - 2026-06-08

### Added

- A new `report` command re-renders the full summary report from a saved backtest database file.
- Strategies can move a single position to a target weight or close it without rebalancing the rest of the book.
- Strategies can react to how their orders filled and revise the batch before it is final.

### Fixed

- An intra-day order that cannot be priced at the firing moment now fails on its own instead of aborting the backtest.

### Changed

- Intra-day firings value the account at the live minute price rather than the prior close, so order sizing and margin checks use the firing-moment price.
- Intra-day backtests against a remote minute-bar source run faster.

## [0.10.4] - 2026-06-01

### Fixed

- A backtest's recorded end date now reflects the last day actually simulated rather than the requested `--end` flag. Running in the evening on a host whose clock had already rolled past midnight UTC previously stamped a future end date one day beyond the last day of real data.

## [0.10.3] - 2026-05-27

### Fixed

- Backtests no longer phantom-liquidate held positions when run before EOD data has been published. The end date is now trimmed to the most recent trading day whose 4 PM ET close has passed, with a single one-day step back if today's close has passed but the ingest is still in flight.

## [0.10.2] - 2026-05-26

### Fixed

- Strategies that fire at the market open again fill orders from the end-of-day bars rather than the intraday 1-minute (ClickHouse) source. A firing at the open was incorrectly treated as intra-day; only firings strictly between the open and close now use minute bars.

## [0.10.1] - 2026-05-26

### Fixed

- Backtests, snapshots, and studies now include the requested end date in their results. A run ending on a trading day previously stopped one trading day early, omitting that day's close.

## [0.10.0] - 2026-05-25

### Added

- Strategies can request 1-minute bar history from pvdb. Use `portfolio.MinuteBars(N)` for the last N minutes from the engine's current time, or `portfolio.DailyAtTime(timeOfDay, N)` for the same time-of-day across the last N trading days. Adjusted OHLCV is selected via new `data.AdjOpen`, `data.AdjHigh`, `data.AdjLow`, and `data.AdjVolume` metrics; split and dividend factors are applied at decode time from existing pvdb data. The new ClickHouse client is configured via `clickhouse.url` (and optionally `intraday.provider` for disambiguation) in `~/.pvdata.toml` and connects lazily.
- Strategies whose schedule cron has hour/minute components beyond the daily close (for example `"0 10,14 * * MON-FRI"`) now fire `Compute` once per timestamp per trading day. `engine.Now()` returns the precise firing instant; `engine.CurrentDate()` returns the trading-day boundary. Order fills during intra-day firings land at the next 1-minute bar's close. Daily portfolio valuation, equity curve, TWRR, and CAGR remain anchored to once-per-day snapshots.
- Accounts enforce a Reg T-style two-knob margin model. `WithMaxLeverage` sets the entry-time cap that the simulated broker uses to reject orders; `WithGrossMaintenanceLeverage` separately controls the liquidation threshold; `WithMarginModel(RegT{Initial: 0.5, Maintenance: 0.25})` packages both. Strategies can declare default values for both knobs in their `Describe()` metadata, and can read `Portfolio.GrossLeverage`, `MaxLeverage`, `GrossMaintenanceLeverage`, and `LeverageHeadroom` to size orders.
- `backtest` and `live` accept `--margin-model {regt,cash}` (default `regt`) to pick a packaged margin model, plus `--max-leverage` and `--gross-maintenance-leverage` to override either knob individually.
- `tradecron` schedules can use a new `AllHours` session that fires at the scheduled time on every trading day regardless of market hours, including early-close days. This makes off-hours schedules such as `0 20 * * *` viable, which `RegularHours` would otherwise never match.

### Changed

- The default margin model is now Reg T (50% initial / 25% maintenance), matching real US brokerage accounts. Backtests that previously relied on the implicit cash-account default (`MaxLeverage 1.0`, no leverage-driven liquidation) should pass `--margin-model cash` on the command line, declare `MaxLeverage: 1.0` in `Describe()`, or call `portfolio.WithMaxLeverage(1.0)`.
- `MarginDeficiency` takes the worst of the short-side maintenance breach and the gross maintenance leverage breach. `MaxLeverage` is an entry-time order gate only: adverse price drift above the cap no longer forces liquidation. Strategies that want a leverage-driven liquidation trigger separate from the account default should set `WithGrossMaintenanceLeverage` or `WithMarginModel` explicitly.

### Fixed

- The trade-summary "Avg Loss" (and other dollar fields) no longer render as `$--9,223,372,036,854,775,808.00` when an upstream value is non-finite or out of range; the formatter now prints `$NaN`, `$Inf`, or `$-Inf` instead.
- Transactions with non-finite `Qty`, `Price`, or `Amount` are dropped at `Account.Record` with a warning, rather than silently corrupting cash, tax-lot pricing, and trade-detail PnL. Trade aggregators (`AverageWin`, `AverageLoss`, `ProfitFactor`) also skip non-finite PnL entries when reading historical data.

## [0.9.3] - 2026-05-05

### Added

- Snapshots now report `BenchmarkTWRR`, `BenchmarkCAGR`, and the rest of the benchmark-comparable metrics (Sharpe, Sortino, MaxDrawdown, etc.) alongside their portfolio counterparts at every standard window, computed natively against the configured benchmark.
- New after-tax return metrics `AfterTaxTWRR` and `AfterTaxCAGR` reflect realized capital-gains tax (15% LTCG, 25% STCG via FIFO lot matching) directly in the equity curve, rather than approximating the impact by scaling pre-tax returns.
- Companion benchmark metrics `BenchmarkAfterTaxTWRR` and `BenchmarkAfterTaxCAGR` apply a buy-and-hold tax model (15% LTCG on a positive cumulative gain, no tax on a loss) so portfolio-vs-benchmark comparisons stay apples-to-apples after taxes.

### Changed

- Metric rows are now omitted entirely when the requested window does not span enough data, instead of being recorded as zero. This lets consumers distinguish "window too short" from a real zero return.
- The `MWRR` description states explicitly that the value is always annualized (XIRR), and that sub-annual windows produce extrapolated rates that should be interpreted with care.

### Fixed

- `CAGR` now compounds flow-adjusted sub-period returns before annualizing, the same way `TWRR` does. Previously a deposit or withdrawal mid-window was silently treated as market-driven growth, inflating or depressing the rate.

## [0.9.2] - 2026-05-04

### Fixed

- Tax-related metrics (`TaxDrag`, `TaxCostRatio`, `LTCG`, `STCG`, `QualifiedDividends`, `NonQualifiedIncome`) now honor the requested window. Previously every per-window value reported in snapshots and the metrics table was the all-history figure, making per-window after-tax returns impossible to assemble.

## [0.9.1] - 2026-05-03

### Added

- `study optimize` and `study stress-test` print a plain-text ranking table when run with `--format text`, alongside the existing `json` and `html` outputs.
- `study optimize` and `study stress-test` accept `--cash` (default `100000`) to set per-run starting cash. Both commands previously ran with $0 and silently produced uninterpretable reports.

### Fixed

- Strategy parameters now honor an explicit zero. Passing `--<flag> 0` from the command line, or selecting a preset whose `suggest` tag sets a parameter to `0`, no longer gets silently re-overwritten by the field's struct-tag default. This affected every int and float field with a non-zero default, breaking "off / disabled" presets for sector caps, score thresholds, and similar gating parameters.
- `study optimize` accepts `min:max:step` ranges on integer and float strategy flags, refuses to run with no ranges configured, applies non-swept flags as fixed values across every combination, and warns in its report when every combination produces the same score.
- `study stress-test` exposes strategy flags and applies them to every per-scenario backtest, including asset and universe fields. Previously every scenario ran with struct-zero defaults regardless of CLI flags.
- Backtests refuse to run with no starting cash unless an account or snapshot is supplied.
- Index universe members now carry full asset metadata (sector, industry, name, exchange, listing dates) when available. Constituents whose composite FIGI is missing from the assets table keep their FIGI and ticker so the strategy still trades them; the gap is logged once per index load with a count and sample tickers. Strategies that gate on classification (e.g. sector caps, financials exclusion) previously saw empty `Sector`/`Industry` for every constituent and silently misbehaved.
- `IndexUniverse.Assets` and `Constituents` now log an error when the underlying provider fails. Previously the failure was swallowed silently and strategies skipped every rebalance with no diagnostic.

## [0.9.0] - 2026-05-03

### Added

- Strategies can override single-ticker parameters from the command line.
- Backtests of recently-listed instruments can extend further into history by splicing a historical proxy ticker for pre-listing dates. Substitution uses raw prices with no leverage adjustment.

## [0.8.2] - 2026-05-02

### Fixed

- Backtests no longer liquidate every held position when the end date runs one or two trading days past the data feed.

## [0.8.1] - 2026-05-01

### Changed

- Strategies that reference economic indicators must use the `FRED:` namespace prefix (e.g. `FRED:DGS3MO`); FRED data is now sourced from the dedicated `economic_indicators` table in pvdb rather than the end-of-day asset table. The risk-free rate identifier reported by `describe` and stored in snapshots is now `FRED:DGS3MO`.

## [0.8.0] - 2026-04-24

### Added

- Snapshots now include a `positions_daily` table recording each ticker's end-of-day market value and quantity, so consumers can compute per-ticker contribution without replaying prices. `$CASH` participates as a position with an empty `figi`, and rows are emitted every trading day including zero-balance days.

### Changed

- The snapshot schema version is now `5`. Snapshots produced by earlier releases can no longer be read; re-run the backtest to regenerate.

## [0.7.7] - 2026-04-23

### Added

- The `backtest` command now accepts a `--json` flag that writes all output as JSON Lines to stdout. Each line is a self-contained object with a `type` field (`status`, `progress`, or `log`), making it straightforward to pipe backtest runs into other tools or CI pipelines without screen-scraping the interactive UI.

## [0.7.6] - 2026-04-21

### Added

- Snapshots now record a monotonic batch id on every transaction and annotation and include a new `batches` table, so tools can reconstruct the portfolio's holdings after each batch.
- The backtest risk summary now reports three Ulcer Index variants alongside the point-in-time value: average, 90th-percentile, and median of the rolling series over the full window.
- When the interactive progress bar is active, backtest logs are written to a plain-text file beside the output database (`<output-stem>.log`) instead of being buffered and dumped to stderr. The log path is printed to stderr at startup.

### Changed

- The snapshot schema version is now `4`. Snapshots produced by earlier releases can no longer be read; re-run the backtest to regenerate.

### Fixed

- The Ulcer Index now uses the double-rolling formula matching TradingView's definition: each bar's drawdown is measured against its own 14-day rolling high, then the index is the RMS of those drawdowns over the last 14 bars. The previous implementation anchored the peak to the first bar of the outer window, systematically underreporting the index for long series.

## [0.7.5] - 2026-04-18

### Fixed

- Snapshot replay no longer returns an empty screen when a `FetchFundamentalsByDateKey` call targets a reporting period that falls on a trading day (e.g. `2024-12-31`). The recorder's upsert now propagates `date_key` and `report_period` into existing rows instead of leaving them NULL on conflict.

## [0.7.4] - 2026-04-18

### Fixed

- Snapshot capture no longer fails with "no provider supports FundamentalsByDateKeyProvider" for strategies that call `Engine.FetchFundamentalsByDateKey`. The recorder now delegates the call to the wrapped provider and stores the result so replay sees the same values.

## [0.7.3] - 2026-04-18

### Added

- Strategies can cap which filings are considered available to `Engine.FetchFundamentalsByDateKey` by passing `engine.WithAsOfDate`. This lets a screen use an earlier "formation date" (e.g. March 31 fundamentals) even when the strategy rebalances later in the year.

### Fixed

- The engine-package documentation now lists `WithBenchmarkTicker`, `WithFillModel`, `WithMiddlewareConfig`, and `WithProgressCallback`; describes `SetFundamentalDimension`; and shows the correct `MarginCallHandler` signature and discovery mechanism.

## [0.7.2] - 2026-04-18

### Added

- Strategies can query a specific fundamentals reporting period with `Engine.FetchFundamentalsByDateKey`, and can read the period behind any fundamental value via the new `FundamentalsDateKey` and `FundamentalsReportPeriod` metrics. Values are encoded as Unix seconds; round-trip with `time.Unix(int64(v), 0)`.
- Snapshots capture the reporting-period metadata and configured dimension instead of NULL/`"ARQ"` placeholders, so replays match live queries.

## [0.7.1] - 2026-04-15

### Fixed

- Long backtests no longer crash near the end with an index-out-of-range panic when risk-free rate data is unavailable for recent dates.

## [0.7.0] - 2026-04-14

### Changed

- Long-horizon backtests run significantly faster. Point-in-time data lookups now binary-search the cache directly instead of rebuilding a union time axis, and the data provider fetches only the database columns each strategy requests.

### Added

- All strategy binaries accept `--cpu-profile <path>` to write a Go CPU profile for the duration of the command.
- `pvbt backtest` now renders an interactive progress bar by default when run from a terminal, showing the current and final simulation dates, percent complete, ETA, and a running count of performance measurements evaluated. Pass `--no-progress` to disable it (e.g. for CI logs).
- Strategy authors can register a progress observer on the engine via `WithProgressCallback`, which fires after each backtest step with a `ProgressEvent` containing the step index, total steps, current and bounding dates, and cumulative measurement count.
- Strategies can use `universe.USTradable` as a daily-refreshed investable universe of liquid US stocks. Membership is sourced from pv-data and filters by market cap, dollar volume, price floor, and data completeness, mirroring the criteria of Quantopian's QTradableStocksUS. This is the recommended default universe for broad US equity strategies.
- The `asset.Asset` type carries metadata from the data provider: name, asset type, exchange, sector, industry, SIC code, CIK, and listing dates. Strategies can filter by these fields directly (e.g. exclude financial-sector stocks or limit to common stock).
- Strategies can configure the fundamental data dimension (ARQ, MRQ, ARY, MRY, ART, MRT) via `SetFundamentalDimension` in `Setup`. AR dimensions use SEC filing dates for point-in-time correctness; MR dimensions include restatements and are indexed to the fiscal period. Defaults to ARQ.
- Strategy authors can mark a parameter field as test-only with `testonly:"true"`. Test-only parameters are hidden from `pvbt describe`, the TUI, CLI flags, presets, and study sweeps, and `engine.ApplyParams` rejects any attempt to set them. Tests assign test-only fields directly on the strategy struct.

### Fixed

- `--preset` silently skipped strategy fields like `RiskOn` when they had no `pvbt` tag. It now applies them.
- The strategy guide and overview examples did not compile — they called `Universe.At(ctx, date, metrics...)`, which was removed in 0.6.0.
- The strategy guide wrongly documented `Mean`, `Sum`, `Variance`, and `Std` as reducing across assets. They reduce across time and preserve the asset axis.
- Fundamental metrics (revenue, working capital, etc.) are now forward-filled onto the daily time grid. Previously, `FetchAt` returned NaN when the simulation date did not exactly match a filing date, and `Fetch` returned sparse data with NaN gaps between quarterly filings.
- `FetchAt` for fundamental metrics now returns forward-filled values when the requested date falls on a weekend or holiday. Previously the response was empty, causing strategies that rebalance on a calendar date (e.g. March 31 for Q1 data) to silently skip the step in years where that date was not a trading day.

## [0.6.0] - 2026-04-06

### Added

- Schedules support `@daily`, `@quarterbegin`, and `@quarterend` directives for daily and quarterly trading schedules.
- Strategies can use `universe.SP500` and `universe.Nasdaq100` to trade against historical index membership sourced from pv-data. Index weight data is available via `Constituents()` on the index universe.
- Users can now trade live through Webull accounts.
- Users can now trade live through E*TRADE (Morgan Stanley) accounts.
- Users can now trade through TradeStation using OAuth 2.0 authentication, with support for all order types, all time-in-force durations, and native OCO/bracket order groups.
- Mean reversion signals: Z-Score, Hurst exponent (R/S and DFA variants), and pairs trading signals (PairsResidual, PairsRatio) for identifying stretched conditions and pair relationships (#27)

### Changed

- **Breaking:** `IndexProvider.IndexMembers` now returns `([]asset.Asset, []IndexConstituent, error)` instead of `([]asset.Asset, error)`. Implementors must return both the asset list and the constituent list with weights.
- **Breaking:** `Universe.Prefetch` has been removed. Data providers now pre-fetch internally.
- **Breaking:** `Universe.At` no longer accepts a date parameter; it always uses the current simulation date. Update strategy code from `u.At(ctx, date, metrics...)` to `u.At(ctx, metrics...)`.
- **Breaking:** `universe.SP500` and `universe.Nasdaq100` now use pv-data canonical names (`"sp500"`, `"ndx100"`) instead of `"SP500"` and `"NASDAQ100"`.
- **Breaking:** `Portfolio.Holdings` now returns `map[asset.Asset]float64` instead of taking a callback. Update strategy code from `port.Holdings(func(a asset.Asset, qty float64) { ... })` to `for a, qty := range port.Holdings() { ... }`.
- **Breaking:** `Portfolio` interface now includes a `View(start, end time.Time) Portfolio` method that returns a date-restricted view. Custom `Portfolio` implementations must add this method.
- **Breaking:** Optimization objectives are now specified with `portfolio.Rankable` values (e.g. `portfolio.Sharpe`) instead of the deleted `study.Metric` enum.
- Optimization reports show real equity curves for the top 10 parameter combinations.

### Fixed

- Database NULL values for metrics like EV/EBIT now appear as NaN instead of 0 in DataFrames.
- KFold cross-validation in-sample scores now correctly exclude the test fold, producing accurate overfitting diagnostics.
- Parameter sweeps with fractional step sizes no longer skip the final value due to floating-point drift.
- Backtests with rated universes run up to 17x faster because universe membership queries no longer scan the full ratings history on every step.
- Broker price data is now fetched once per batch instead of once per order, and the MarketImpact fill adjuster correctly receives volume data.
- Housekeeping data fetches (dividends, splits, margin prices, equity recording) are now batched into a single query per step instead of three separate queries.
- Snapshots no longer produce empty ratings tables; strategies using rated universes now run correctly against snapshot data.

## [0.5.0] - 2026-03-25

### Added

- Strategies can use five new built-in signals: RSI, MACD, Bollinger Bands, moving average crossover, and ATR.
- DataFrames support exponential moving averages via `Rolling(n).EMA()`.
- Strategy authors can configure fill models on the simulated broker for more realistic backtesting (VWAP, spread-aware, market impact, slippage), composable via `WithFillModel`.
- Users can configure risk management rules and tax optimization through a TOML config file (`pvbt.toml`) and `--risk-profile`/`--tax` CLI flags, without modifying strategy code.
- The `pvbt config` command displays the resolved middleware configuration after merging config file, profile defaults, and CLI flag overrides.
- Users can now trade through Tradier with support for market, limit, stop, and stop-limit orders, OCO and bracket groups, and real-time fill streaming.
- Users can now trade through Interactive Brokers using either OAuth or the Client Portal Gateway for authentication.
- The new `study optimize` command searches for the best strategy parameters using grid, random, or Bayesian search with out-of-sample validation. Validation schemes include simple train/test splits, k-fold cross-validation, walk-forward analysis, and scenario-based leave-N-out using the shared historical scenario library.
- Strategy parameter flags accept range syntax (`--lookback=3:24:1`) to define sweep ranges directly from the command line.
- Named historical scenarios are now available to all study types, not just stress tests.
- The `pvbt library` TUI shows strategy descriptions and GitHub README content rendered with styled markdown, and supports searching strategies by name or description.
- Strategies can be uninstalled from the library TUI with inline confirmation.
- Backtests automatically liquidate positions in delisted assets at the last known price instead of silently holding them with stale data.
- Strategies can identify overbought/oversold conditions with new Stochastic Oscillator (fast and slow), Williams %R, CCI, Keltner Channel, and Donchian Channel signals and adapt position sizing and stops to current market volatility.
- Volume signals (OBV, VWMA, Accumulation/Distribution, Chaikin Money Flow, and Money Flow Index) confirm price moves and detect accumulation/distribution patterns.

### Changed

- **Breaking:** Transaction type constants (`BuyTransaction`, `SellTransaction`, etc.) moved from the `portfolio` package to `asset`.
- The `pvbt discover`, `pvbt list`, and `pvbt remove` commands are replaced by `pvbt library`, with `list` and `remove` as subcommands.
- `broker.IsTransient` is renamed to `broker.IsRetryableError` and a new `broker.ErrRateLimited` sentinel error is available for all brokers.

### Fixed

- `DataFrame.Assets()` deduplicates when the same asset is passed more than once.
- TWRR now correctly eliminates the effect of deposits and withdrawals instead of counting them as investment returns.

## [0.4.0] - 2026-03-22

### Added

- Live trading now supports two new brokers: Alpaca and Charles Schwab.
- The new `study` command runs a strategy across multiple configurations and produces a combined analysis. Parameter sweeps vary lookback periods, universe composition, presets, or any other strategy parameter.
- The first built-in study is `study stress-test`, which evaluates a strategy against 17 named historical crises from the 1973 oil embargo through the 2023 regional banking crisis.
- The new `study monte-carlo` study tests whether a strategy's performance is skill or luck by comparing it against thousands of randomized alternatives.

### Changed

- Backtests run approximately 9x faster and use 14x less memory.
- **Breaking:** `NewDataFrame` accepts per-column slices instead of a single combined slice.

### Fixed

- Benchmark-relative metrics no longer crash when portfolio and benchmark return series contain NaN values at different positions.

## [0.3.0] - 2026-03-21

### Added

- The engine validates historical data coverage before a backtest begins, rejecting or adjusting runs when warmup data is insufficient.
- New portfolio weighting methods: inverse volatility, market capitalization, and risk parity.
- Strategies can compute Pearson correlation between asset pairs to inform diversification and pair-trading decisions.
- Weighting functions automatically fetch the additional data they need (e.g., market cap).
- The `describe` command displays strategy name, schedule, parameters, and presets; `--json` produces machine-readable output.
- The `--preset` flag selects a named parameter preset; the `--benchmark` flag sets the benchmark from the command line.
- Portfolio middleware intercepts orders between strategy and broker for risk management, slippage modeling, and tax optimization without changing strategy code.
- Built-in risk middleware enforces position size caps, drawdown circuit breakers, and position count limits. Pre-built profiles (`risk.Conservative`, `risk.Moderate`, `risk.Aggressive`) bundle common configurations.
- Tax optimization middleware harvests losses, tracks wash sales with IRS-compliant basis adjustment, and swaps to correlated substitutes. Lot selection is configurable via `WithDefaultLotSelection` or per-order via `WithLotSelection`.
- New tax drag metric shows how much of a strategy's return is lost to trading-related taxes.
- Strategy authors can compose multiple strategies into a single portfolio-of-strategies that allocates capital across them with configurable weights.
- Per-trade MFE and MAE tracking shows how much further each position could have run and how deep it went against you.
- Live trading via tastytrade with WebSocket fill streaming and sandbox mode for paper trading.
- Bracket and OCO order groups let strategies submit linked exit orders that activate or cancel automatically.
- Bracket and OCO orders fill within the same bar during backtests when high/low data shows the trigger price was reached.
- Short selling with proper cost basis tracking, margin accounting (Reg T defaults), borrow fees, and dividend obligations.
- Margin call handling via the optional `MarginCallHandler` interface, with automatic proportional liquidation as the default.
- Stock splits adjust position quantities and tax lot prices automatically.
- `RebalanceTo` accepts negative weights for short allocations; `GrossExposureLimit` and `NetExposureLimit` middleware bound overall leverage.
- Per-side trade metrics: `ShortWinRate`, `LongWinRate`, `ShortProfitFactor`, `LongProfitFactor`.

### Changed

- **Breaking:** `engine.DescribeStrategy` takes a `Strategy` instead of an `*Engine`.
- **Breaking:** Strategies declare their schedule in `Describe()` instead of calling `eng.Schedule()` during `Setup`.
- **Breaking:** Benchmark is set via the `--benchmark` flag instead of `eng.SetBenchmark()`.
- **Breaking:** `Strategy.Compute` receives a `*portfolio.Batch`; orders and annotations go to the batch instead of the portfolio directly.
- **Breaking:** `Portfolio` is read-only; `RebalanceTo`, `Order`, and `Annotate` move to `Batch`.
- **Breaking:** `PortfolioSnapshot` gains `TradeDetails()`, `Excursions()`, and `ShortLots()` methods.
- **Breaking:** `TradeDetail` and `TradeMetrics` gain new fields; positional struct literals will not compile.
- **Breaking:** `Record()` now creates short tax lots when a sell exceeds the long position.
- **Breaking:** Engine housekeeping order changed to fills-then-splits-then-dividends.
- **Breaking:** The simulated broker rejects short sells that violate initial margin requirements.
- **Breaking:** `universe.DataSource` becomes a type alias for `data.DataSource`.
- **Breaking:** `Annotation.Timestamp` changes from `int64` to `time.Time`.
- **Breaking:** Fills are delivered through a buffered channel (`Fills()`) instead of returned from `Submit`.

## [0.2.0] - 2026-03-17

### Added

- Rich terminal backtest report with performance chart, returns tables, risk metrics, drawdowns, and trade log.
- Ticker symbols provided via CLI flags are uppercased automatically.
- Benchmark targeting via the `.Benchmark()` query builder method.
- Portable SQLite snapshots capture backtest data access for reproducible offline testing.
- Index-based universes let strategies filter by index membership.
- New metrics: ForwardPE, PEG, PriceToCashFlow, Beta, and `RiskAdjustedPct(n)`.
- DataFrames from engine Fetch and FetchAt include the cumulative risk-free rate for computing excess returns.

### Changed

- DGS3MO (3-month Treasury yield) is now the system risk-free rate for all performance metrics.
- Annualization factor computed from actual observation frequency instead of hardcoding 252 or 12.
- Daily equity recorded on every trading day regardless of strategy schedule.
- Jensen's alpha computed from mean periodic excess returns instead of total cumulative returns.
- Treynor ratio annualized using CAGR instead of total returns.
- Withdrawal rates computed from actual return path instead of Monte Carlo bootstrap.

### Removed

- `engine.RiskFreeAsset()` -- the engine now uses DGS3MO automatically.

### Fixed

- Backtests skip non-trading days like Good Friday using market holidays from the database.
- `--start`, `--end`, and other CLI flags are honored on backtest, snapshot, and explore subcommands.
- `@monthend`, `@weekend`, and `@close` schedules fire at the actual close time on early-close days.
- `Months(N)` lookback snaps to month boundaries so monthly downsample yields exactly N rows.
- CLI flag overrides for strategy universe fields are applied instead of silently using defaults.

## [0.1.0] - 2026-03-14

### Added

- Backtest and live-trade strategies using the same code for both modes.
- Interactive terminal UI for exploring backtest results.
- 30+ built-in performance metrics covering risk-adjusted returns, drawdowns, capture ratios, trade round-trips, tax impact, and withdrawal sustainability.
- Built-in signals (momentum, volatility, earnings yield), asset selectors, weighting schemes, and universe filters.
- Preview upcoming trades before the next scheduled trade date.
- Annotate portfolio decisions with justifications for audit trails.
- Save and reload complete backtest results between sessions.

[unreleased]: https://github.com/penny-vault/pvbt/compare/v0.15.1...HEAD
[0.16.0]: https://github.com/penny-vault/pvbt/compare/v0.15.1...v0.16.0
[0.15.1]: https://github.com/penny-vault/pvbt/compare/v0.15.0...v0.15.1
[0.15.0]: https://github.com/penny-vault/pvbt/compare/v0.14.1...v0.15.0
[0.14.1]: https://github.com/penny-vault/pvbt/compare/v0.14.0...v0.14.1
[0.14.0]: https://github.com/penny-vault/pvbt/compare/v0.13.0...v0.14.0
[0.13.0]: https://github.com/penny-vault/pvbt/compare/v0.12.3...v0.13.0
[0.12.3]: https://github.com/penny-vault/pvbt/compare/v0.12.2...v0.12.3
[0.12.2]: https://github.com/penny-vault/pvbt/compare/v0.12.1...v0.12.2
[0.12.1]: https://github.com/penny-vault/pvbt/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/penny-vault/pvbt/compare/v0.11.1...v0.12.0
[0.11.1]: https://github.com/penny-vault/pvbt/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/penny-vault/pvbt/compare/v0.10.4...v0.11.0
[0.10.4]: https://github.com/penny-vault/pvbt/compare/v0.10.3...v0.10.4
[0.10.3]: https://github.com/penny-vault/pvbt/compare/v0.10.2...v0.10.3
[0.10.2]: https://github.com/penny-vault/pvbt/compare/v0.10.1...v0.10.2
[0.10.1]: https://github.com/penny-vault/pvbt/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/penny-vault/pvbt/compare/v0.9.3...v0.10.0
[0.9.3]: https://github.com/penny-vault/pvbt/compare/v0.9.2...v0.9.3
[0.9.2]: https://github.com/penny-vault/pvbt/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/penny-vault/pvbt/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/penny-vault/pvbt/compare/v0.8.2...v0.9.0
[0.8.2]: https://github.com/penny-vault/pvbt/compare/v0.8.1...v0.8.2
[0.8.1]: https://github.com/penny-vault/pvbt/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/penny-vault/pvbt/compare/v0.7.7...v0.8.0
[0.7.7]: https://github.com/penny-vault/pvbt/compare/v0.7.6...v0.7.7
[0.7.6]: https://github.com/penny-vault/pvbt/compare/v0.7.5...v0.7.6
[0.7.5]: https://github.com/penny-vault/pvbt/compare/v0.7.4...v0.7.5
[0.7.4]: https://github.com/penny-vault/pvbt/compare/v0.7.3...v0.7.4
[0.7.3]: https://github.com/penny-vault/pvbt/compare/v0.7.2...v0.7.3
[0.7.2]: https://github.com/penny-vault/pvbt/compare/v0.7.1...v0.7.2
[0.7.1]: https://github.com/penny-vault/pvbt/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/penny-vault/pvbt/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/penny-vault/pvbt/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/penny-vault/pvbt/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/penny-vault/pvbt/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/penny-vault/pvbt/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/penny-vault/pvbt/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/penny-vault/pvbt/releases/tag/v0.1.0
