import type {
  RawPortfolio,
  RawPeriod,
  RawPosition,
  RawBroker,
  PortfolioData,
  BrokerData,
  Position,
  YearStat,
  PeriodSummary,
  DividendBySymbol,
} from "../types/portfolio"

function mapPeriod(p: RawPeriod): PeriodSummary {
  return {
    realizedPnl: p.realized_pnl,
    dividends: p.dividends_net,
    taxWithheld: p.tax_withheld,
    fees: p.fees,
    deposits: p.deposits,
    withdrawals: p.withdrawals,
    transferIn: p.transfer_in,
    transferOut: p.transfer_out,
    gainPct: p.gain_pct,
    buyVol: p.buy_volume,
    sellVol: p.sell_volume,
  }
}

export function mapPosition(p: RawPosition): Position {
  return {
    symbol: p.symbol,
    currency: p.currency,
    mv: p.market_value,
    pnl: p.unrealized_pnl,
    pct: p.unrealized_pct_omitempty,
    cost: p.total_cost,
    quantity: p.quantity,
    avgCost: p.avg_cost,
    currentPrice: p.current_price,
    weekLow52: p.week_52_low,
    weekHigh52: p.week_52_high,
    pe: p.pe,
    forwardPE: p.forward_pe,
    todayReturn: p.today_return,
    oneWeekReturn: p.one_week_return,
    oneMonthReturn: p.one_month_return,
    ytdReturn: p.ytd_return,
    threeYrReturn: p.three_year_return,
    fiveYrReturn: p.five_year_return,
    tenYrReturn: p.ten_year_return,
    fcf: p.fcf,
    fcfInterpretation: p.fcf_interpretation,
    evToEbitda: p.ev_to_ebitda,
    evToEbitdaInterpretation: p.ev_to_ebitda_interpretation,
    debtToEquity: p.debt_to_equity,
    debtToEquityInterpretation: p.debt_to_equity_interpretation,
    cashFlowQuality: p.cash_flow_quality,
    cashFlowQualityInterpretation: p.cash_flow_quality_interpretation,
    marketCap: p.market_cap,
    marketCapInterpretation: p.market_cap_interpretation,
    priceToSales: p.price_to_sales,
    priceToSalesInterpretation: p.price_to_sales_interpretation,
    priceToBook: p.price_to_book,
    priceToBookInterpretation: p.price_to_book_interpretation,
    fcfYield: p.fcf_yield,
    fcfYieldInterpretation: p.fcf_yield_interpretation,
    profitMargin: p.profit_margin,
    profitMarginInterpretation: p.profit_margin_interpretation,
    operatingMargin: p.operating_margin,
    operatingMarginInterpretation: p.operating_margin_interpretation,
    quarterlyEarningsGrowth: p.quarterly_earnings_growth,
    quarterlyEarningsGrowthInterpretation: p.quarterly_earnings_growth_interpretation,
    quarterlyRevenueGrowth: p.quarterly_revenue_growth,
    quarterlyRevenueGrowthInterpretation: p.quarterly_revenue_growth_interpretation,
    cash: p.cash,
    cashInterpretation: p.cash_interpretation,
    debt: p.debt,
    debtInterpretation: p.debt_interpretation,
    net: p.net,
    dividendYield: p.dividend_yield,
    dividendYieldInterpretation: p.dividend_yield_interpretation,
    payoutRatio: p.payout_ratio,
    payoutRatioInterpretation: p.payout_ratio_interpretation,
    payoutDate: p.payout_date,
    payoutDateInterpretation: p.payout_date_interpretation,
    analystRating: p.analyst_rating,
    analystScore: p.analyst_score,
    ter: p.ter,
    terInterpretation: p.ter_interpretation,
    quoteType: p.quote_type,
    bid: p.bid,
    ask: p.ask,
    spread: p.spread,
    spreadPct: p.spread_pct,
    marketState: p.market_state,
    topHoldings: p.top_holdings,
    sector: p.sector,
    sectorPe: p.sector_pe,
    peVsSector: p.pe_vs_sector,
    sectorEvToEbitda: p.sector_ev_to_ebitda,
    evToEbitdaVsSector: p.ev_to_ebitda_vs_sector,
    sectorPeerCount: p.sector_peer_count,
    healthRating: p.health_rating,
    healthReason: p.health_reason,
    valuationRating: p.valuation_rating,
    valuationReason: p.valuation_reason,
  }
}

