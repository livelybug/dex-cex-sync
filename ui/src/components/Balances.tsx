import { useState, useEffect } from 'react'
import { useWalletContext } from './wallet/WalletProvider'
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
  const { account, isConnected } = useWalletContext()
  const [balances, setBalances] = useState<BalanceEntry[]>([])
  const [myBalance, setMyBalance] = useState<BalanceEntry | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false

    async function load() {
      try {
        const [globalResult, myResult] = await Promise.allSettled([
          fetchBalances(),
          isConnected && account ? fetchBalances(account) : Promise.resolve([]),
        ])

        if (cancelled) return

        const global = globalResult.status === 'fulfilled' ? globalResult.value : []
        const mine = myResult.status === 'fulfilled' && myResult.value.length > 0 ? myResult.value[0] : null

        setBalances(global)
        setMyBalance(mine)
        setLoading(false)
      } catch (err: unknown) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Failed to load balances')
          setLoading(false)
        }
      }
    }

    load()
    return () => { cancelled = true }
  }, [account, isConnected])

  if (loading) return <div className="data-table__loading">Loading...</div>
  if (error) return <div className="data-table__error">{error}</div>

  const hasGlobalBalances = balances.length > 0
  const hasMyBalance = myBalance !== null

  if (!hasGlobalBalances && !hasMyBalance) {
    return (
      <div className="data-table__empty">
        <p>No balance data available</p>
        {!isConnected && (
          <p className="data-table__hint">Connect your wallet to see your token balances.</p>
        )}
      </div>
    )
  }

  return (
    <div className="data-table-wrapper">
      {hasMyBalance && (
        <div className="data-table-section">
          <h3 className="data-table__section-title">My Wallet</h3>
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
              <tr>
                <td className="data-table__mono">
                  {truncateAddress(myBalance.address)}
                </td>
                <td>{formatWei(myBalance.balances.btc_beta)}</td>
                <td>{formatWei(myBalance.balances.eth_beta)}</td>
                <td>{formatWei(myBalance.balances.usdt_beta)}</td>
              </tr>
            </tbody>
          </table>
        </div>
      )}

      {hasGlobalBalances && (
        <div className="data-table-section">
          <h3 className="data-table__section-title">All Traders</h3>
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
      )}
    </div>
  )
}