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
  formatValue: (v: number) => string
}

export function MultiLineChart({
  labels,
  series,
  endPoint,
  height = 200,
  formatValue,
}: MultiLineChartProps) {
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

  const xTicks = (
    chartDefaults.scales as Record<
      string,
      { ticks: { color: string; font: { size: number; family: string } } }
    >
  )["x"].ticks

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
            color: xTicks.color,
            font: xTicks.font,
            boxWidth: 10,
            boxHeight: 2,
          },
        },
        tooltip: {
          ...((chartDefaults.plugins as Record<string, unknown>)["tooltip"] as object),
          filter: (item: TooltipItem<ChartType>) => item.raw != null,
          callbacks: {
            label: (ctx: TooltipItem<ChartType>) =>
              `${ctx.dataset.label}: ${formatValue(Number(ctx.raw))}`,
          },
        },
      },
      scales: {
        x: chartDefaults.scales?.["x"],
        y: {
          ...chartDefaults.scales?.["y"],
          ticks: {
            ...((chartDefaults.scales?.["y"] as Record<string, unknown>)?.["ticks"] as object),
            callback: (v: number | string) => formatValue(Number(v)),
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
