package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"brokers-sync/internal/prices"
	"brokers-sync/internal/stats"
)

var benchNow = time.Date(2025, 6, 15, 0, 0, 0, 0, time.UTC)

func benchFlows() []stats.CashFlow {
	return []stats.CashFlow{{Date: time.Date(2025, 3, 3, 0, 0, 0, 0, time.UTC), Amount: 1000}}
}

// candlesFetcher fails any request outside the 1y daily window that covers a
// March 2025 first flow in June 2025: a shorter range would put flows before
// the data, and weekly bars would misprice deposits.
func candlesFetcher(fail map[string]bool) func(context.Context, string, string, string) ([]prices.Candle, error) {
	return func(_ context.Context, symbol, rng, interval string) ([]prices.Candle, error) {
		if rng != "1y" || interval != "1d" {
			return nil, fmt.Errorf("range %s interval %s, want 1y 1d", rng, interval)
		}
		if fail[symbol] {
			return nil, errors.New("boom")
		}
		return []prices.Candle{
			{Time: time.Date(2025, 3, 3, 0, 0, 0, 0, time.UTC).Unix(), Close: 100},
			{Time: time.Date(2025, 6, 13, 0, 0, 0, 0, time.UTC).Unix(), Close: 120},
		}, nil
	}
}

func TestBuildBenchmarksAllIndicesOnSuccess(t *testing.T) {
	var logs []string
	b := buildBenchmarks(benchFlows(), benchNow, candlesFetcher(nil), func(s string) { logs = append(logs, s) })
	if b == nil {
		t.Fatal("benchmarks = nil, want all indices")
	}
	var syms []string
	for _, idx := range b.Indices {
		syms = append(syms, idx.Symbol)
		if idx.Value != 1200 {
			t.Errorf("%s value = %v, want 1200 (1000 at 100, now 120)", idx.Symbol, idx.Value)
		}
		if len(b.Series[idx.Symbol]) != len(b.Months) {
			t.Errorf("%s series has %d points for %d months; the chart needs them aligned", idx.Symbol, len(b.Series[idx.Symbol]), len(b.Months))
		}
	}
	if got := strings.Join(syms, ","); got != "^GSPC,^IXIC,VWCE.DE" {
		t.Errorf("indices = %s, want ^GSPC,^IXIC,VWCE.DE", got)
	}
	if len(b.Months) != 4 || b.InvestedSeries[len(b.InvestedSeries)-1] != 1000 {
		t.Errorf("months %v invested %v, want Mar..Jun ending at the 1000 deposited", b.Months, b.InvestedSeries)
	}
	if len(logs) != 1 || logs[0] != "fetching benchmarks…" {
		t.Errorf("logs = %v, want only the fetch progress line", logs)
	}
}

// A single unreachable index must not hide the others, and the user must be
// told which one is missing rather than seeing it silently disappear.
func TestBuildBenchmarksFailedFetchDroppedAndWarned(t *testing.T) {
	var logs []string
	b := buildBenchmarks(benchFlows(), benchNow, candlesFetcher(map[string]bool{"^IXIC": true}), func(s string) { logs = append(logs, s) })
	if b == nil || len(b.Indices) != 2 {
		t.Fatalf("benchmarks = %+v, want 2 indices", b)
	}
	for _, idx := range b.Indices {
		if idx.Symbol == "^IXIC" {
			t.Error("failed ^IXIC still reported")
		}
	}
	if _, ok := b.Series["^IXIC"]; ok {
		t.Error("failed ^IXIC still has a series")
	}
	if len(logs) != 2 || logs[1] != "warning: benchmark Nasdaq fetch failed: boom" {
		t.Errorf("logs = %v, want one Nasdaq warning with the cause", logs)
	}
}

// With nothing deposited there is nothing to compare, so the server must not
// spend three Yahoo requests on every upload.
func TestBuildBenchmarksNoFlowsSkipsFetch(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	fetch := func(context.Context, string, string, string) ([]prices.Candle, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil, nil
	}
	if b := buildBenchmarks(nil, benchNow, fetch, func(string) {}); b != nil {
		t.Errorf("benchmarks = %+v, want nil", b)
	}
	if calls != 0 {
		t.Errorf("fetcher called %d times, want 0", calls)
	}
}

// Yahoo can answer without error but with no bars; replaying that would show a
// 0 index value as if the index had lost everything, so it counts as a failure.
func TestBuildBenchmarksEmptyCandlesTreatedAsFailure(t *testing.T) {
	ok := candlesFetcher(nil)
	fetch := func(ctx context.Context, symbol, rng, interval string) ([]prices.Candle, error) {
		if symbol == "VWCE.DE" {
			return nil, nil
		}
		return ok(ctx, symbol, rng, interval)
	}
	var logs []string
	b := buildBenchmarks(benchFlows(), benchNow, fetch, func(s string) { logs = append(logs, s) })
	if b == nil || len(b.Indices) != 2 {
		t.Fatalf("benchmarks = %+v, want 2 indices", b)
	}
	if _, ok := b.Series["VWCE.DE"]; ok {
		t.Error("empty VWCE.DE still has a series")
	}
	if len(logs) != 2 || logs[1] != "warning: benchmark VWCE returned no data" {
		t.Errorf("logs = %v, want one VWCE no-data warning", logs)
	}
}
