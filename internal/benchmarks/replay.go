// Package benchmarks replays a user's cash flows against market indices to
// show what the money would be worth had every flow gone into the index.
package benchmarks

import (
	"sort"
	"time"

	"brokers-sync/internal/prices"
	"brokers-sync/internal/stats"
)

// Index is a benchmark the portfolio is compared against.
type Index struct {
	Symbol string
	Label  string
}

// Indices is the fixed, ordered list of benchmarks fetched and reported.
var Indices = []Index{
	{Symbol: "^GSPC", Label: "S&P 500"},
	{Symbol: "^IXIC", Label: "Nasdaq"},
	{Symbol: "VWCE.DE", Label: "VWCE"},
}

// Result is the outcome of replaying flows against one index.
// Months, Invested and Series are aligned; a nil Series entry means no index
// data existed yet at that month end.
type Result struct {
	Value    float64
	Months   []string
	Invested []float64
	Series   []*float64
}

func day(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Replay buys index units with every flow at the close of the first candle on
// or after the flow's day (the last close for flows after the data ends), and
// sells units on withdrawals without ever going below zero units. Candles must
// be sorted by time.
func Replay(flows []stats.CashFlow, candles []prices.Candle, now time.Time) Result {
	var res Result
	if len(flows) == 0 {
		return res
	}
	days := make([]time.Time, len(candles))
	for i, c := range candles {
		days[i] = day(time.Unix(c.Time, 0).UTC())
	}
	closeOn := func(d time.Time) float64 {
		i := sort.Search(len(days), func(i int) bool { return !days[i].Before(d) })
		if i == len(days) {
			i--
		}
		return candles[i].Close
	}

	var units, invested float64
	fi, ci := 0, 0
	first := day(flows[0].Date)
	last := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for m := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC); !m.After(last); m = m.AddDate(0, 1, 0) {
		next := m.AddDate(0, 1, 0)
		for ; fi < len(flows) && day(flows[fi].Date).Before(next); fi++ {
			f := flows[fi]
			invested += f.Amount
			if len(candles) > 0 {
				units = max(0, units+f.Amount/closeOn(day(f.Date)))
			}
		}
		for ci < len(days) && days[ci].Before(next) {
			ci++
		}
		res.Months = append(res.Months, m.Format("2006-01"))
		res.Invested = append(res.Invested, invested)
		if ci == 0 {
			res.Series = append(res.Series, nil)
			continue
		}
		v := units * candles[ci-1].Close
		res.Series = append(res.Series, &v)
	}
	if len(candles) > 0 {
		res.Value = units * candles[len(candles)-1].Close
	}
	return res
}

// RangeFor returns the smallest Yahoo range reaching back to first, capped at
// 10y because daily bars for longer ranges could not be verified.
func RangeFor(first, now time.Time) string {
	for _, r := range []struct {
		years int
		name  string
	}{{1, "1y"}, {2, "2y"}, {5, "5y"}} {
		if !first.Before(now.AddDate(-r.years, 0, 0)) {
			return r.name
		}
	}
	return "10y"
}
