package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"brokers-sync/internal/benchmarks"
	"brokers-sync/internal/ledger"
	"brokers-sync/internal/model"
	"brokers-sync/internal/output"
	"brokers-sync/internal/parser"
	"brokers-sync/internal/prices"
	"brokers-sync/internal/stats"
)

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	dataDir := flag.String("data", "data", "Directory containing broker CSV/XLSX files and result.json")
	webDir := flag.String("web", "web/dist", "Directory with built web assets")
	app := flag.String("app", appBrokersSync, "Which app to serve: brokers-sync or watchlist")
	flag.Parse()

	if *app != appBrokersSync && *app != appWatchlist {
		log.Fatalf("unknown -app %q: want %s or %s", *app, appBrokersSync, appWatchlist)
	}

	maxCodes, err := maxCodesFromEnv(os.Getenv("MAX_CODES"))
	if err != nil {
		log.Fatal(err)
	}
	wl := newWatchlistHandler(context.Background(), os.Getenv("WATCHLIST_TABLE"), maxCodes)
	if *app == appWatchlist && wl != nil {
		secret := os.Getenv("TURNSTILE_SECRET")
		if secret == "" {
			log.Fatal("TURNSTILE_SECRET is required for the watchlist app: code creation must not run without a bot check")
		}
		wl.human = newTurnstileVerifier(secret, os.Getenv("TURNSTILE_HOSTNAME"))
	}
	mux := newMux(*app, *dataDir, *webDir, wl)

	log.Printf("listening on %s  (app=%s  data=%s  web=%s)", *addr, *app, *dataDir, *webDir)
	if err := http.ListenAndServe(*addr, requireOriginHeader(mux, os.Getenv("ORIGIN_VERIFY"))); err != nil {
		log.Fatal(err)
	}
}

// defaultMaxCodes is the portfolio cap when MAX_CODES is unset.
const defaultMaxCodes = 1000

// maxCodesFromEnv parses MAX_CODES. A malformed value stops the server rather
// than silently falling back, since a typo there would quietly move the cap.
func maxCodesFromEnv(v string) (int, error) {
	if v == "" {
		return defaultMaxCodes, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("invalid MAX_CODES %q: want a positive integer", v)
	}
	return n, nil
}

const (
	appBrokersSync = "brokers-sync"
	appWatchlist   = "watchlist"
)

// newMux registers the routes for app. The watchlist app gets the watchlist
// and market-data routes only: it never parses broker files or serves a
// portfolio, so those routes must not exist on its Lambda.
func newMux(app, dataDir, webDir string, wl *watchlistHandler) *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/ticker/", handleTicker)
	mux.HandleFunc("/api/search", handleSearch)
	mux.HandleFunc("/api/history/", handleHistory)
	mux.HandleFunc("/api/news/", handleNews)

	if wl != nil {
		wl.register(mux)
	}

	if app == appWatchlist {
		if wl != nil {
			wl.registerCreate(mux)
		}
		mux.Handle("/", spaHandler(webDir, "watchlist.html"))
		return mux
	}

	mux.HandleFunc("/api/upload/zip", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		handleUpload(w, r)
	})

	mux.HandleFunc("/data/result.json", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(dataDir, "result.json"))
	})

	mux.Handle("/", spaHandler(webDir, "index.html"))
	return mux
}

// spaHandler serves built assets, falling back to index.html for client-side
// routes such as /watchlist. CloudFront already does this in production by
// mapping 404 to /index.html; this keeps local runs consistent.
func spaHandler(webDir, index string) http.Handler {
	files := http.FileServer(http.Dir(webDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// An unregistered API route must 404, not silently return the SPA. A
		// 200 of HTML makes a missing endpoint look like a broken response to
		// the client.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if _, err := os.Stat(filepath.Join(webDir, filepath.Clean(r.URL.Path))); err == nil {
			files.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(webDir, index))
	})
}

