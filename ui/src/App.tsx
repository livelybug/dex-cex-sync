import { Layout } from './components/layout/Layout'
import './App.css'

// ---------------------------------------------------------------------------
// Pool list for placeholder cards
// ---------------------------------------------------------------------------

const POOL_CARDS = [
  { id: 'btcUsdtV2', pair: 'BTC-Beta / USDT-Beta', version: 'V2' },
  { id: 'btcUsdtV3', pair: 'BTC-Beta / USDT-Beta', version: 'V3' },
  { id: 'btcUsdtV4', pair: 'BTC-Beta / USDT-Beta', version: 'V4' },
  { id: 'ethUsdtV4', pair: 'ETH-Beta / USDT-Beta', version: 'V4' },
  { id: 'ethBtcV4', pair: 'ETH-Beta / BTC-Beta', version: 'V4' },
]

// ---------------------------------------------------------------------------
// Inline SVG: chart placeholder icon
// ---------------------------------------------------------------------------

function ChartIcon() {
  return (
    <svg
      className="placeholder-card__icon"
      viewBox="0 0 32 32"
      fill="none"
      aria-hidden="true"
    >
      <path
        d="M4 28 L4 20 L10 14 L16 18 L22 10 L28 14 L28 28"
        stroke="currentColor"
        strokeWidth="2"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <rect
        x="4"
        y="4"
        width="24"
        height="24"
        rx="3"
        stroke="currentColor"
        strokeWidth="2"
      />
    </svg>
  )
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export default function App() {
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

      <div className="dashboard-grid">
        {POOL_CARDS.map((pool) => (
          <div key={pool.id} className="dashboard-grid__item">
            <div className="placeholder-card">
              <ChartIcon />
              <span className="placeholder-card__title">
                {pool.pair}
              </span>
              <span className="placeholder-card__desc">
                Uniswap {pool.version} -- Awaiting data...
              </span>
            </div>
          </div>
        ))}

        <div className="dashboard-grid__item dashboard-grid__item--wide">
          <div className="placeholder-card">
            <ChartIcon />
            <span className="placeholder-card__title">
              Keeper Status
            </span>
            <span className="placeholder-card__desc">
              Keeper offline or API unreachable -- check back later
            </span>
          </div>
        </div>
      </div>
    </Layout>
  )
}