function mapYearStat(p: RawPeriod): YearStat {
  return {
    label: p.label,
    gainPct: p.gain_pct,
    rPnl: p.realized_pnl,
    divs: p.dividends_net,
    deposits: p.deposits,
    transferIn: p.transfer_in,
    transferOut: p.transfer_out,
    buyVol: p.buy_volume,
    sellVol: p.sell_volume,
  }
}

function mapDividend(d: {
  symbol: string
  gross: number
  tax_withheld: number
  net: number
}): DividendBySymbol {
  return { symbol: d.symbol, gross: d.gross, taxWithheld: d.tax_withheld, net: d.net }
}

function mapBroker(b: RawBroker): BrokerData {
  return {
    name: b.name,
    currency: b.base_currency,
    cashBalance: b.cash_balance ?? 0,
    allTimeGain: b.all_time.gain_pct,
    allTimeRPnl: b.all_time.realized_pnl,
    ytdGain: b.ytd.gain_pct,
    ytdRPnl: b.ytd.realized_pnl,
    ytdDivs: b.ytd.dividends_net,
    mtdGain: b.mtd.gain_pct,
    mtdRPnl: b.mtd.realized_pnl,
    deposits: b.all_time.deposits,
    withdrawals: b.all_time.withdrawals,
    transferIn: b.all_time.transfer_in,
    transferOut: b.all_time.transfer_out,
    dividends: b.all_time.dividends_net,
    buyVol: b.all_time.buy_volume,
    sellVol: b.all_time.sell_volume,
    positions: b.open_positions.map(mapPosition),
    realizedBySymbol: b.realized_pnl_by_symbol,
    byYear: b.by_year.map(mapYearStat),
    dividendsBySymbol: b.dividends_by_symbol.map(mapDividend),
  }
}

const CACHE_KEY = "brokers-sync:portfolio"

export function cacheRawPortfolio(raw: RawPortfolio): void {
  try {
    localStorage.setItem(CACHE_KEY, JSON.stringify(raw))
  } catch {
    /* quota exceeded */
  }
}

export function loadCachedPortfolio(): PortfolioData | null {
  try {
    const raw = localStorage.getItem(CACHE_KEY)
    if (!raw) return null
    return mapRawPortfolio(JSON.parse(raw) as RawPortfolio)
  } catch {
    return null
  }
}

export async function uploadZip(
  blob: Blob,
  name: string,
  onLog?: (line: string) => void,
): Promise<RawPortfolio | null> {
  // An empty blob still produces a valid multipart header, so the server
  // reports a confusing "multipart: NextPart: EOF" instead of the real problem.
  if (blob.size === 0) throw new Error(`${name} is empty — re-upload the ZIP file`)

  const fd = new FormData()
  fd.append("file", blob, name)
  const res = await fetch("/api/upload/zip", { method: "POST", body: fd })
  if (!res.ok || !res.body) throw new Error(`Server returned ${res.status} ${res.statusText}`)

  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  let buf = ""

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buf += decoder.decode(value, { stream: true })
    const parts = buf.split("\n\n")
    buf = parts.pop() ?? ""
    for (const part of parts) {
      const dataLine = part.split("\n").find((l) => l.startsWith("data: "))
      if (!dataLine) continue
      let ev: {
        type: string
        line?: string
        success?: boolean
        report?: unknown
        error?: string
      } | null = null
      try {
        ev = JSON.parse(dataLine.slice(6))
      } catch {
        /* ignore malformed */
      }
      if (!ev) continue
      if (ev.type === "log" && ev.line != null) onLog?.(ev.line)
      else if (ev.type === "done") {
        if (!ev.success) throw new Error(ev.error ?? "Import failed")
        return ev.report ? (ev.report as RawPortfolio) : null
      }
    }
  }
  return null
}

export interface TickerSearchResult {
  symbol: string
  name: string
  exchange: string
  type: string
}

// searchSymbols hits the backend Yahoo-search proxy for the autocomplete dropdown.
export async function searchSymbols(
  query: string,
  signal?: AbortSignal,
): Promise<TickerSearchResult[]> {
  const res = await fetch(`/api/search?q=${encodeURIComponent(query)}`, { signal })
  if (!res.ok) throw new Error(`Search failed (${res.status})`)
  const ct = res.headers.get("content-type") ?? ""
  if (!ct.includes("application/json")) throw new Error("Search unavailable")
  return (await res.json()) as TickerSearchResult[]
}