// sseEvent writes a single SSE event to w and flushes immediately.
func sseEvent(w http.ResponseWriter, payload any) {
	b, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func handleUpload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")

	logf := func(msg string) {
		sseEvent(w, map[string]string{"type": "log", "line": msg})
	}

	fail := func(msg string) {
		sseEvent(w, map[string]any{"type": "done", "success": false, "error": msg})
	}

	const maxZipBytes = 10 << 20 // 10 MB — matches API Gateway hard limit

	if err := r.ParseMultipartForm(maxZipBytes); err != nil {
		fail("parse form: " + err.Error())
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		fail("read file: " + err.Error())
		return
	}
	defer func() { _ = f.Close() }()

	buf, err := io.ReadAll(f)
	if err != nil {
		fail("read body: " + err.Error())
		return
	}

	if len(buf) > maxZipBytes {
		fail(fmt.Sprintf("zip file is too large (%.1f MB); maximum allowed size is 10 MB", float64(len(buf))/1024/1024))
		return
	}

	zr, err := zip.NewReader(bytes.NewReader(buf), int64(len(buf)))
	if err != nil {
		fail("open zip: " + err.Error())
		return
	}

	// Extract CSV/XLSX/PDF files from the zip into a temp directory.
	tmpDir, err := os.MkdirTemp("", "brokers-upload-*")
	if err != nil {
		fail("create temp dir: " + err.Error())
		return
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	extracted := 0
	for _, zf := range zr.File {
		name := filepath.Base(zf.Name)
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".csv") && !strings.HasSuffix(lower, ".xlsx") && !strings.HasSuffix(lower, ".pdf") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			logf(fmt.Sprintf("skip %s: %v", name, err))
			continue
		}
		dst := filepath.Join(tmpDir, name)
		out, err := os.Create(dst)
		if err != nil {
			_ = rc.Close()
			logf(fmt.Sprintf("skip %s: %v", name, err))
			continue
		}
		_, err = io.Copy(out, rc)
		_ = rc.Close()
		_ = out.Close()
		if err != nil {
			logf(fmt.Sprintf("skip %s: %v", name, err))
			continue
		}
		extracted++
		logf(fmt.Sprintf("extracted %s", name))
	}

	if extracted == 0 {
		fail("no CSV, XLSX, or PDF files found in the zip")
		return
	}

	logf(fmt.Sprintf("parsing %d file(s)…", extracted))

	var logBuf strings.Builder
	txs, err := parser.LoadDir(tmpDir, &logBuf)
	for _, line := range strings.Split(strings.TrimSpace(logBuf.String()), "\n") {
		if line != "" {
			logf(line)
		}
	}
	if err != nil {
		fail("parse: " + err.Error())
		return
	}
	if len(txs) == 0 {
		fail("no transactions found in the uploaded files")
		return
	}
	txs = ledger.ReconcileTransfers(txs)
	logf(fmt.Sprintf("total: %d transactions", len(txs)))

	// Pipeline.
	const baseCurrency = "USD"
	logf("fetching FX rates…")
	fxRates := map[string]float64{baseCurrency: 1.0}
	if rates, err := prices.FetchFXRates(context.Background(), uniqueCurrencies(txs), baseCurrency); err != nil {
		logf("warning: FX fetch failed — amounts not normalized")
	} else {
		fxRates = rates
		for c, rate := range rates {
			if c != baseCurrency {
				logf(fmt.Sprintf("  1 %s = %.4f %s", c, rate, baseCurrency))
			}
		}
	}

	combinedLedger := ledger.New()
	combinedLedger.Process(txs)
	combinedStats := stats.Compute(combinedLedger, txs, time.Now(), fxRates, baseCurrency)

	yahooTickers, reverseMap := buildYahooTickerMap(combinedStats.OpenPositions)
	log.Printf("fetching prices for %d symbol(s): %v", len(yahooTickers), yahooTickers)
	logf(fmt.Sprintf("fetching prices for %d symbol(s): %v", len(yahooTickers), yahooTickers))
	priceMap, err := prices.FetchQuotes(context.Background(), yahooTickers)
	if err != nil {
		log.Printf("price fetch error: %v", err)
		logf("warning: price fetch failed — unrealized P&L unavailable")
	} else {
		for yahooTicker, origSymbol := range reverseMap {
			if p, ok := priceMap[yahooTicker]; ok {
				priceMap[origSymbol] = p
				log.Printf("  mapped %s → %s = %.4f", yahooTicker, origSymbol, p)
				logf(fmt.Sprintf("  mapped %s → %s = %.4f", yahooTicker, origSymbol, p))
			} else {
				log.Printf("  warning: no price returned for %s", yahooTicker)
				logf(fmt.Sprintf("  warning: no price returned for %s", yahooTicker))
			}
		}
		log.Printf("prices fetched for %d/%d symbols", len(priceMap)/2, len(yahooTickers))
		logf(fmt.Sprintf("prices fetched for %d/%d symbols", len(priceMap)/2, len(yahooTickers)))
	}
	// Positions with no live price after a mostly-successful fetch are presumed
	// delisted/worthless; book zero-proceeds write-offs and recompute so the loss
	// is realized and the per-broker reports below (which filter txs) stay consistent.
	if writeoffs := stats.AutoWriteOffs(combinedLedger, priceMap, time.Now(), io.Discard); len(writeoffs) > 0 {
		for _, wo := range writeoffs {
			log.Printf("auto write-off: %s (no live price — presumed delisted)", wo.Symbol)
			logf(fmt.Sprintf("auto write-off: %s (no live price — presumed delisted)", wo.Symbol))
		}
		txs = append(txs, writeoffs...)
		combinedLedger = ledger.New()
		combinedLedger.Process(txs)
		combinedStats = stats.Compute(combinedLedger, txs, time.Now(), fxRates, baseCurrency)
	}

	logf(fmt.Sprintf("fetching 52-week ranges for %d symbol(s)…", len(yahooTickers)))
	rangeMap, err := prices.FetchFiftyTwoWeekRanges(context.Background(), yahooTickers)
	lowMap := make(map[string]float64, len(rangeMap))
	highMap := make(map[string]float64, len(rangeMap))
	if err != nil {
		log.Printf("52-week range fetch error: %v", err)
		logf("warning: 52-week range fetch failed")
	} else {
		for yahooTicker, rng := range rangeMap {
			lowMap[yahooTicker] = rng.Low
			highMap[yahooTicker] = rng.High
			if origSymbol, ok := reverseMap[yahooTicker]; ok {
				lowMap[origSymbol] = rng.Low
				highMap[origSymbol] = rng.High
			}
		}
	}

	logf(fmt.Sprintf("fetching P/E ratios for %d symbol(s)…", len(yahooTickers)))
	peRatioMap, err := prices.FetchPERatios(context.Background(), yahooTickers)
	peMap := make(map[string]float64, len(peRatioMap))
	forwardPEMap := make(map[string]float64, len(peRatioMap))
	if err != nil {
		log.Printf("P/E ratio fetch error: %v", err)
		logf("warning: P/E ratio fetch failed")
	} else {
		for yahooTicker, r := range peRatioMap {
			peMap[yahooTicker] = r.PE
			forwardPEMap[yahooTicker] = r.ForwardPE
			if origSymbol, ok := reverseMap[yahooTicker]; ok {
				peMap[origSymbol] = r.PE
				forwardPEMap[origSymbol] = r.ForwardPE
			}
		}
	}

	logf(fmt.Sprintf("fetching performance for %d symbol(s)…", len(yahooTickers)))
	perfMap, err := prices.FetchPerformances(context.Background(), yahooTickers)
	todayMap := make(map[string]float64, len(perfMap))
	oneWeekMap := make(map[string]float64, len(perfMap))
	oneMonthMap := make(map[string]float64, len(perfMap))
	ytdMap := make(map[string]float64, len(perfMap))
	threeYrMap := make(map[string]float64, len(perfMap))
	fiveYrMap := make(map[string]float64, len(perfMap))
	tenYrMap := make(map[string]float64, len(perfMap))
	if err != nil {
		log.Printf("performance fetch error: %v", err)
		logf("warning: performance fetch failed")
	} else {
		for yahooTicker, p := range perfMap {
			todayMap[yahooTicker] = p.Today
			oneWeekMap[yahooTicker] = p.OneWeek
			oneMonthMap[yahooTicker] = p.OneMonth
			ytdMap[yahooTicker] = p.YTD
			threeYrMap[yahooTicker] = p.ThreeYear
			fiveYrMap[yahooTicker] = p.FiveYear
			tenYrMap[yahooTicker] = p.TenYear
			if origSymbol, ok := reverseMap[yahooTicker]; ok {
				todayMap[origSymbol] = p.Today
				oneWeekMap[origSymbol] = p.OneWeek
				oneMonthMap[origSymbol] = p.OneMonth
				ytdMap[origSymbol] = p.YTD
				threeYrMap[origSymbol] = p.ThreeYear
				fiveYrMap[origSymbol] = p.FiveYear
				tenYrMap[origSymbol] = p.TenYear
			}
		}
	}

	logf(fmt.Sprintf("fetching fundamentals for %d symbol(s)…", len(yahooTickers)))
	fcfResultMap, evResultMap, deResultMap, cfqResultMap, err := prices.FetchFundamentals(context.Background(), yahooTickers)
	fcfMap := make(map[string]float64, len(fcfResultMap))
	fcfInterpMap := make(map[string]string, len(fcfResultMap))
	evMap := make(map[string]float64, len(evResultMap))
	evInterpMap := make(map[string]string, len(evResultMap))
	deMap := make(map[string]float64, len(deResultMap))
	deInterpMap := make(map[string]string, len(deResultMap))
	cfqMap := make(map[string]float64, len(cfqResultMap))
	cfqInterpMap := make(map[string]string, len(cfqResultMap))
	if err != nil {
		log.Printf("fundamentals fetch error: %v", err)
		logf("warning: fundamentals fetch failed")
	}
	for yahooTicker, r := range fcfResultMap {
		fcfMap[yahooTicker] = r.FCF
		fcfInterpMap[yahooTicker] = r.Interpretation
		if origSymbol, ok := reverseMap[yahooTicker]; ok {
			fcfMap[origSymbol] = r.FCF
			fcfInterpMap[origSymbol] = r.Interpretation
		}
	}
	for yahooTicker, r := range evResultMap {
		evMap[yahooTicker] = r.Ratio
		evInterpMap[yahooTicker] = r.Interpretation
		if origSymbol, ok := reverseMap[yahooTicker]; ok {
			evMap[origSymbol] = r.Ratio
			evInterpMap[origSymbol] = r.Interpretation
		}
	}
	for yahooTicker, r := range deResultMap {
		deMap[yahooTicker] = r.Ratio
		deInterpMap[yahooTicker] = r.Interpretation
		if origSymbol, ok := reverseMap[yahooTicker]; ok {
			deMap[origSymbol] = r.Ratio
			deInterpMap[origSymbol] = r.Interpretation
		}
	}
	for yahooTicker, r := range cfqResultMap {
		cfqMap[yahooTicker] = r.Ratio
		cfqInterpMap[yahooTicker] = r.Interpretation
		if origSymbol, ok := reverseMap[yahooTicker]; ok {
			cfqMap[origSymbol] = r.Ratio
			cfqInterpMap[origSymbol] = r.Interpretation
		}
	}

	logf(fmt.Sprintf("fetching analyst ratings for %d symbol(s)…", len(yahooTickers)))
	analystResultMap, err := prices.FetchAnalystRatings(context.Background(), yahooTickers)
	analystScoreMap := make(map[string]float64, len(analystResultMap))
	analystRatingMap := make(map[string]string, len(analystResultMap))
	if err != nil {
		log.Printf("analyst rating fetch error: %v", err)
		logf("warning: analyst rating fetch failed")
	} else {
		for yahooTicker, r := range analystResultMap {
			analystScoreMap[yahooTicker] = r.Score
			analystRatingMap[yahooTicker] = r.Rating
			if origSymbol, ok := reverseMap[yahooTicker]; ok {
				analystScoreMap[origSymbol] = r.Score
				analystRatingMap[origSymbol] = r.Rating
			}
		}
	}

	logf(fmt.Sprintf("fetching sector valuations for %d symbol(s)…", len(yahooTickers)))
	sectorResultMap, err := prices.FetchSectorFigures(context.Background(), yahooTickers, peRatioMap, evResultMap)
	sectorMap := make(map[string]stats.SectorFigures, len(sectorResultMap))
	if err != nil {
		log.Printf("sector fetch error: %v", err)
		logf("warning: sector fetch failed")
	} else {
		for yahooTicker, r := range sectorResultMap {
			fig := stats.SectorFigures{
				Sector:             r.Sector,
				SectorPE:           r.SectorPE,
				PEVsSector:         r.PEVsSector,
				SectorEVToEBITDA:   r.SectorEVToEBITDA,
				EVToEBITDAVsSector: r.EVToEBITDAVsSector,
				PeerCount:          r.PeerCount,
			}
			sectorMap[yahooTicker] = fig
			if origSymbol, ok := reverseMap[yahooTicker]; ok {
				sectorMap[origSymbol] = fig
			}
		}
	}

	healthMap, healthReasonMap, valuationMap, valuationReasonMap := prices.ClassifyRatings(yahooTickers, fcfResultMap, cfqResultMap, deResultMap, peRatioMap, evResultMap)

	stats.EnrichWithPrices(&combinedStats, priceMap, fxRates)
	stats.EnrichWithFiftyTwoWeekRange(&combinedStats, lowMap, highMap, fxRates)
	stats.EnrichWithPERatio(&combinedStats, peMap, forwardPEMap)
	stats.EnrichWithPerformance(&combinedStats, todayMap, oneWeekMap, oneMonthMap, ytdMap, threeYrMap, fiveYrMap, tenYrMap)
	stats.EnrichWithFreeCashFlow(&combinedStats, fcfMap, fcfInterpMap)
	stats.EnrichWithEVToEBITDA(&combinedStats, evMap, evInterpMap)
	stats.EnrichWithDebtToEquity(&combinedStats, deMap, deInterpMap)
	stats.EnrichWithCashFlowQuality(&combinedStats, cfqMap, cfqInterpMap)
	stats.EnrichWithSector(&combinedStats, sectorMap)
	stats.EnrichWithAnalystRating(&combinedStats, analystScoreMap, analystRatingMap)
	stats.EnrichWithRatings(&combinedStats, healthMap, healthReasonMap, valuationMap, valuationReasonMap)
	stats.RecalcGainPct(&combinedStats)

	var brokerReports []output.BrokerReport
	for _, b := range brokersInOrder(txs) {
		brokerTxs := filterByBroker(txs, b)
		nativeCur := brokerNativeCurrency(brokerTxs)
		bl := ledger.New()
		bl.Process(brokerTxs)
		brokerFxRates := rebaseFXRates(fxRates, nativeCur)
		bs := stats.Compute(bl, brokerTxs, time.Now(), brokerFxRates, nativeCur)
		stats.EnrichWithPrices(&bs, priceMap, brokerFxRates)
		stats.EnrichWithFiftyTwoWeekRange(&bs, lowMap, highMap, brokerFxRates)
		stats.EnrichWithPERatio(&bs, peMap, forwardPEMap)
		stats.EnrichWithPerformance(&bs, todayMap, oneWeekMap, oneMonthMap, ytdMap, threeYrMap, fiveYrMap, tenYrMap)
		stats.EnrichWithFreeCashFlow(&bs, fcfMap, fcfInterpMap)
		stats.EnrichWithEVToEBITDA(&bs, evMap, evInterpMap)
		stats.EnrichWithDebtToEquity(&bs, deMap, deInterpMap)
		stats.EnrichWithCashFlowQuality(&bs, cfqMap, cfqInterpMap)
		stats.EnrichWithSector(&bs, sectorMap)
		stats.EnrichWithAnalystRating(&bs, analystScoreMap, analystRatingMap)
		stats.EnrichWithRatings(&bs, healthMap, healthReasonMap, valuationMap, valuationReasonMap)
		stats.RecalcGainPct(&bs)
		brokerReports = append(brokerReports, output.BuildBrokerReport(b, bs, bl.Realized))
	}

	report := output.Build(combinedStats, combinedLedger.Realized, brokerReports, txs)
	flows, proceeds := stats.BenchmarkFlows(combinedLedger, txs, fxRates)
	report.Benchmarks = buildBenchmarks(flows, time.Now(), prices.FetchHistory, logf)
	if report.Benchmarks != nil {
		report.Benchmarks.Proceeds = proceeds
	}

	sseEvent(w, map[string]any{"type": "done", "success": true, "report": report})
}

