import { useState, useEffect } from 'react'
import { useWalletContext } from './wallet/WalletProvider'
import { fetchTransactions } from '../api/keeper'
import type { TransactionEntry } from '../api/keeper'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function truncateAddress(address: string): string {
  return `${address.slice(0, 6)}...${address.slice(-4)}`
}

function truncateHash(hash: string): string {
  return `${hash.slice(0, 10)}...${hash.slice(-6)}`
}

function formatTimestamp(ts: string): string {
  return new Date(ts).toLocaleString()
}

function formatWei(wei: string): string {
  const value = Number(wei) / 1e18
  return value.toFixed(4)
}

const EXPLORER_URL = 'https://sepolia.etherscan.io/tx'

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function TransactionHistory() {
  const { account, isConnected } = useWalletContext()
  const [transactions, setTransactions] = useState<TransactionEntry[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    let cancelled = false

    async function load() {
      try {
        const result = await fetchTransactions(account ?? undefined)
        if (!cancelled) {
          setTransactions(result)
          setLoading(false)
        }
      } catch (err: unknown) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Failed to load transactions')
          setLoading(false)
        }
      }
    }

    load()
    return () => { cancelled = true }
  }, [account])

  if (loading) return <div className="data-table__loading">Loading...</div>
  if (error) return <div className="data-table__error">{error}</div>
  if (transactions.length === 0) {
    return (
      <div className="data-table__empty">
        <p>No transactions found</p>
        {!isConnected && (
          <p className="data-table__hint">Connect your wallet and perform a swap to see your transaction history.</p>
        )}
      </div>
    )
  }

  return (
    <div className="data-table-wrapper">
      <table className="data-table">
        <thead>
          <tr>
            <th>Block</th>
            <th>TxHash</th>
            <th>Sender</th>
            <th>Amount0 In</th>
            <th>Amount1 In</th>
            <th>Amount0 Out</th>
            <th>Amount1 Out</th>
            <th>Time</th>
          </tr>
        </thead>
        <tbody>
          {transactions.map((tx) => (
            <tr key={`${tx.tx_hash}-${tx.log_index}`}>
              <td>{tx.block_number}</td>
              <td className="data-table__mono">
                <a
                  href={`${EXPLORER_URL}/${tx.tx_hash}`}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {truncateHash(tx.tx_hash)}
                </a>
              </td>
              <td className="data-table__mono">
                {truncateAddress(tx.sender)}
              </td>
              <td>{formatWei(tx.amount0_in)}</td>
              <td>{formatWei(tx.amount1_in)}</td>
              <td>{formatWei(tx.amount0_out)}</td>
              <td>{formatWei(tx.amount1_out)}</td>
              <td>{formatTimestamp(tx.timestamp)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}