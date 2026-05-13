import { useState } from 'react'
import { Layout } from './components/layout/Layout'
import { PairSelector } from './components/PairSelector'
import { PriceChart } from './components/PriceChart'
import { Balances } from './components/Balances'
import { TransactionHistory } from './components/TransactionHistory'
import { SwapForm } from './components/SwapForm'
import './App.css'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

type TabId = 'swap' | 'balances' | 'history'

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export default function App() {
  const [selectedPool, setSelectedPool] = useState({
    pair: 'BTC-USDT',
    pool: 'v3',
  })
  const [activeTab, setActiveTab] = useState<TabId>('swap')

  return (
    <Layout>
      <div className="section-header">
        <div>
          <h1 className="section-title">Price Monitor</h1>
          <p className="section-subtitle">
            Real-time DEX price tracking across Uniswap pools
          </p>
        </div>
      </div>

      <PairSelector
        selected={selectedPool}
        onSelect={(pair, pool) => setSelectedPool({ pair, pool })}
      />

      <div className="chart-section">
        <PriceChart pair={selectedPool.pair} pool={selectedPool.pool} />
      </div>

      <div className="tab-bar">
        <button
          className={`tab-bar__btn ${activeTab === 'swap' ? 'tab-bar__btn--active' : ''}`}
          onClick={() => setActiveTab('swap')}
          type="button"
        >
          Swap
        </button>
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
          Transaction History
        </button>
      </div>

      <div className="tab-content">
        {activeTab === 'swap' && <SwapForm />}
        {activeTab === 'balances' && <Balances />}
        {activeTab === 'history' && <TransactionHistory />}
      </div>
    </Layout>
  )
}