// buildBenchmarks fetches every index concurrently and replays flows against
// the ones that succeeded. logf is called only after all fetches finish
// because the SSE writer is not goroutine-safe.
func buildBenchmarks(flows []stats.CashFlow, now time.Time, fetch func(ctx context.Context, symbol, rng, interval string) ([]prices.Candle, error), logf func(string)) *output.Benchmarks {
	if len(flows) == 0 {
		return nil
	}
	logf("fetching benchmarks…")
	rng := benchmarks.RangeFor(flows[0].Date, now)
	type fetched struct {
		candles []prices.Candle
		err     error
	}
	got := make([]fetched, len(benchmarks.Indices))
	var wg sync.WaitGroup
	for i, idx := range benchmarks.Indices {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := fetch(context.Background(), idx.Symbol, rng, "1d")
			got[i] = fetched{c, err}
		}()
	}
	wg.Wait()

	results := map[string]benchmarks.Result{}
	for i, idx := range benchmarks.Indices {
		if got[i].err != nil {
			logf(fmt.Sprintf("warning: benchmark %s fetch failed: %v", idx.Label, got[i].err))
			continue
		}
		if len(got[i].candles) == 0 {
			logf(fmt.Sprintf("warning: benchmark %s returned no data", idx.Label))
			continue
		}
		results[idx.Symbol] = benchmarks.Replay(flows, got[i].candles, now)
	}
	return output.BuildBenchmarks(results)
}

