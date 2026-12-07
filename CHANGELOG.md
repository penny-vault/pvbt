# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.16.1] - 2026-12-07

### Added

- Strategies can name a security by its FIGI, so a ticker that changed hands always means the same company.

### Fixed

- Backtests no longer crash when a security lists after the backtest starts.
- Predicted trades are no longer missing, and they no longer use prices from after the backtest ends.

## [0.16.0] - 2026-12-06

### Added

- Backtest results include the target weights the strategy asked for on each trade, including the next predicted trade.

## [0.15.1] - 2026-12-06

### Fixed

- Strategies no longer trade the wrong security when a ticker has been reused by another company.

## [0.15.0] - 2026-12-06

### Added

- Strategies can trade every listed security, not just an index.
- Strategies can use split- and dividend-adjusted open, high and low prices.
- Backtests can charge SEC and FINRA fees on sales.
- Backtests can model slippage, spreads and market impact.
- Backtests show progress when their output goes to a file.

### Changed

- Backtests charge SEC and FINRA fees by default, so results are slightly more realistic. Pass `--fee-model none` for the old behavior.
- Backtests with many positions run faster.

### Fixed

- Indicators no longer break on days with missing prices, such as trading halts.
- Predicted holdings add up to 100% when the portfolio holds shorts.
- Saved backtest reports show the correct final value, trade summary and benchmark.
- The monthly returns table includes the first month.
- Rebalances reach their target weights instead of having buys rejected.

## [0.14.1] - 2026-12-04

### Fixed

- Backtests that use intraday prices work again.

## [0.14.0] - 2026-12-03

### Added

- Strategies can trade on specific dates outside their regular schedule, such as the day a security starts trading.

### Changed

- Backtests start on the first trading day on or after the requested start date.

### Fixed

- Live trading no longer crashes at startup.

## [0.13.0] - 2026-12-02

### Added

- Strategies can take weighted lists of assets as parameters, and limit parameters to allowed values or ranges.

### Fixed

- Studies and multi-strategy portfolios apply presets and overrides to every parameter.

## [0.12.3] - 2026-12-02

### Security

- Fixed known vulnerabilities in third-party dependencies.

## [0.12.2] - 2026-07-14

### Added

- Predicted trades include the strategy's notes explaining them.

## [0.12.1] - 2026-07-14

### Changed

- Updated third-party dependencies.

## [0.12.0] - 2026-07-14

### Added

- Every backtest predicts the trades for the next trade date.

## [0.11.1] - 2026-07-02

### Fixed

- Schedules fire at the right times in every timezone.
- Intraday strategies no longer see the day's closing price before the close.
- Risk and tax controls behave as documented.
- Technical indicators give correct values.
- Performance metrics no longer count deposits and withdrawals as returns.
- Parameter optimization explores ranges correctly.
- Large rebalances no longer hang.
- Many fixes to live trading with Schwab, TradeStation, Interactive Brokers, E*TRADE, Alpaca, Tradier, Webull and tastytrade.

## [0.11.0] - 2026-06-08

### Added

- The `report` command shows the report for a saved backtest.
- Strategies can adjust or close one position without rebalancing everything.
- Strategies can respond to how their orders filled.

### Changed

- Intraday backtests use live minute prices for sizing orders, and run faster.

### Fixed

- An intraday order that cannot be priced no longer stops the backtest.

## [0.10.4] - 2026-06-01

### Fixed

- Backtests report the correct end date.

## [0.10.3] - 2026-05-27

### Fixed

- Backtests run before the day's closing prices are available no longer sell every position.

## [0.10.2] - 2026-05-26

### Fixed

- Strategies that trade at the market open fill at the right prices again.

## [0.10.1] - 2026-05-26

### Fixed

- Backtests include their last day.

## [0.10.0] - 2026-05-25

### Added

- Strategies can trade several times a day using minute prices.
- Backtests model margin accounts, with configurable leverage limits.
- Schedules can fire outside market hours.

### Changed

- Backtests use a margin account by default. Pass `--margin-model cash` for the old behavior.

### Fixed

- Reports no longer show nonsense dollar amounts.

## [0.9.3] - 2026-05-05

### Added

- Every metric is also reported for the benchmark.
- After-tax returns are reported for the portfolio and the benchmark.

### Changed

- Metrics are left out when there is too little data instead of shown as zero.

### Fixed

- CAGR no longer counts deposits and withdrawals as growth.

## [0.9.2] - 2026-05-04

### Fixed

- Tax metrics report the requested period instead of all history.

## [0.9.1] - 2026-05-03

### Added

- Optimization and stress-test results can be printed as text, and their starting cash can be set.

