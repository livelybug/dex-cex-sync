// ---------------------------------------------------------------------------
// Pair selector — button group for switching between trading pairs
// ---------------------------------------------------------------------------

interface PoolOption {
  label: string
  pair: string
  pool: string
}

interface PairSelectorProps {
  selected: { pair: string; pool: string }
  onSelect: (pair: string, pool: string) => void
}

const POOLS: PoolOption[] = [
  { label: 'V2 BTC-USDT', pair: 'BTC-USDT', pool: 'v2' },
  { label: 'V3 BTC-USDT', pair: 'BTC-USDT', pool: 'v3' },
  { label: 'V4 BTC-USDT', pair: 'BTC-USDT', pool: 'v4' },
  { label: 'V4 ETH-USDT', pair: 'ETH-USDT', pool: 'v4' },
  { label: 'V4 ETH-BTC', pair: 'ETH-BTC', pool: 'v4' },
]

export function PairSelector({ selected, onSelect }: PairSelectorProps) {
  return (
    <div className="pair-selector">
      {POOLS.map((opt) => {
        const isActive =
          opt.pair === selected.pair && opt.pool === selected.pool
        return (
          <button
            key={`${opt.pair}-${opt.pool}`}
            className={[
              'pair-selector__btn',
              isActive ? 'pair-selector__btn--active' : '',
            ]
              .filter(Boolean)
              .join(' ')}
            onClick={() => onSelect(opt.pair, opt.pool)}
            type="button"
          >
            {opt.label}
          </button>
        )
      })}
    </div>
  )
}