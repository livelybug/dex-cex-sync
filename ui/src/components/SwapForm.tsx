import { useState, useEffect } from 'react'
import { useWalletContext } from './wallet/WalletProvider'
import { useContracts } from '../hooks/useContracts'
import { formatUnits } from 'ethers'

export function SwapForm() {
  const { account, signer } = useWalletContext()
  const { tokens, isReady } = useContracts(signer)

  const [isBtcToUsdt, setIsBtcToUsdt] = useState(true)
  const [amountIn, setAmountIn] = useState('')
  const [btcBalance, setBtcBalance] = useState('0')
  const [usdtBalance, setUsdtBalance] = useState('0')

  useEffect(() => {
    let cancelled = false
    async function fetchBalances() {
      if (!isReady || !account) {
        setBtcBalance('0')
        setUsdtBalance('0')
        return
      }

      try {
        const btc = tokens.btcBeta
        const usdt = tokens.usdtBeta

        if (btc && usdt) {
          const btcBal = await btc.contract.balanceOf(account)
          const usdtBal = await usdt.contract.balanceOf(account)
          
          if (!cancelled) {
            setBtcBalance(formatUnits(btcBal, btc.config.decimals))
            setUsdtBalance(formatUnits(usdtBal, usdt.config.decimals))
          }
        }
      } catch (err) {
        console.error('Failed to fetch balances', err)
      }
    }

    fetchBalances()
    return () => {
      cancelled = true
    }
  }, [isReady, account, tokens])

  const handleToggleDirection = () => {
    setIsBtcToUsdt(!isBtcToUsdt)
    setAmountIn('')
  }

  const tokenIn = isBtcToUsdt ? 'BTC-Beta' : 'USDT-Beta'
  const tokenOut = isBtcToUsdt ? 'USDT-Beta' : 'BTC-Beta'
  const balanceIn = isBtcToUsdt ? btcBalance : usdtBalance
  const balanceOut = isBtcToUsdt ? usdtBalance : btcBalance

  return (
    <div className="swap-container">
      <div className="swap-card">
        <h2 className="swap-title">Swap</h2>
        
        {!account ? (
          <div className="swap-warning">Please connect your wallet to swap.</div>
        ) : (
          <div className="swap-form">
            <div className="swap-input-group">
              <div className="swap-input-header">
                <label>Sell</label>
                <span className="swap-balance">Balance: {Number(balanceIn).toFixed(4)}</span>
              </div>
              <div className="swap-input-row">
                <input
                  type="number"
                  className="swap-input"
                  placeholder="0.0"
                  value={amountIn}
                  onChange={(e) => setAmountIn(e.target.value)}
                  min="0"
                />
                <div className="swap-token-selector">
                  {tokenIn}
                </div>
              </div>
            </div>

            <div className="swap-divider">
              <button 
                type="button"
                className="swap-toggle-btn"
                onClick={handleToggleDirection}
                aria-label="Toggle swap direction"
              >
                ↓
              </button>
            </div>

            <div className="swap-input-group">
              <div className="swap-input-header">
                <label>Buy</label>
                <span className="swap-balance">Balance: {Number(balanceOut).toFixed(4)}</span>
              </div>
              <div className="swap-input-row">
                <input
                  type="text"
                  className="swap-input"
                  placeholder="0.0"
                  disabled
                  value="" // Placeholder for output amount
                />
                <div className="swap-token-selector">
                  {tokenOut}
                </div>
              </div>
              <div className="swap-quote-placeholder">
                {/* Quote details will appear here */}
              </div>
            </div>

            <button 
              type="button" 
              className="btn btn--primary swap-submit-btn" 
              disabled={!amountIn || Number(amountIn) <= 0}
            >
              Enter an amount
            </button>
          </div>
        )}
      </div>
    </div>
  )
}