### Fixed

- Parameters set to zero stay zero.
- Optimization and stress tests use the strategy's settings.
- Strategies filtering stocks by sector or industry work with index universes.

## [0.9.0] - 2026-05-03

### Added

- Backtests of recently listed funds can extend further back by substituting a similar older fund.

## [0.8.2] - 2026-05-02

### Fixed

- Backtests ending after the latest available prices no longer sell every position.

## [0.8.1] - 2026-05-01

### Changed

- Economic indicators are named with a `FRED:` prefix, such as `FRED:DGS3MO`.

## [0.8.0] - 2026-04-24

### Added

- Backtest results include each position's daily value.

## [0.7.7] - 2026-04-23

### Added

- Backtests can write their output as JSON for other tools.

## [0.7.6] - 2026-04-21

### Added

- Backtest results show holdings after each trade.
- The risk summary includes more Ulcer Index measures.

### Fixed

- The Ulcer Index matches the standard definition.

## [0.7.5] - 2026-04-18

### Fixed

- Replayed backtests return the same fundamentals as the original run.

## [0.7.4] - 2026-04-18

### Fixed

- Backtests of strategies that screen on fundamentals can be saved for replay.

## [0.7.3] - 2026-04-18

### Added

- Strategies can screen on fundamentals as of an earlier date.

## [0.7.2] - 2026-04-18

### Added

- Strategies can use fundamentals from a specific reporting period.

## [0.7.1] - 2026-04-15

### Fixed

- Long backtests no longer crash near the end.

## [0.7.0] - 2026-04-14

### Added

- Backtests show a progress bar.
- Strategies can use a universe of liquid US stocks.
- Strategies can filter assets by sector, industry, type and exchange.
- Strategies can choose which fundamentals they see, as reported or as restated.

### Changed

- Long backtests run much faster.

### Fixed

- Presets apply to every parameter.
- Fundamentals are available on every day, not only on filing dates.

## [0.6.0] - 2026-04-06

### Added

- Daily and quarterly schedules.
- S&P 500 and Nasdaq 100 universes with historical membership.
- Live trading with Webull, E*TRADE and TradeStation.
- Mean reversion and pairs trading signals.

### Changed

- **Breaking:** Several strategy APIs changed: `Universe.At` no longer takes a date, `Portfolio.Holdings` returns a map, and index names are `"sp500"` and `"ndx100"`.
- Backtests run faster.

### Fixed

- Missing values appear as NaN instead of 0.
- Cross-validation and parameter sweeps give correct results.

## [0.5.0] - 2026-03-25

### Added

- Many new technical indicators, including RSI, MACD, Bollinger Bands and volume signals.
- Realistic fills with slippage, spreads and market impact.
- Risk and tax controls configurable without changing the strategy.
- Live trading with Tradier and Interactive Brokers.
- Parameter optimization with out-of-sample validation.
- The `pvbt library` browser for finding, reading about and removing strategies.
- Backtests sell positions in delisted securities.

### Changed

- **Breaking:** Transaction types moved from the `portfolio` package to `asset`.
- `pvbt library` replaces `discover`, `list` and `remove`.

### Fixed

- Returns no longer count deposits and withdrawals.

## [0.4.0] - 2026-03-22

### Added

- Live trading with Alpaca and Charles Schwab.
- Studies that run a strategy many ways, including historical crisis stress tests and Monte Carlo tests.

### Changed

- Backtests run about 9x faster and use 14x less memory.
- **Breaking:** `NewDataFrame` takes one slice per column.

## [0.3.0] - 2026-03-21

### Added

- New weighting methods: inverse volatility, market cap and risk parity.
- The `describe` command and the `--preset` and `--benchmark` flags.
- Risk controls and tax-loss harvesting that work with any strategy.
- Portfolios of strategies.
- Live trading with tastytrade.
- Bracket and OCO orders.
- Short selling with margin.

### Changed

- **Breaking:** Strategies place orders through a batch, declare their schedule in `Describe()`, and get the benchmark from `--benchmark`.

## [0.2.0] - 2026-03-17

### Added

- A terminal backtest report.
- Saved snapshots for testing strategies offline.
- Index-based universes.
- New metrics: ForwardPE, PEG, PriceToCashFlow and Beta.

### Changed

- Metrics use the 3-month Treasury yield as the risk-free rate.

### Fixed

- Backtests skip market holidays.
- Command-line flags work on every command.

## [0.1.0] - 2026-03-14

### Added

- Backtest and live trade strategies with the same code.
- An interactive terminal view of backtest results.
- 30+ performance metrics.
- Built-in signals, weighting and universes.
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
