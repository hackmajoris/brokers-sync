package output_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"brokers-sync/internal/benchmarks"
	"brokers-sync/internal/output"
)

func f(v float64) *float64 { return &v }

func TestWriteJSON_OmitsBenchmarksWhenNil_KeepsOldReportShape(t *testing.T) {
	var buf bytes.Buffer
	if err := output.WriteJSON(&buf, output.Report{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "benchmarks") {
		t.Fatalf("nil benchmarks must be omitted so clients without index data see no field, got:\n%s", buf.String())
	}
}

func TestWriteJSON_IncludesBenchmarksWhenSet(t *testing.T) {
	var buf bytes.Buffer
	r := output.Report{Benchmarks: output.BuildBenchmarks(map[string]benchmarks.Result{
		"^GSPC": {Value: 1200, Months: []string{"2025-03"}, Invested: []float64{1000}, Series: []*float64{nil}},
	})}
	if err := output.WriteJSON(&buf, r); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Benchmarks *struct {
			InvestedSeries []float64             `json:"invested_series"`
			Series         map[string][]*float64 `json:"series"`
		} `json:"benchmarks"`
	}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Benchmarks == nil || len(got.Benchmarks.InvestedSeries) != 1 {
		t.Fatalf("benchmarks/invested_series missing:\n%s", buf.String())
	}
	s, ok := got.Benchmarks.Series["^GSPC"]
	if !ok || len(s) != 1 || s[0] != nil {
		t.Errorf("a month without index data must serialize as null so the chart leaves a gap, got:\n%s", buf.String())
	}
}

func TestBuildBenchmarks_FailedIndexSkipped_OthersKeepFixedOrder(t *testing.T) {
	months := []string{"2025-03", "2025-04"}
	invested := []float64{1000, 1500}
	results := map[string]benchmarks.Result{
		"VWCE.DE": {Value: 1700, Months: months, Invested: invested, Series: []*float64{f(1010), f(1700)}},
		"^GSPC":   {Value: 1600, Months: months, Invested: invested, Series: []*float64{f(1020), f(1600)}},
	}

	b := output.BuildBenchmarks(results)
	if b == nil {
		t.Fatal("expected benchmarks")
	}
	if len(b.Indices) != 2 || b.Indices[0].Symbol != "^GSPC" || b.Indices[1].Symbol != "VWCE.DE" {
		t.Fatalf("indices must follow benchmarks.Indices order with ^IXIC skipped, got %+v", b.Indices)
	}
	if b.Indices[0].Label != "S&P 500" || b.Indices[0].Value != 1600 {
		t.Errorf("index label/value not carried: %+v", b.Indices[0])
	}
	if _, ok := b.Series["^IXIC"]; ok {
		t.Error("missing index must not appear in series")
	}
	if *b.Series["VWCE.DE"][1] != 1700 {
		t.Errorf("series not keyed by symbol: %+v", b.Series)
	}
	if len(b.Months) != 2 || b.InvestedSeries[1] != 1500 {
		t.Errorf("months/invested not taken from results: %+v %+v", b.Months, b.InvestedSeries)
	}
}

func TestBuildBenchmarks_NilWhenNoResults_SoReportOmitsSection(t *testing.T) {
	if b := output.BuildBenchmarks(nil); b != nil {
		t.Fatalf("expected nil, got %+v", b)
	}
	if b := output.BuildBenchmarks(map[string]benchmarks.Result{"UNKNOWN": {Value: 1}}); b != nil {
		t.Fatalf("symbols outside benchmarks.Indices must be ignored, got %+v", b)
	}
}
