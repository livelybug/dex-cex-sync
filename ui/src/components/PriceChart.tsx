import { useState, useEffect, useCallback, useRef } from 'react'
import {
  LineChart,
  Line,
  XAxis,
  YAxis,
  Tooltip,
  Legend,
  ResponsiveContainer,
} from 'recharts'
import { fetchPriceHistory } from '../api/keeper'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface PriceChartProps {
  pair: string
  pool?: string
}

interface ChartDataPoint {
  time: string
  chainPrice: number
  binancePrice: number
}

// ---------------------------------------------------------------------------
// Time formatter
// ---------------------------------------------------------------------------

function formatTime(timestamp: string): string {
  const date = new Date(timestamp)
  return date.toLocaleTimeString('en-US', {
    hour12: false,
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

// ---------------------------------------------------------------------------
// Tooltip
// ---------------------------------------------------------------------------

interface TooltipPayloadEntry {
  name: string
  value: number
  color: string
}

interface CustomTooltipProps {
  active?: boolean
  label?: string
  payload?: TooltipPayloadEntry[]
}

function ChartTooltip({ active, label, payload }: CustomTooltipProps) {
  if (!active || !payload?.length) return null

  return (
    <div className="chart-tooltip">
      <p className="chart-tooltip__label">{label}</p>
      {payload.map((entry) => (
        <p key={entry.name} style={{ color: entry.color }}>
          {entry.name}: {entry.value.toFixed(2)}
        </p>
      ))}
    </div>
  )
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function PriceChart({ pair, pool }: PriceChartProps) {
  const [data, setData] = useState<ChartDataPoint[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const lastTimestampRef = useRef<string | null>(null)

  const loadData = useCallback(async () => {
    try {
      const points = await fetchPriceHistory(pair, pool, 1)

      if (points.length === 0) {
        setLoading(false)
        return
      }

      setData((prev) => {
        const newPoints = lastTimestampRef.current
          ? points.filter(
              (p) => p.timestamp > lastTimestampRef.current!,
            )
          : points

        if (newPoints.length === 0) return prev

        const mapped = newPoints.map((p): ChartDataPoint => ({
          time: formatTime(p.timestamp),
          chainPrice: p.chain_price,
          binancePrice: p.binance_price,
        }))

        const updated = lastTimestampRef.current
          ? [...prev, ...mapped]
          : mapped

        lastTimestampRef.current =
          points[points.length - 1].timestamp

        return updated.slice(-500)
      })

      setLoading(false)
      setError(null)
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : 'Failed to load prices'
      setError(msg)
      setLoading(false)
    }
  }, [pair, pool])

  useEffect(() => {
    setData([])
    lastTimestampRef.current = null
    setLoading(true)
    setError(null)
    loadData()
  }, [pair, pool, loadData])

  useEffect(() => {
    const interval = setInterval(loadData, 15_000)
    return () => clearInterval(interval)
  }, [loadData])

  if (loading && data.length === 0) {
    return <div className="price-chart__loading">Loading price data...</div>
  }

  if (error && data.length === 0) {
    return <div className="price-chart__error">{error}</div>
  }

  if (data.length === 0) {
    return <div className="price-chart__empty">No data available</div>
  }

  return (
    <div className="price-chart">
      <ResponsiveContainer width="100%" height={320}>
        <LineChart data={data} margin={{ top: 5, right: 20, bottom: 5, left: 10 }}>
          <XAxis
            dataKey="time"
            tick={{ fontSize: 11, fill: '#8899aa' }}
            tickLine={false}
            axisLine={{ stroke: '#1e2535' }}
          />
          <YAxis
            tick={{ fontSize: 11, fill: '#8899aa' }}
            tickLine={false}
            axisLine={{ stroke: '#1e2535' }}
            width={70}
            domain={['auto', 'auto']}
          />
          <Tooltip content={<ChartTooltip />} />
          <Legend
            wrapperStyle={{ fontSize: 12, color: '#8899aa' }}
          />
          <Line
            type="monotone"
            dataKey="chainPrice"
            name="Chain Price"
            stroke="#3b82f6"
            strokeWidth={2}
            dot={false}
            activeDot={{ r: 3 }}
          />
          <Line
            type="monotone"
            dataKey="binancePrice"
            name="Binance Price"
            stroke="#10b981"
            strokeWidth={2}
            dot={false}
            activeDot={{ r: 3 }}
            strokeDasharray="5 3"
          />
        </LineChart>
      </ResponsiveContainer>
    </div>
  )
}