import { useState, useEffect, useMemo } from 'react'
import { fetchKeeperStatus } from '../api/keeper'
import type { KeeperStatus as KeeperStatusType } from '../api/keeper'

// ---------------------------------------------------------------------------
// Only show pools that PriceChart monitors (matches useAllPriceHistory.ts).
// The keeper tracks more pools internally, but the UI only cares about the
// five pairs visible on the PriceChart page.
// ---------------------------------------------------------------------------

const CHART_POOLS = new Set([
  'btc_usdt|v2',
  'btc_usdt|v3',
  'btc_usdt|v4',
  'eth_usdt|v4',
  'eth_btc|v4',
])

function normalizePair(pair: string): string {
  return pair.toLowerCase().replaceAll('-', '_')
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function KeeperStatus() {
  const [status, setStatus] = useState<KeeperStatusType | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false

    async function load() {
      setLoading(true)
      setError(null)
      try {
        const data = await fetchKeeperStatus()
        if (!cancelled) setStatus(data)
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : 'Failed to load keeper status'
        if (!cancelled) setError(msg)
      } finally {
        if (!cancelled) setLoading(false)
      }
    }

    load()
    const interval = setInterval(load, 15_000)
    return () => {
      cancelled = true
      clearInterval(interval)
    }
  }, [])

  const visiblePools = useMemo(() => {
    if (!status) return []
    return status.pools.filter((p) =>
      CHART_POOLS.has(`${normalizePair(p.pair)}|${p.pool_version}`),
    )
  }, [status])

  if (loading) {
    return (
      <div className="keeper-status">
        <div className="price-chart__loading">Keeper is catching its breath...</div>
      </div>
    )
  }

  if (error) {
    return (
      <div className="keeper-status">
        <div className="price-chart__error" role="alert">
          {error}
        </div>
      </div>
    )
  }

  if (!status) return null

  return (
    <div className="keeper-status">
      <div className="section-header">
        <div>
          <h1 className="section-title">Keeper Status</h1>
          <p className="section-subtitle">
            Real-time monitoring and correction engine
          </p>
        </div>
      </div>

      {/* Summary cards */}
      <div className="keeper-summary">
        <div className="keeper-summary__card">
          <span className="keeper-summary__label">Status</span>
          <span
            className={`keeper-summary__value keeper-summary__value--${status.status === 'running' ? 'up' : 'down'}`}
          >
            {status.status}
          </span>
        </div>
        <div className="keeper-summary__card">
          <span className="keeper-summary__label">Last Checked Block</span>
          <span className="keeper-summary__value keeper-summary__value--mono">
            {status.last_checked_block.toLocaleString()}
          </span>
        </div>
        <div className="keeper-summary__card">
          <span className="keeper-summary__label">Tracked Pools</span>
          <span className="keeper-summary__value">
            {visiblePools.length}
          </span>
        </div>
      </div>

      {/* Pool table */}
      <div className="chart-section">
        <h3 className="keeper-table__title">Pool Deviations</h3>
        {visiblePools.length === 0 ? (
          <div className="data-table__empty">No pools to watch yet.</div>
        ) : (
          <div className="data-table-wrapper">
            <table className="data-table">
              <thead>
                <tr>
                  <th>Pair</th>
                  <th>Version</th>
                  <th>Deviation</th>
                  <th>Last Correction</th>
                </tr>
              </thead>
              <tbody>
                {visiblePools.map((pool, i) => (
                  <tr key={i}>
                    <td>{pool.pair}</td>
                    <td>{pool.pool_version}</td>
                    <td>
                      <span
                        className={
                          Math.abs(pool.deviation) > 0.01
                            ? 'keeper-deviation--high'
                            : 'keeper-deviation--normal'
                        }
                      >
                        {(pool.deviation * 100).toFixed(4)}%
                      </span>
                    </td>
                    <td className="data-table__mono">
                      {pool.last_correction_time || '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  )
}