// handleSearch proxies Yahoo's symbol search for the autocomplete dropdown.
func handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
		return
	}
	results, err := prices.SearchSymbols(r.Context(), q)
	if err != nil {
		http.Error(w, "search failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(results)
}

var (
	allowedRanges    = map[string]bool{"1mo": true, "6mo": true, "1y": true, "5y": true, "10y": true, "max": true}
	allowedIntervals = map[string]bool{"1d": true, "1wk": true, "1mo": true}
)

// handleHistory returns OHLC candles for a symbol, for the lookup chart.
func handleHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	symbol := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/history/")))
	if symbol == "" {
		http.Error(w, "missing symbol", http.StatusBadRequest)
		return
	}
	rng := r.URL.Query().Get("range")
	if !allowedRanges[rng] {
		rng = "1y"
	}
	interval := r.URL.Query().Get("interval")
	if !allowedIntervals[interval] {
		interval = "1d"
	}
	candles, err := prices.FetchHistory(r.Context(), symbol, rng, interval)
	if err != nil {
		http.Error(w, "history failed: "+err.Error(), http.StatusBadGateway)
		return
	}

	// 21-week SMA: computed from a weekly series (with enough lookback to cover
	// even the daily ranges) and interpolated onto each displayed candle. On a
	// weekly fetch failure the chart still renders, just without the MA line.
	var ma []*float64
	if weekly, werr := prices.FetchHistory(r.Context(), symbol, "5y", "1wk"); werr == nil {
		ma = interpolateMA(candles, prices.SimpleMA(weekly, 21))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"candles": candles, "ma": ma})
}

