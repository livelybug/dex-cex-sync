import { LineChart, Line, XAxis, YAxis, Tooltip, Legend, ResponsiveContainer } from 'recharts'
import type { ChartDataPoint } from '../hooks/useAllPriceHistory'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

interface PriceChartProps {
  data: ChartDataPoint[]
  loading: boolean
  error: string | null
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
// Y domain: pad by 5% and round to 1 significant digit so ticks stay readable.
// 'auto' would floor a wide range (e.g. V2's 8k chain vs 83k Binance prices)
// down to 0, making the lower line visually read as zero.
// ---------------------------------------------------------------------------

const floorSig = (v: number): number => {
  if (v <= 0) return v
  const m = 10 ** Math.floor(Math.log10(v))
  return Math.floor(v / m) * m
}

const ceilSig = (v: number): number => {
  if (v <= 0) return v
  const m = 10 ** Math.floor(Math.log10(v))
  return Math.ceil(v / m) * m
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function PriceChart({ data, loading, error }: PriceChartProps) {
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
            domain={[(min: number) => floorSig(min * 0.95), (max: number) => ceilSig(max * 1.05)]}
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