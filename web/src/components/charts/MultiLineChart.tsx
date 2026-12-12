import type { ChartType, TooltipItem } from "chart.js"
import { useChart } from "./useChart"
import { chartDefaults } from "../../lib/chartDefaults"

export interface MultiLineSeries {
  label: string
  data: (number | null)[]
  color: string
  dashed?: boolean
}

interface MultiLineChartProps {
  labels: string[]
  series: MultiLineSeries[]
  endPoint?: { label: string; value: number; color: string }
  height?: number
  formatValue?: (v: number) => string
}

export function MultiLineChart({
  labels,
  series,
  endPoint,
  height = 200,
  formatValue,
}: MultiLineChartProps) {
  const fmt = (v: number) => (formatValue ? formatValue(v) : `$${Math.round(v).toLocaleString()}`)

  const lineDatasets = series.map((s) => ({
    label: s.label,
    data: s.data,
    borderColor: s.color,
    backgroundColor: s.color,
    borderWidth: 2,
    borderDash: s.dashed ? [5, 4] : [],
    pointRadius: 0,
    pointHoverRadius: 4,
    tension: 0.35,
  }))

  const endPointDatasets = endPoint
    ? [
        {
          label: endPoint.label,
          data: labels.map((_, i) => (i === labels.length - 1 ? endPoint.value : null)),
          borderColor: endPoint.color,
          backgroundColor: endPoint.color,
          showLine: false,
          pointRadius: 5,
          pointHoverRadius: 6,
          pointBorderColor: "#090f1c",
          pointBorderWidth: 1.5,
        },
      ]
    : []

  const ref = useChart<ChartType>({
    type: "line",
    data: { labels, datasets: [...lineDatasets, ...endPointDatasets] },
    options: {
      ...chartDefaults,
      interaction: { mode: "index", intersect: false },
      plugins: {
        ...chartDefaults.plugins,
        legend: {
          display: true,
          position: "bottom",
          labels: {
            color: "rgba(238,238,248,0.55)",
            font: { size: 10, family: "DM Sans" },
            boxWidth: 10,
            boxHeight: 2,
          },
        },
        tooltip: {
          ...((chartDefaults.plugins as Record<string, unknown>)["tooltip"] as object),
          filter: (item: TooltipItem<"line">) => item.parsed.y != null,
          callbacks: {
            label: (ctx: TooltipItem<"line">) => `${ctx.dataset.label}: ${fmt(ctx.parsed.y ?? 0)}`,
          },
        },
      },
      scales: {
        x: chartDefaults.scales?.["x"],
        y: {
          ...chartDefaults.scales?.["y"],
          ticks: {
            ...((chartDefaults.scales?.["y"] as Record<string, unknown>)?.["ticks"] as object),
            callback: (v: number | string) => {
              const n = Number(v)
              if (formatValue) return formatValue(n)
              return n >= 1000 ? "$" + (n / 1000).toFixed(0) + "k" : "$" + n
            },
          },
        },
      },
    },
  })

  return (
    <div style={{ position: "relative", height }}>
      <canvas ref={ref} />
    </div>
  )
}
