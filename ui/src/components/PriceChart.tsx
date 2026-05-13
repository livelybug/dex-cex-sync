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
        <p key={entry.name} style={{ color: entry.color, padding: '4px 0', margin: 0 }}>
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
    <div className="price-chart" style={{ width: '100%', height: '100%', minHeight: 400 }}>
      <ResponsiveContainer width="100%" height="100%">
        <LineChart data={data} margin={{ top: 10, right: 20, bottom: 10, left: 10 }}>
          <XAxis
            dataKey="time"
            tick={{ fontSize: 11, fill: '#94A3B8', fontFamily: '"JetBrains Mono", monospace' }}
            tickLine={false}
            axisLine={{ stroke: 'rgba(255,255,255,0.08)' }}
            dy={10}
          />
          <YAxis
            tick={{ fontSize: 11, fill: '#94A3B8', fontFamily: '"JetBrains Mono", monospace' }}
            tickLine={false}
            axisLine={{ stroke: 'rgba(255,255,255,0.08)' }}
            width={70}
            domain={['auto', 'auto']}
            dx={-10}
          />
          <Tooltip content={<ChartTooltip />} cursor={{ stroke: 'rgba(255,255,255,0.1)', strokeWidth: 1 }} />
          <Legend
            wrapperStyle={{ fontSize: 12, color: '#94A3B8', fontFamily: '"JetBrains Mono", monospace', paddingTop: '20px' }}
          />
          <Line
            type="monotone"
            dataKey="chainPrice"
            name="Chain Price"
            stroke="#3B82F6"
            strokeWidth={3}
            dot={false}
            activeDot={{ r: 5, fill: '#3B82F6', stroke: '#02040A', strokeWidth: 2 }}
          />
          <Line
            type="monotone"
            dataKey="binancePrice"
            name="Binance Price"
            stroke="#00FFB2"
            strokeWidth={2}
            dot={false}
            activeDot={{ r: 4, fill: '#00FFB2', stroke: '#02040A', strokeWidth: 2 }}
            strokeDasharray="4 4"
          />
        </LineChart>
      </ResponsiveContainer>
    </div>
  )
}