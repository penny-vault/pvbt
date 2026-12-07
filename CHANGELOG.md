# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.16.1] - 2026-12-07

### Added

- Strategies can name a security by composite FIGI, alone or as `TICKER@FIGI`, anywhere a ticker is accepted.

### Fixed

- A backtest no longer crashes when a security it names lists after the run starts. A bare ticker resolves to the last security to hold it during the run.
- Predicted trades fill at the last backtest close and no longer see data from after the backtest ends.

## [0.16.0] - 2026-12-06

### Added

- The account records the target weights each batch asks for, and backtest output files store them (schema version 10).

## [0.15.1] - 2026-12-06

### Fixed

- A reused ticker resolves to the security that held it during the backtest instead of a different security with no data.

## [0.15.0] - 2026-12-06

### Added

- Strategies can use an active-assets universe of every instrument listed on the simulation date.
- Daily `AdjOpen`, `AdjHigh` and `AdjLow` prices are available from pv-data.
- `signal.ATR` can compute from adjusted prices.
- The simulated broker can charge SEC and FINRA fees on sales, and transactions record fees (schema version 9).
- `pvbt backtest` has flags to choose the fill model, slippage, spread and market impact.
- `pvbt backtest` logs progress lines when its output is not a terminal.

### Changed

- `pvbt backtest` charges SEC and FINRA fees by default. Pass `--fee-model none` for the old behavior.
- Rebalancing large portfolios and loading end-of-day prices are faster.

### Fixed

- `signal.ATR` and `signal.KeltnerChannels` skip bars with missing prices instead of returning NaN.
- Predicted holdings weights add up to 100% when the portfolio holds shorts.
- Reports from saved backtests show the final portfolio value, the trade summary and the benchmark actually used.
- The monthly returns table includes the first month of a run.
- Rebalances no longer overshoot target weights or have buys rejected by the leverage cap, which now applies to the whole batch.

## [0.14.1] - 2026-12-04

### Changed

- Intraday bars load whether pv-data stores them as floating-point numbers or decimals.

## [0.14.0] - 2026-12-03

### Added

- Strategies can trade on one-off days with `ScheduleOnce` and `ScheduleOnFirstTrade`, and look up `FirstTradeDate`.

### Changed

- Backtests begin on the first trading day on or after the requested start date.

### Fixed

- Live trading no longer crashes at startup.

## [0.13.0] - 2026-12-02

### Added

- Strategies can take weighted asset lists, restrict parameters with `choices`, `min` and `max` tags, and define their own parameter types.

### Fixed

- Studies and child strategies apply presets and overrides to all parameters, and universe flags work without a default.

## [0.12.3] - 2026-12-02

### Security

- Updated dependencies fix known vulnerabilities.

## [0.12.2] - 2026-07-14

### Added

- Predictions capture the strategy's annotations (schema version 7).

## [0.12.1] - 2026-07-14

### Changed

- Updated all dependencies.

## [0.12.0] - 2026-07-14

### Added

- Every backtest predicts the trades for the next scheduled trade date and stores them in the output file (schema version 6).

## [0.11.1] - 2026-07-02

### Fixed

- Schedules fire at the right times in every timezone, including `@monthbegin`, `@quarterbegin` and intraday schedules in live mode.
- Intraday strategies no longer see the current day's close before it prints.
- Risk middleware (drawdown breaker, position count, volatility scaler) and tax lot handling behave as documented.
- Technical indicators fetch enough history and use their standard formulas.
- Performance metrics no longer count deposits and withdrawals as returns, and windowed metrics use only their window.
- Studies sweep parameter ranges correctly, and Bayesian optimization learns from every run.
- Large batches no longer deadlock, and fills match their orders.
- Many live-broker fixes for Schwab, TradeStation, IBKR, E*TRADE, Alpaca, Tradier, Webull and tastytrade.

## [0.11.0] - 2026-06-08

### Added

- The `report` command re-renders a saved backtest.
- Strategies can set or close a single position without rebalancing, and react to fills before a batch is final.

### Changed

- Intraday firings value the account at the live minute price, and intraday backtests run faster.

### Fixed

- An intraday order that cannot be priced fails on its own instead of aborting the backtest.

## [0.10.4] - 2026-06-01

### Fixed

- A backtest's recorded end date is the last day actually simulated.

## [0.10.3] - 2026-05-27

### Fixed

