// ---------------------------------------------------------------------------
// Keeper API client
// Fetches price history, balances, transactions, and keeper status
// from the Go Keeper HTTP API.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export interface PriceDataPoint {
  pool_address: string
  pool_version: string
  pair: string
  chain_price: number
  binance_price: number
  deviation: number
  block_number: number
  timestamp: string
}

export interface BalanceEntry {
  address: string
  balances: {
    btc_beta: string
    eth_beta: string
    usdt_beta: string
  }
}

export interface TransactionEntry {
  block_number: number
  tx_hash: string
  log_index: number
  pool_address: string
  sender: string
  amount0_in: string
  amount1_in: string
  amount0_out: string
  amount1_out: string
  timestamp: string
}

export interface KeeperPoolStatus {
  pair: string
  pool_version: string
  deviation: number
  last_correction_time: string
}

export interface KeeperStatus {
  status: string
  last_checked_block: number
  pools: KeeperPoolStatus[]
}

// ---------------------------------------------------------------------------
// Config
// ---------------------------------------------------------------------------

const BASE_URL: string =
  import.meta.env.VITE_KEEPER_API_URL || 'http://localhost:8080'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

async function request<T>(path: string): Promise<T> {
  const url = `${BASE_URL}${path}`
  const res = await fetch(url)
  if (!res.ok) {
    throw new Error(`Keeper API error: ${res.status} ${res.statusText}`)
  }
  return res.json() as Promise<T>
}

// ---------------------------------------------------------------------------
// Public API
// ---------------------------------------------------------------------------

export async function fetchPriceHistory(
  pair: string,
  pool?: string,
  hours?: number,
): Promise<PriceDataPoint[]> {
  const params = new URLSearchParams({ pair })
  if (pool) params.set('pool', pool)
  if (hours) params.set('hours', String(hours))
  return request<PriceDataPoint[]>(`/api/price-history?${params}`)
}

export async function fetchBalances(address?: string): Promise<BalanceEntry[]> {
  const params = address ? `?address=${encodeURIComponent(address)}` : ''
  return request<BalanceEntry[]>(`/api/balances${params}`)
}

export async function fetchTransactions(
  address?: string,
): Promise<TransactionEntry[]> {
  const params = address ? `?address=${encodeURIComponent(address)}` : ''
  return request<TransactionEntry[]>(`/api/transactions${params}`)
}

export async function fetchKeeperStatus(): Promise<KeeperStatus> {
  return request<KeeperStatus>('/api/keeper-status')
}