export interface NewsItem {
  title: string
  link: string
}

// fetchNews fetches today's Yahoo Finance headlines for a symbol.
export async function fetchNews(symbol: string, signal?: AbortSignal): Promise<NewsItem[]> {
  const res = await fetch(`/api/news/${encodeURIComponent(symbol)}`, { signal })
  if (!res.ok) throw new Error(`News failed (${res.status})`)
  const ct = res.headers.get("content-type") ?? ""
  if (!ct.includes("application/json")) throw new Error("News unavailable")
  return (await res.json()) as NewsItem[]
}

export interface Candle {
  t: number
  o: number
  h: number
  l: number
  c: number
  v: number
}

export interface HistoryData {
  candles: Candle[]
  ma: (number | null)[]
}

// fetchHistory fetches OHLC candles + the aligned 21-week MA for the lookup chart.
export async function fetchHistory(
  symbol: string,
  range: string,
  interval: string,
  signal?: AbortSignal,
): Promise<HistoryData> {
  const res = await fetch(
    `/api/history/${encodeURIComponent(symbol)}?range=${range}&interval=${interval}`,
    { signal },
  )
  if (!res.ok) throw new Error(`History failed (${res.status})`)
  const ct = res.headers.get("content-type") ?? ""
  if (!ct.includes("application/json")) throw new Error("History unavailable")
  const data = (await res.json()) as HistoryData
  return { candles: data.candles ?? [], ma: data.ma ?? [] }
}

// fetchTicker fetches fundamentals for an arbitrary symbol (need not be held).
export async function fetchTicker(symbol: string): Promise<Position> {
  const res = await fetch(`/api/ticker/${encodeURIComponent(symbol)}`)
  if (!res.ok) {
    if (res.status === 404) throw new Error(`No data found for "${symbol}"`)
    throw new Error(`Lookup failed (${res.status})`)
  }
  const ct = res.headers.get("content-type") ?? ""
  if (!ct.includes("application/json")) throw new Error("Lookup unavailable")
  return mapPosition((await res.json()) as RawPosition)
}

export async function fetchPortfolioData(): Promise<PortfolioData | null> {
  const res = await fetch("/data/result.json")
  if (!res.ok) return loadCachedPortfolio()
  // CloudFront maps 403/404 to index.html (200) — guard against parsing HTML as JSON
  const ct = res.headers.get("content-type") ?? ""
  if (!ct.includes("application/json")) return loadCachedPortfolio()
  const raw: RawPortfolio = await res.json()
  return mapRawPortfolio(raw)
}

export function mapRawPortfolio(raw: RawPortfolio): PortfolioData {
  const topRPnlMap = new Map<string, number>()
  for (const b of raw.brokers) {
    for (const r of b.realized_pnl_by_symbol) {
      topRPnlMap.set(r.symbol, (topRPnlMap.get(r.symbol) ?? 0) + r.pnl)
    }
  }
  const topRPnl = Array.from(topRPnlMap.entries())
    .map(([symbol, pnl]) => ({ symbol, pnl }))
    .sort((a, b) => b.pnl - a.pnl)

  const topDivs = raw.dividends_by_symbol.map(mapDividend).sort((a, b) => b.net - a.net)

  return {
    generatedAt: raw.generated_at,
    baseCurrency: raw.base_currency,
    cashBalance: raw.cash_balance ?? 0,
    brokers: raw.brokers.map(mapBroker),
    allTime: mapPeriod(raw.all_time),
    ytd: mapPeriod(raw.ytd),
    mtd: mapPeriod(raw.mtd),
    byYear: raw.by_year.map(mapYearStat),
    openPositions: raw.open_positions.map(mapPosition),
    topRPnl,
    topDivs,
    divsByMonth: (raw.dividends_by_month ?? []).map((m) => ({
      label: m.label,
      divs: m.dividends_net,
    })),
    transactions: raw.transactions ?? [],
    benchmarks: raw.benchmarks && {
      indices: raw.benchmarks.indices,
      months: raw.benchmarks.months,
      investedSeries: raw.benchmarks.invested_series,
      series: raw.benchmarks.series,
      proceeds: raw.benchmarks.proceeds,
    },
  }
}