- Backtests run before end-of-day data is published no longer liquidate positions.

## [0.10.2] - 2026-05-26

### Fixed

- Strategies that fire at the market open fill from end-of-day bars again.

## [0.10.1] - 2026-05-26

### Fixed

- Backtests, snapshots and studies include the requested end date.

## [0.10.0] - 2026-05-25

### Added

- Strategies can use 1-minute bars and fire several times a day.
- Accounts enforce a Reg T margin model, configurable with `--margin-model`, `--max-leverage` and `--gross-maintenance-leverage`.
- Schedules can fire outside market hours with the `AllHours` session.

### Changed

- The default margin model is Reg T. Pass `--margin-model cash` for the old behavior.
- Exceeding `MaxLeverage` through price moves no longer forces liquidation.

### Fixed

- Reports no longer show huge negative dollar values, and transactions with non-finite values are dropped.

## [0.9.3] - 2026-05-05

### Added

- Snapshots report benchmark versions of every metric.
- After-tax TWRR and CAGR are available for the portfolio and the benchmark.

### Changed

- Metrics are omitted when the window has too little data, instead of reported as zero.

### Fixed

- `CAGR` no longer counts deposits and withdrawals as growth.

## [0.9.2] - 2026-05-04

### Fixed

- Tax metrics honor the requested window.

## [0.9.1] - 2026-05-03

### Added

- `study optimize` and `study stress-test` support `--format text` and `--cash`.

### Fixed

- Parameters set to zero keep that value instead of the default.
- `study optimize` and `study stress-test` apply strategy flags and ranges correctly.
- Backtests refuse to run with no starting cash.
- Index universe members carry full asset metadata, and provider errors are logged.

## [0.9.0] - 2026-05-03

### Added

- Single-ticker parameters can be overridden from the command line.
- Splice universes extend backtests of recent tickers with a historical proxy.

## [0.8.2] - 2026-05-02

### Fixed

- Backtests ending past the data no longer liquidate every position.

## [0.8.1] - 2026-05-01

### Changed

- Economic indicators use the `FRED:` prefix, such as `FRED:DGS3MO`.

## [0.8.0] - 2026-04-24

### Added

- Snapshots record each position's daily value and quantity (schema version 5).

## [0.7.7] - 2026-04-23

### Added

- `backtest --json` writes output as JSON Lines.

## [0.7.6] - 2026-04-21

### Added

- Snapshots record batches (schema version 4).
- The risk summary reports average, 90th-percentile and median Ulcer Index.
- Logs go to a file beside the output database while the progress bar is shown.

### Fixed

- The Ulcer Index matches TradingView's definition.

## [0.7.5] - 2026-04-18

### Fixed

- Snapshot replay returns fundamentals for periods ending on a trading day.

## [0.7.4] - 2026-04-18

### Fixed

- Snapshots capture `FetchFundamentalsByDateKey` calls.

## [0.7.3] - 2026-04-18

### Added

- `engine.WithAsOfDate` limits which filings `FetchFundamentalsByDateKey` sees.

## [0.7.2] - 2026-04-18

### Added

- Strategies can fetch fundamentals for a specific reporting period.

## [0.7.1] - 2026-04-15

### Fixed

- Long backtests no longer crash when recent risk-free data is missing.

## [0.7.0] - 2026-04-14

### Added

- Strategy binaries accept `--cpu-profile`.
- `pvbt backtest` shows a progress bar, and strategies can observe progress with `WithProgressCallback`.
- Strategies can use the `universe.USTradable` universe of liquid US stocks.
- Assets carry metadata such as name, type, exchange, sector and listing dates.
- Strategies can choose the fundamental data dimension with `SetFundamentalDimension`.
- Parameters can be marked test-only.

### Changed

- Long backtests run significantly faster.

### Fixed

- `--preset` applies to fields without a `pvbt` tag.
- Fundamentals are forward-filled between filings and on non-trading days.

## [0.6.0] - 2026-04-06

### Added

- Schedules support `@daily`, `@quarterbegin` and `@quarterend`.
- Strategies can use S&P 500 and Nasdaq 100 universes with historical membership.
- Live trading through Webull, E*TRADE and TradeStation.
- Mean reversion signals: Z-Score, Hurst exponent and pairs trading signals.

### Changed

