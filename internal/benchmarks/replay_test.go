package benchmarks_test

import (
	"math"
	"testing"
	"time"

	"brokers-sync/internal/benchmarks"
	"brokers-sync/internal/prices"
	"brokers-sync/internal/stats"
)

func date(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

// candle places the bar at the US market open, as Yahoo does for ^GSPC/^IXIC.
func candle(s string, c float64) prices.Candle {
	return prices.Candle{Time: date(s).Add(14*time.Hour + 30*time.Minute).Unix(), Close: c}
}

func flow(s string, amount float64) stats.CashFlow {
	return stats.CashFlow{Date: date(s), Amount: amount}
}

func near(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s: got %.6f, want %.6f", label, got, want)
	}
}

// A deposit buys units at that day's close; today's value is those units at
// the latest close, so a 20% index rise turns 1000 into 1200.
func TestReplay_DepositBuysAtSameDayClose(t *testing.T) {
	candles := []prices.Candle{
		candle("2025-03-03", 90),
		candle("2025-03-04", 100),
		candle("2025-03-05", 120),
	}
	res := benchmarks.Replay([]stats.CashFlow{flow("2025-03-04", 1000)}, candles, date("2025-03-05"))
	near(t, "value", res.Value, 1200)
}

// A weekend deposit could only be invested on the next trading day; using
// Friday's close would let the replay buy at a price that was already gone.
func TestReplay_WeekendDepositUsesNextTradingDayClose(t *testing.T) {
	candles := []prices.Candle{
		candle("2025-03-07", 100),
		candle("2025-03-10", 125),
		candle("2025-03-11", 150),
	}
	res := benchmarks.Replay([]stats.CashFlow{flow("2025-03-08", 1000)}, candles, date("2025-03-11"))
	near(t, "value", res.Value, 1200)
}

// You cannot sell index units you do not hold: an oversized withdrawal empties
// the replay, and a later deposit starts from zero rather than paying off a
// negative position. Invested still reflects the full cash withdrawn.
func TestReplay_WithdrawalBeyondHoldingsClampsUnitsButInvestedKeepsFullWithdrawal(t *testing.T) {
	candles := []prices.Candle{
		candle("2025-03-03", 100),
		candle("2025-03-04", 100),
		candle("2025-03-05", 100),
		candle("2025-03-06", 200),
	}
	flows := []stats.CashFlow{
		flow("2025-03-03", 1000),
		flow("2025-03-04", -2000),
		flow("2025-03-05", 500),
	}
	res := benchmarks.Replay(flows, candles, date("2025-03-06"))
	near(t, "value", res.Value, 1000)
	near(t, "invested", res.Invested[len(res.Invested)-1], -500)
}

// Yahoo's latest bar can lag the newest statement row (holiday, delayed feed);
// such a deposit must still be invested, at the last known close, instead of
// being dropped or crashing the upload.
func TestReplay_FlowAfterLastCandleBuysAtLastClose(t *testing.T) {
	candles := []prices.Candle{
		candle("2025-03-03", 100),
		candle("2025-03-04", 120),
	}
	flows := []stats.CashFlow{
		flow("2025-03-03", 1000),
		flow("2025-03-10", 600),
	}
	res := benchmarks.Replay(flows, candles, date("2025-03-10"))
	near(t, "value", res.Value, 1800)
	if len(res.Series) != 1 || res.Series[0] == nil {
		t.Fatalf("series: got %v, want one March entry", res.Series)
	}
	near(t, "march", *res.Series[0], 1800)
}

// Money deposited before the index history starts is invested at the first
// available close, while months with no index data yet stay empty instead of
// showing a made-up value.
func TestReplay_FlowBeforeFirstCandle(t *testing.T) {
	candles := []prices.Candle{
		candle("2025-03-03", 50),
		candle("2025-03-31", 60),
	}
	res := benchmarks.Replay([]stats.CashFlow{flow("2025-01-10", 1000)}, candles, date("2025-03-31"))
	near(t, "value", res.Value, 1200)
	if len(res.Series) != 3 {
		t.Fatalf("series length: got %d, want 3", len(res.Series))
	}
	if res.Series[0] != nil || res.Series[1] != nil {
		t.Errorf("months before index data must be nil, got %v %v", res.Series[0], res.Series[1])
	}
	near(t, "march", *res.Series[2], 1200)
	near(t, "invested jan", res.Invested[0], 1000)
}

// The chart plots months, invested and index series side by side, so they must
// line up: each month uses the units held at month end and the last close of
// that month, and the series runs to the current month even without flows.
func TestReplay_MonthlySeriesAligned(t *testing.T) {
	candles := []prices.Candle{
		candle("2025-01-15", 100),
		candle("2025-01-31", 110),
		candle("2025-02-14", 120),
		candle("2025-02-28", 132),
		candle("2025-03-03", 100),
		candle("2025-03-31", 150),
	}
	flows := []stats.CashFlow{
		flow("2025-01-15", 1000),
		flow("2025-03-03", 500),
	}
	res := benchmarks.Replay(flows, candles, date("2025-04-02"))

	wantMonths := []string{"2025-01", "2025-02", "2025-03", "2025-04"}
	if len(res.Months) != len(wantMonths) || len(res.Invested) != len(wantMonths) || len(res.Series) != len(wantMonths) {
		t.Fatalf("lengths: months %d invested %d series %d, want %d", len(res.Months), len(res.Invested), len(res.Series), len(wantMonths))
	}
	for i, m := range wantMonths {
		if res.Months[i] != m {
			t.Errorf("month %d: got %s, want %s", i, res.Months[i], m)
		}
	}
	wantInvested := []float64{1000, 1000, 1500, 1500}
	wantSeries := []float64{1100, 1320, 2250, 2250}
	for i := range wantMonths {
		near(t, "invested "+wantMonths[i], res.Invested[i], wantInvested[i])
		if res.Series[i] == nil {
			t.Fatalf("series %s is nil", wantMonths[i])
		}
		near(t, "series "+wantMonths[i], *res.Series[i], wantSeries[i])
	}
	near(t, "value", res.Value, 2250)
}

// Fetching a longer range than needed wastes bandwidth; too short a range would
// put early flows before the data. The range is capped at 10y.
func TestRangeFor(t *testing.T) {
	now := date("2026-12-12")
	cases := []struct {
		first string
		want  string
	}{
		{"2026-06-01", "1y"},
		{"2025-12-12", "1y"},
		{"2025-12-11", "2y"},
		{"2024-12-12", "2y"},
		{"2024-12-11", "5y"},
		{"2021-12-12", "5y"},
		{"2021-12-11", "10y"},
		{"2010-01-01", "10y"},
	}
	for _, c := range cases {
		if got := benchmarks.RangeFor(date(c.first), now); got != c.want {
			t.Errorf("RangeFor(%s): got %s, want %s", c.first, got, c.want)
		}
	}
}