// interpolateMA maps a sparse (weekly) moving-average series onto each candle's
// timestamp by linear interpolation. Candles before the MA series begins get nil.
func interpolateMA(candles []prices.Candle, ma []prices.MAPoint) []*float64 {
	out := make([]*float64, len(candles))
	if len(ma) == 0 {
		return out
	}
	j := 0
	for i, c := range candles {
		if c.Time < ma[0].Time {
			continue
		}
		for j+1 < len(ma) && ma[j+1].Time <= c.Time {
			j++
		}
		var v float64
		if j+1 < len(ma) && ma[j+1].Time > ma[j].Time {
			f := float64(c.Time-ma[j].Time) / float64(ma[j+1].Time-ma[j].Time)
			v = ma[j].Value + (ma[j+1].Value-ma[j].Value)*f
		} else {
			v = ma[j].Value
		}
		out[i] = &v
	}
	return out
}

// handleNews returns today's Yahoo Finance headlines for a symbol.
func handleNews(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	symbol := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/news/")))
	if symbol == "" {
		http.Error(w, "missing symbol", http.StatusBadRequest)
		return
	}
	items, err := prices.FetchNews(r.Context(), symbol)
	if err != nil {
		http.Error(w, "news failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(items)
}

// handleTicker fetches all indicators for a single arbitrary symbol and returns
// them in the same snake_case shape as an open position, so the web client can
// reuse its existing position mapper. Symbols need not be held in the portfolio.
func handleTicker(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	symbol := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/ticker/")))
	if symbol == "" {
		http.Error(w, "missing symbol", http.StatusBadRequest)
		return
	}

	ti, ok := prices.FetchTickerIndicators(r.Context(), symbol)
	if !ok {
		http.Error(w, "no data for symbol", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(tickerPayload(symbol, ti))
}

// tickerPayload renders indicators in the snake_case shape the web client's
// position mapper already understands. Shared by the single and batch
// endpoints so the two can never drift apart.
func tickerPayload(symbol string, ti *prices.TickerIndicators) map[string]any {
	out := map[string]any{"symbol": symbol}
	putFloat := func(key string, v *float64) {
		if v != nil {
			out[key] = *v
		}
	}
	putStr := func(key, v string) {
		if v != "" {
			out[key] = v
		}
	}

	putFloat("current_price", ti.Price)
	putStr("currency", ti.Currency)
	putStr("quote_type", ti.QuoteType)
	putFloat("bid", ti.Bid)
	putFloat("ask", ti.Ask)
	putFloat("spread", ti.Spread)
	putFloat("spread_pct", ti.SpreadPct)
	putStr("market_state", ti.MarketState)
	putFloat("week_52_low", ti.Week52Low)
	putFloat("week_52_high", ti.Week52High)
	putFloat("pe", ti.PE)
	putFloat("forward_pe", ti.ForwardPE)
	putFloat("today_return", ti.Today)
	putFloat("one_week_return", ti.OneWeek)
	putFloat("one_month_return", ti.OneMonth)
	putFloat("ytd_return", ti.YTD)
	putFloat("three_year_return", ti.ThreeYear)
	putFloat("five_year_return", ti.FiveYear)
	putFloat("ten_year_return", ti.TenYear)
	putFloat("fcf", ti.FCF)
	putStr("fcf_interpretation", ti.FCFInterp)
	putFloat("ev_to_ebitda", ti.EVToEBITDA)
	putStr("ev_to_ebitda_interpretation", ti.EVInterp)
	putFloat("debt_to_equity", ti.DebtToEquity)
	putStr("debt_to_equity_interpretation", ti.DebtEqInterp)
	putFloat("cash_flow_quality", ti.CashFlowQuality)
	putStr("cash_flow_quality_interpretation", ti.CFQInterp)
	putFloat("market_cap", ti.MarketCap)
	putStr("market_cap_interpretation", ti.MarketCapInterp)
	putFloat("price_to_sales", ti.PriceToSales)
	putStr("price_to_sales_interpretation", ti.PriceToSalesInterp)
	putFloat("price_to_book", ti.PriceToBook)
	putStr("price_to_book_interpretation", ti.PriceToBookInterp)
	putFloat("fcf_yield", ti.FCFYield)
	putStr("fcf_yield_interpretation", ti.FCFYieldInterp)
	putFloat("profit_margin", ti.ProfitMargin)
	putStr("profit_margin_interpretation", ti.ProfitMarginInterp)
	putFloat("operating_margin", ti.OperatingMargin)
	putStr("operating_margin_interpretation", ti.OperatingMarginInterp)
	putFloat("quarterly_earnings_growth", ti.QuarterlyEarningsGrowth)
	putStr("quarterly_earnings_growth_interpretation", ti.QuarterlyEarningsGrowthInterp)
	putFloat("quarterly_revenue_growth", ti.QuarterlyRevenueGrowth)
	putStr("quarterly_revenue_growth_interpretation", ti.QuarterlyRevenueGrowthInterp)
	putFloat("cash", ti.Cash)
	putStr("cash_interpretation", ti.CashInterp)
	putFloat("debt", ti.Debt)
	putStr("debt_interpretation", ti.DebtInterp)
	putFloat("net", ti.Net)
	putFloat("dividend_yield", ti.DividendYield)
	putStr("dividend_yield_interpretation", ti.DividendYieldInterp)
	putFloat("payout_ratio", ti.PayoutRatio)
	putStr("payout_ratio_interpretation", ti.PayoutRatioInterp)
	if ti.PayoutDate != nil && !ti.PayoutDate.IsZero() {
		out["payout_date"] = ti.PayoutDate.Format("2006-01-02")
	}
	putStr("payout_date_interpretation", ti.PayoutDateInterp)
	putStr("analyst_rating", ti.AnalystRating)
	putFloat("analyst_score", ti.AnalystScore)
	putFloat("ter", ti.TER)
	putStr("ter_interpretation", ti.TERInterp)
	if len(ti.TopHoldings) > 0 {
		out["top_holdings"] = ti.TopHoldings
	}
	putStr("sector", ti.Sector)
	putFloat("sector_pe", ti.SectorPE)
	putFloat("pe_vs_sector", ti.PEVsSector)
	putFloat("sector_ev_to_ebitda", ti.SectorEVToEBITDA)
	putFloat("ev_to_ebitda_vs_sector", ti.EVVsSector)
	if ti.SectorPeerCount > 0 {
		out["sector_peer_count"] = ti.SectorPeerCount
	}
	putStr("health_rating", ti.HealthRating)
	putStr("health_reason", ti.HealthReason)
	putStr("valuation_rating", ti.ValuationRating)
	putStr("valuation_reason", ti.ValuationReason)

	return out
}

var isCurrencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func uniqueCurrencies(txs []model.Transaction) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, tx := range txs {
		if isCurrencyCode.MatchString(tx.Currency) {
			if _, ok := seen[tx.Currency]; !ok {
				seen[tx.Currency] = struct{}{}
				out = append(out, tx.Currency)
			}
		}
	}
	return out
}

func buildYahooTickerMap(positions []stats.PositionSummary) (tickers []string, reverseMap map[string]string) {
	reverseMap = make(map[string]string)
	for _, p := range positions {
		yahoo := prices.YahooTicker(p.Symbol, p.Currency)
		tickers = append(tickers, yahoo)
		if yahoo != p.Symbol {
			reverseMap[yahoo] = p.Symbol
		}
	}
	return tickers, reverseMap
}

func brokersInOrder(txs []model.Transaction) []string {
	preferred := []string{
		parser.BrokerTrading212,
		parser.BrokerRevolut,
		parser.BrokerIBKR,
		parser.BrokerXTB,
		parser.BrokerTradeville,
	}
	present := map[string]bool{}
	for _, tx := range txs {
		present[tx.Broker] = true
	}
	var out []string
	for _, b := range preferred {
		if present[b] {
			out = append(out, b)
			delete(present, b)
		}
	}
	var extra []string
	for b := range present {
		extra = append(extra, b)
	}
	sort.Strings(extra)
	return append(out, extra...)
}

func brokerNativeCurrency(txs []model.Transaction) string {
	counts := map[string]int{}
	for _, tx := range txs {
		if isCurrencyCode.MatchString(tx.Currency) &&
			(tx.Type == model.TxBuy || tx.Type == model.TxSell || tx.Type == model.TxDeposit) {
			counts[tx.Currency]++
		}
	}
	best, bestN := "USD", 0
	for c, n := range counts {
		if n > bestN {
			best, bestN = c, n
		}
	}
	return best
}

// rebaseFXRates converts a fxRates map (currency -> rate to its original base)
// into one expressed relative to newBase, so amounts in any currency convert
// correctly into newBase instead of being left at face value.
func rebaseFXRates(fxRates map[string]float64, newBase string) map[string]float64 {
	baseRate, ok := fxRates[newBase]
	if !ok || baseRate == 0 {
		return fxRates
	}
	rebased := make(map[string]float64, len(fxRates))
	for c, rate := range fxRates {
		rebased[c] = rate / baseRate
	}
	return rebased
}

func filterByBroker(txs []model.Transaction, broker string) []model.Transaction {
	var out []model.Transaction
	for _, tx := range txs {
		if tx.Broker == broker {
			out = append(out, tx)
		}
	}
	return out
}
