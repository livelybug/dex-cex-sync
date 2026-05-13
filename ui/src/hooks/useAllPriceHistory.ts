import { useState, useEffect, useCallback, useRef } from 'react'
import { fetchPriceHistory, type PriceDataPoint } from '../api/keeper'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export interface ChartDataPoint {
  time: string
  chainPrice: number
  binancePrice: number
}

export interface PoolData {
  data: ChartDataPoint[]
  loading: boolean
  error: string | null
}

// Key = "pair|pool" e.g. "BTC-USDT|v3"
export type PriceCache = Record<string, PoolData>

// ---------------------------------------------------------------------------
// All pools to fetch (matches PairSelector POOLS)
// ---------------------------------------------------------------------------

const ALL_POOLS = [
  { pair: 'BTC-USDT', pool: 'v2' },
  { pair: 'BTC-USDT', pool: 'v3' },
  { pair: 'BTC-USDT', pool: 'v4' },
  { pair: 'ETH-USDT', pool: 'v4' },
  { pair: 'ETH-BTC', pool: 'v4' },
] as const

export function poolKey(pair: string, pool: string): string {
  return `${pair}|${pool}`
}

// ---------------------------------------------------------------------------
// Format timestamp for chart display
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

function toChartData(points: PriceDataPoint[]): ChartDataPoint[] {
  return points.map((p) => ({
    time: formatTime(p.timestamp),
    chainPrice: p.chain_price,
    binancePrice: p.binance_price,
  }))
}

// ---------------------------------------------------------------------------
// Hook: fetches all 5 pools in parallel, polls every 15s
// ---------------------------------------------------------------------------

export function useAllPriceHistory(): PriceCache {
  const [cache, setCache] = useState<PriceCache>(() => {
    const initial: PriceCache = {}
    for (const { pair, pool } of ALL_POOLS) {
      initial[poolKey(pair, pool)] = { data: [], loading: true, error: null }
    }
    return initial
  })

  // Track last timestamp per pool for incremental updates
  const lastTsRef = useRef<Record<string, string | null>>({})

  const loadAll = useCallback(async () => {
    const results = await Promise.allSettled(
      ALL_POOLS.map(async ({ pair, pool }) => {
        const key = poolKey(pair, pool)
        try {
          const points = await fetchPriceHistory(pair, pool, 1)
          return { key, points }
        } catch (err: unknown) {
          const msg = err instanceof Error ? err.message : 'Failed to load prices'
          return { key, error: msg }
        }
      }),
    )

    setCache((prev) => {
      const next = { ...prev }
      for (const result of results) {
        if (result.status === 'fulfilled') {
          const val = result.value
          const key = val.key

          if ('error' in val) {
            next[key] = { data: prev[key]?.data ?? [], loading: false, error: val.error ?? null }
          } else {
            const points = val.points
            if (points.length === 0) {
              next[key] = { data: prev[key]?.data ?? [], loading: false, error: null }
              continue
            }

            const lastTs = lastTsRef.current[key]
            const newPoints = lastTs
              ? points.filter((p) => p.timestamp > lastTs)
              : points

            const mapped = toChartData(newPoints)
            const existing = prev[key]?.data ?? []
            const merged = lastTs ? [...existing, ...mapped] : mapped

            lastTsRef.current[key] = points[points.length - 1].timestamp

            next[key] = {
              data: merged.slice(-500),
              loading: false,
              error: null,
            }
          }
        }
      }
      return next
    })
  }, [])

  // Initial load + polling
  useEffect(() => {
    loadAll()
    const interval = setInterval(loadAll, 15_000)
    return () => clearInterval(interval)
  }, [loadAll])

  return cache
}