- **Breaking:** `IndexProvider.IndexMembers` also returns constituent weights.
- **Breaking:** `Universe.Prefetch` is removed.
- **Breaking:** `Universe.At` no longer takes a date.
- **Breaking:** Index names are `"sp500"` and `"ndx100"`.
- **Breaking:** `Portfolio.Holdings` returns a map.
- **Breaking:** `Portfolio` has a `View(start, end)` method.
- **Breaking:** Optimization objectives use `portfolio.Rankable` values.
- Optimization reports show equity curves for the top 10 combinations.
- Backtests with rated universes and broker fills run faster.

### Fixed

- Missing database values appear as NaN instead of 0.
- K-fold cross-validation excludes the test fold from in-sample scores.
- Fractional parameter sweeps include the final value.
- Snapshots include ratings.

## [0.5.0] - 2026-03-25

### Added

- New signals: RSI, MACD, Bollinger Bands, moving average crossover, ATR, Stochastic, Williams %R, CCI, Keltner, Donchian and volume signals.
- DataFrames support exponential moving averages.
- Fill models for the simulated broker: VWAP, spread, market impact and slippage.
- Risk and tax middleware can be configured with `pvbt.toml`, `--risk-profile` and `--tax`, and shown with `pvbt config`.
- Live trading through Tradier and Interactive Brokers.
- `study optimize` searches for the best parameters, and parameter flags accept ranges.
- The `pvbt library` TUI shows strategy descriptions, supports search and can uninstall strategies.
- Backtests liquidate positions in delisted assets.

### Changed

- **Breaking:** Transaction type constants moved from `portfolio` to `asset`.
- `pvbt library` replaces `discover`, `list` and `remove`.
- `broker.IsTransient` is renamed `broker.IsRetryableError`.

### Fixed

- `DataFrame.Assets()` removes duplicates.
- TWRR no longer counts deposits and withdrawals as returns.

## [0.4.0] - 2026-03-22

### Added

- Live trading through Alpaca and Charles Schwab.
- The `study` command, with stress-test and Monte Carlo studies.

### Changed

- Backtests run about 9x faster and use 14x less memory.
- **Breaking:** `NewDataFrame` takes one slice per column.

### Fixed

- Benchmark-relative metrics no longer crash on NaN values.

## [0.3.0] - 2026-03-21

### Added

- Backtests check warmup data before starting.
- Inverse volatility, market cap and risk parity weighting, and asset correlation.
- The `describe` command and the `--preset` and `--benchmark` flags.
- Risk and tax middleware, with pre-built risk profiles.
- Strategies can combine other strategies into one portfolio.
- Trades record their maximum favorable and adverse excursions.
- Live trading through tastytrade.
- Bracket and OCO orders.
- Short selling with margin, borrow fees and stock splits.

### Changed

- **Breaking:** `engine.DescribeStrategy` takes a `Strategy`.
- **Breaking:** Strategies declare their schedule in `Describe()` and the benchmark comes from `--benchmark`.
- **Breaking:** `Compute` receives a `*portfolio.Batch` for orders and annotations, and `Portfolio` is read-only.
- **Breaking:** `PortfolioSnapshot`, `TradeDetail` and `TradeMetrics` have new members.
- **Breaking:** The broker rejects short sales that violate initial margin, and fills arrive on a channel.
- **Breaking:** `universe.DataSource` is an alias for `data.DataSource`, and `Annotation.Timestamp` is a `time.Time`.

## [0.2.0] - 2026-03-17

### Added

- A terminal backtest report.
- Portable SQLite snapshots for offline testing.
- Index-based universes.
- New metrics: ForwardPE, PEG, PriceToCashFlow, Beta and `RiskAdjustedPct`.

### Changed

- DGS3MO is the risk-free rate for all metrics.
- Metrics use the data's actual frequency and corrected formulas for alpha, Treynor and withdrawal rates.

### Removed

- `engine.RiskFreeAsset()`.

### Fixed

- Backtests skip market holidays, and schedules respect early closes.
- CLI flags are honored on every subcommand.

## [0.1.0] - 2026-03-14

### Added

- Backtest and live trade strategies with the same code.
- An interactive terminal UI for backtest results.
- 30+ performance metrics.
- Built-in signals, selectors, weighting and universe filters.
- Trade previews, annotations and saved backtests.

[unreleased]: https://github.com/penny-vault/pvbt/compare/v0.16.1...HEAD
[0.16.1]: https://github.com/penny-vault/pvbt/compare/v0.16.0...v0.16.1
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
