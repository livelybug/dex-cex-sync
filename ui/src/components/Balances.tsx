import { useState, useEffect } from 'react'
import { fetchBalances } from '../api/keeper'
import type { BalanceEntry } from '../api/keeper'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function formatWei(wei: string): string {
  const value = Number(wei) / 1e18
  return value.toFixed(4)
}

function truncateAddress(address: string): string {
  return `${address.slice(0, 6)}...${address.slice(-4)}`
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function Balances() {
  const [balances, setBalances] = useState<BalanceEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false

    async function load() {
      try {
        const result = await fetchBalances()
        if (!cancelled) {
          setBalances(result)
          setLoading(false)
        }
      } catch (err: unknown) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Failed to load balances')
          setLoading(false)
        }
      }
    }

    load()
    return () => { cancelled = true }
  }, [])

  if (loading) return <div className="data-table__loading">Loading...</div>
  if (error) return <div className="data-table__error">{error}</div>
  if (balances.length === 0) {
    return <div className="data-table__empty">No balance data available</div>
  }

  return (
    <div className="data-table-wrapper">
      <table className="data-table">
        <thead>
          <tr>
            <th>Address</th>
            <th>BTC-Beta</th>
            <th>ETH-Beta</th>
            <th>USDT-Beta</th>
          </tr>
        </thead>
        <tbody>
          {balances.map((entry) => (
            <tr key={entry.address}>
              <td className="data-table__mono">
                {truncateAddress(entry.address)}
              </td>
              <td>{formatWei(entry.balances.btc_beta)}</td>
              <td>{formatWei(entry.balances.eth_beta)}</td>
              <td>{formatWei(entry.balances.usdt_beta)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}