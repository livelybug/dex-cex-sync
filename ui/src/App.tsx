import { useState, useEffect, useCallback } from 'react'
import { Layout } from './components/layout/Layout'
import { PairSelector } from './components/PairSelector'
import { PriceChart } from './components/PriceChart'
import { Balances } from './components/Balances'
import { TransactionHistory } from './components/TransactionHistory'
import { Swap } from './components/Swap'
import { KeeperStatus } from './components/KeeperStatus'
import './App.css'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

type TabId = 'balances' | 'history'
type PageId = 'dashboard' | 'swap' | 'keeper'

// ---------------------------------------------------------------------------
// Hash routing helpers
// ---------------------------------------------------------------------------

function getPageFromHash(): PageId {
  const hash = window.location.hash.slice(1)
  if (hash === 'swap') return 'swap'
  if (hash === 'keeper') return 'keeper'
  return 'dashboard'
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export default function App() {
  const [page, setPage] = useState<PageId>(getPageFromHash)
  const [selectedPool, setSelectedPool] = useState({
    pair: 'BTC-USDT',
    pool: 'v3',
  })
  const [activeTab, setActiveTab] = useState<TabId>('balances')

  useEffect(() => {
    const onHashChange = () => setPage(getPageFromHash())
    window.addEventListener('hashchange', onHashChange)
    return () => window.removeEventListener('hashchange', onHashChange)
  }, [])

  const navigateTo = useCallback((p: PageId) => {
    window.location.hash = p === 'dashboard' ? '' : p
  }, [])

  // -------------------------------------------------------------------
  // Swap page
  // -------------------------------------------------------------------

  if (page === 'swap') {
    return (
      <Layout onNavigate={navigateTo} currentPage={page}>
        <Swap />
      </Layout>
    )
  }

  // -------------------------------------------------------------------
  // Keeper status page
  // -------------------------------------------------------------------

  if (page === 'keeper') {
    return (
      <Layout onNavigate={navigateTo} currentPage={page}>
        <KeeperStatus />
      </Layout>
    )
  }

  // -------------------------------------------------------------------
  // Dashboard page
  // -------------------------------------------------------------------

  return (
    <Layout onNavigate={navigateTo} currentPage={page}>
      <div className="section-header">
        <div>
          <h1 className="section-title">Price Monitor</h1>
          <p className="section-subtitle">
            Real-time DEX price tracking across Uniswap pools
          </p>
        </div>
      </div>

      <div className="dashboard-layout">
        <div className="dashboard-main">
          <PairSelector
            selected={selectedPool}
            onSelect={(pair, pool) => setSelectedPool({ pair, pool })}
          />

          <div className="chart-section">
            <PriceChart pair={selectedPool.pair} pool={selectedPool.pool} />
          </div>
        </div>

        <div className="dashboard-sidebar">
          <div className="tab-bar">
            <button
              className={`tab-bar__btn ${activeTab === 'balances' ? 'tab-bar__btn--active' : ''}`}
              onClick={() => setActiveTab('balances')}
              type="button"
            >
              Balances
            </button>
            <button
              className={`tab-bar__btn ${activeTab === 'history' ? 'tab-bar__btn--active' : ''}`}
              onClick={() => setActiveTab('history')}
              type="button"
            >
              History
            </button>
          </div>

          <div className="tab-content">
            {activeTab === 'balances' ? <Balances /> : <TransactionHistory />}
          </div>
        </div>
      </div>
    </Layout>
  )
}
