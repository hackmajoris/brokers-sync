# ROI vs Benchmarks

## Overview
- Answer "what would my money be worth if every deposit had gone into an index instead?" for S&P 500 (`^GSPC`), Nasdaq (`^IXIC`) and VWCE (`VWCE.DE`).
- Idea ported from hackmajoris/wealth-me (`pkg/benchmarks`, `web/src/lib/benchmarks.ts`), adapted to brokers-sync's per-transaction data: daily replay on exact flow dates instead of wealth-me's monthly mid-month approximation.
- Shown on the Overview tab as one card per index (index value now vs the existing "Total Amount", gap in $ and ROI points) plus a monthly chart of each index replay against cumulative net invested.

## Context (from discovery)
- Files/components involved:
  - `internal/stats/stats.go` — deposits/withdrawals converted with `toBase(tx.Net, ...)` (Net is signed, `stats.go:456,469`); transfers valued from `ledger.TransfersIn/TransfersOut[].Value` (`ledger.TransferTx{Date, Currency, Value}`, reconciled by `ReconcileTransfers`).
  - `internal/stats/returns.go` — existing `CashFlow{Date, Amount}` type (reused).
  - `internal/prices/history.go` — `FetchHistory(ctx, symbol, rng, interval)` returns `[]Candle` (unix-second `Time`) from Yahoo v8, 8s timeout. No go-finance change needed (repo on v0.12; wealth-me's v0.15 `FetchMonthlyBar` not used).
  - `internal/output/report.go` — `Report` struct / `Build`; already carries `base_currency`, `cash_balance`, `open_positions`.
  - `cmd/server/main.go` `handleUpload` — fxRates (`:259`), combined ledger/stats (`:271-273`), `EnrichWithPrices`/`RecalcGainPct` (`:469-480`), `output.Build` (`:505`). `logf` writes SSE directly to the ResponseWriter (not goroutine-safe).
  - Web: `web/src/types/portfolio.ts` (`RawPortfolio` `:148`, `PortfolioData` `:323`), `web/src/services/portfolioService.ts` (`mapRawPortfolio` `:317`), `web/src/services/mockService.ts` (random `SCALE` applied to money fields), `web/src/tabs/OverviewTab.tsx` (`totalAmount = totalMV + cashBalance`), `web/src/components/ui/{StatCard,InfoTooltip,SectionLabel}.tsx`, `web/src/components/charts/{LineChart.tsx,useChart.ts}`, `web/src/lib/chartDefaults.ts`, `web/mock.json`.
- Related patterns: enrichment runs in `handleUpload` after price fetch; partial fetch failures log `logf("warning: ...")` and continue; optional report fields use `omitempty`; raw snake_case JSON is mapped to camelCase `PortfolioData` in `mapRawPortfolio`.

## Development Approach
- **testing approach**: Regular (code first, then tests in the same task)
- complete each task fully before moving to the next
- make small, focused changes
- **CRITICAL: every task MUST include new/updated tests** for code changes in that task
- **CRITICAL: all tests must pass before starting next task** - no exceptions
- **CRITICAL: update this plan file when scope changes during implementation**
- run tests after each change
- maintain backward compatibility (new report field is optional; CLI untouched)

## Testing Strategy
- **unit tests**: required for every Go task; run on fixed candles, no network.
- **web**: no unit test setup in `web/`; verified with `make check-web` and `make build-web`, plus manual Safari check (Post-Completion).

## Progress Tracking
- mark completed items with `[x]` immediately when done
- add newly discovered tasks with ➕ prefix
- document issues/blockers with ⚠️ prefix
- update plan if implementation deviates from original scope

## Solution Overview
- **Replay model (deposits only)**: flows are DEPOSIT (+), WITHDRAWAL (−), TRANSFER_IN (+ carried cost), TRANSFER_OUT (− cost). Trades ignored. Transfers between the user's own brokers net out (− at source, + at destination, both valued at the reconciled arrival value).
- **FX ignored**: every flow converted to the combined base currency with today's fxRates (same as the existing combined report); the index's % move applied directly.
- **Pure core**: `internal/benchmarks` replays `[]stats.CashFlow` against candles; no I/O.
- **Single index list**: `benchmarks.Indices` (symbol + label, fixed order) used for fetching and output ordering.
- **Server only**: `handleUpload` fetches the 3 histories concurrently, replays, attaches `benchmarks` to the combined report. CLI untouched.
- **UI owns "you" and the gaps**: "you" = existing `totalAmount` (same number as the Total Amount KPI); invested = last `investedSeries` value; currency = report base currency. € gap and ROI points computed in the UI.

## Technical Details
- Flows: `stats.BenchmarkFlows(l *ledger.Ledger, txs []model.Transaction, fxRates map[string]float64) []CashFlow`, ordered with `sort.SliceStable` by date (same-day order preserved; matters for the withdrawal clamp).
  - DEPOSIT/WITHDRAWAL: `toBase(tx.Net, tx.Currency, fxRates)`.
  - TRANSFER_IN: `+toBase(t.Value, t.Currency, fxRates)` from `l.TransfersIn`; TRANSFER_OUT: `−toBase(t.Value, ...)` from `l.TransfersOut`.
- Replay (`benchmarks.Replay(flows []stats.CashFlow, candles []prices.Candle, now time.Time) Result`):
  - date matching: flow day = `flow.Date` Y-M-D in its own location; candle day = `time.Unix(c.Time, 0).UTC()` Y-M-D. `close(d)` = close of the first candle whose day ≥ flow day; flows after the last candle use the last close.
  - deposit: `units += amount / close(d)`; withdrawal: `units = max(0, units − |amount| / close(d))`.
  - `Value` = units × latest close.
  - monthly: months `YYYY-MM` from first flow's month to `now`'s month; value = units held at month end × last close in that month; `nil` when no candle exists up to that month end.
  - `Invested`: cumulative flow sum at each month end. It keeps the full withdrawal even when the replay clamp triggers (expected; documented in a test name).
- `benchmarks.RangeFor(first, now time.Time) string`: smallest of `1y, 2y, 5y, 10y` covering `first`, capped at `10y` (bar spacing for `max` unverified, see Task 2).
- Report field (`Benchmarks *output.Benchmarks \`json:"benchmarks,omitempty"\``):
  ```json
  "benchmarks": {
    "indices": [{"symbol": "^GSPC", "label": "S&P 500", "value": 15420.0}],
    "months": ["2025-03"],
    "invested_series": [2000],
    "series": {"^GSPC": [2010]}
  }
  ```
  - failed index fetch → index dropped from `indices`/`series`; warning logged after all fetches finish.
  - no flows or no successful index → `benchmarks` omitted.

## What Goes Where
- **Implementation Steps**: Go code, report field, server wiring, web types/mapping, chart component, Overview section, mock data, tests.
- **Post-Completion**: manual Safari verification with real data, deploy.

## Implementation Steps

### Task 1: Benchmark cash flows from ledger and transactions

**Files:**
- Modify: `internal/stats/returns.go`
- Modify: `internal/stats/returns_test.go`

- [x] add `BenchmarkFlows` to `internal/stats/returns.go` (deposits/withdrawals via `toBase(tx.Net, ...)`, transfers from `l.TransfersIn/TransfersOut` `.Value`, `sort.SliceStable` by date)
- [x] write tests: deposit + withdrawal signs and conversion with today's rates
- [x] write tests: TRANSFER_IN +cost, TRANSFER_OUT −cost (transferred-in accounts are not free gains); BUY/SELL/DIVIDEND produce no flow
- [x] write tests: transfer between two own brokers (reconciled OUT + IN) nets to ~0
- [x] run `make test` - must pass before task 2

### Task 2: Index replay core

**Files:**
- Create: `internal/benchmarks/replay.go`
- Create: `internal/benchmarks/replay_test.go`

- [x] ⚠️ verify Yahoo bar spacing for `range=10y` and `range=max` with `interval=1d` on `^GSPC`, `^IXIC`, `VWCE.DE` (daily bars expected); if `max` returns coarser bars, cap `RangeFor` at `10y` and note it here — ⚠️ not verified: network access was denied in the execution environment. Applied fallback: `RangeFor` capped at `10y` (no `max`). Flows older than 10y buy at the first available close. Daily spacing for `10y` is also unverified.
- [x] create `internal/benchmarks` with `Indices` (`[]Index{Symbol, Label}`: ^GSPC "S&P 500", ^IXIC "Nasdaq", VWCE.DE "VWCE"), `Result{Value float64; Months []string; Invested []float64; Series []*float64}` and `Replay`
- [x] implement close-on-or-after lookup (date rule above), unit accumulation with withdrawal clamp, monthly and invested series
- [x] add `RangeFor(first, now time.Time) string`
- [x] write tests: deposit 1000 at close 100, latest 120 → value 1200; deposit on a day with a candle uses that day's close
- [x] write tests: Saturday deposit uses Monday's close, not Friday's (no look-back bias)
- [x] write tests: withdrawal larger than holdings → 0 units, never negative; invested series still includes the full withdrawal
- [x] write tests: flow before first candle buys at first available close; months before data are `nil`
- [x] write tests: months/invested/series aligned and month-end values correct; `RangeFor` boundaries
- [x] run `make test` - must pass before task 3

### Task 3: Report field

**Files:**
- Modify: `internal/output/report.go`
- Create: `internal/output/report_test.go` (if no existing test file)

- [x] add `Benchmarks` / `BenchmarkIndex` structs and `Benchmarks *Benchmarks \`json:"benchmarks,omitempty"\`` on `Report`
- [x] add `BuildBenchmarks(results map[string]benchmarks.Result) *Benchmarks`: loops `benchmarks.Indices` in order, skips missing symbols, takes months/invested from the first present result, returns nil when no results
- [x] write tests: JSON omits `benchmarks` when nil
- [x] write tests: missing index skipped while others keep order; nil when results empty
- [x] run `make test` - must pass before task 4

### Task 4: Server wiring

**Files:**
- Modify: `cmd/server/main.go`
- Create: `cmd/server/benchmarks_test.go`

- [x] add `buildBenchmarks(flows []stats.CashFlow, now time.Time, fetch func(ctx context.Context, symbol, rng, interval string) ([]prices.Candle, error), logf func(string)) *output.Benchmarks`: returns nil without fetching when no flows; goroutines only collect `(candles, err)` per index; after `wg.Wait()` logs `warning: benchmark <label> fetch failed` per failure, replays the rest, calls `output.BuildBenchmarks` (an empty candle list is treated as a failed fetch, since replaying it would report a 0 value)
- [x] call it in `handleUpload` after `RecalcGainPct(&combinedStats)` with `stats.BenchmarkFlows(combinedLedger, txs, fxRates)`, `prices.FetchHistory` and `logf`; set `report.Benchmarks`
- [x] write tests with fake fetcher: all 3 indices present on success
- [x] write tests: one failing fetch → that index dropped and warning logged; no flows → nil and fetcher never called
- [x] run `make test` and `make lint` - must pass before task 5

### Task 5: Web types, mapping and MultiLineChart

**Files:**
- Modify: `web/src/types/portfolio.ts`
- Modify: `web/src/services/portfolioService.ts`
- Create: `web/src/components/charts/MultiLineChart.tsx`

- [x] add `RawBenchmarks` (optional on `RawPortfolio`) and camelCase `Benchmarks` (optional on `PortfolioData`) types
- [x] map `raw.benchmarks` → `benchmarks` in `mapRawPortfolio`
- [x] create `MultiLineChart` (Chart.js via `useChart`, `chartDefaults`): multiple named series, optional dashed series, optional single end-point series, tooltip showing all values per label; `LineChart` unchanged
- [x] run `make check-web` - must pass before task 6

### Task 6: Overview "ROI vs Benchmarks" section and mock data

**Files:**
- Modify: `web/src/tabs/OverviewTab.tsx`
- Modify: `web/src/components/ui/StatCard.tsx`
- Modify: `web/src/services/mockService.ts`
- Modify: `web/mock.json`
- ➕ Modify: `web/src/components/charts/MultiLineChart.tsx` (Task 5 type fix, see below)

- [x] add optional `subColor` prop to `StatCard` (defaults to current `#888888`)
- [x] add section below "Annual Performance", hidden when `data.benchmarks` absent: `SectionLabel` + `InfoTooltip` (deposits/withdrawals and transfers at cost replayed on their dates; FX ignored; price indices exclude dividends, VWCE includes them)
- [x] 3 `StatCard`s: value = index now; sub = `you $X · ±$gap · ±N pts` using `totalAmount` and last invested value; `subColor` red when index ahead, green when user ahead
- [x] `MultiLineChart` with index lines, dashed invested line, "you (today)" point (`totalAmount`) at the last month
- [x] add `benchmarks` block to `web/mock.json` and scale `indices[].value`, `invested_series`, `series` by `SCALE` in `mockService.ts` so demo gaps stay consistent
- [x] run `make check-web` and `make build-web` - must pass before task 7
- [x] ➕ ⚠️ fix `MultiLineChart` tooltip callback types: once the component was imported, `tsc`/`vp check` rejected `TooltipItem<"line">` against `useChart<ChartType>`; callbacks now take `TooltipItem<ChartType>` and read `raw`
- [x] ➕ `mockService`: `benchmarks` split out of the `rawMock as RawPortfolio` cast (the JSON `series` object is not comparable with `Record<string, ...>`), then reattached with a checked assignment

### Task 7: Verify acceptance criteria
- [x] verify all requirements from Overview are implemented — 3 indices in `benchmarks.Indices`; daily replay on exact flow dates (`Replay`, close-on-or-after); flows via `stats.BenchmarkFlows`; server wiring in `handleUpload`; Overview cards (index value, you = `totalAmount`, $ gap, ROI pts) + `MultiLineChart` with dashed invested line and "You (today)" point
- [x] verify edge cases: no flows (`TestBuildBenchmarksNoFlowsSkipsFetch`, `TestBuildBenchmarks_NilWhenNoResults_SoReportOmitsSection`), failed fetch (`TestBuildBenchmarksFailedFetchDroppedAndWarned`, `TestBuildBenchmarks_FailedIndexSkipped_OthersKeepFixedOrder`), flows before index data (`TestReplay_FlowBeforeFirstCandle`), demo mode (`web/mock.json` benchmarks block, 77 aligned months for all 3 series; scaled by `SCALE` in `mockService.ts`; UI-only, verified by `make check-web`/`make build-web`, Safari check left to Post-Completion)
- [x] ➕ added `TestBuildBenchmarksEmptyCandlesTreatedAsFailure` (`cmd/server/benchmarks_test.go`): the "empty candle list = failed fetch" rule from Task 4 had no test
- [x] run full test suite: `make test` — passed
- [x] run `make lint` and `make check-web` — lint 0 issues, check-web passed; `make build-web` also passed

### Task 8: [Final] Update documentation
- [x] update CLAUDE.md only if a new pattern was introduced (unchanged: CLAUDE.md holds only generic working rules; benchmarks reuse existing report/mapping/chart patterns)
- [x] move this plan to `docs/plans/completed/` (moved via git mv)

## Post-Completion
*Items requiring manual intervention or external systems - no checkboxes, informational only*

**Manual verification**:
- run the server locally with the XTB exports in `data/`, upload, and check the Overview section in Safari via safari-mcp (Rule 13): cards render, "you" equals the Total Amount KPI, chart lines start at the first deposit, VWCE replay roughly tracks the actual value (portfolio is mostly VWCE).
- check demo/mock mode renders the section with consistent gaps across reloads.

**Deployment**:
- release via `/release-tools:new` (tag triggers the Deploy workflow).
