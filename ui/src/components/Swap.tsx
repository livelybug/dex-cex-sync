import { useState, useEffect, useCallback } from 'react'
import { Contract, formatUnits, parseUnits } from 'ethers'
import { useWalletContext } from './wallet/WalletProvider'
import {
  TOKENS,
  V2_ROUTER_ADDRESS,
  ERC20_ABI,
  UNISWAP_V2_ROUTER_ABI,
} from '../config/contracts'
import type { TokenConfig } from '../config/contracts'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

type SwapStep = 'idle' | 'loading_quote' | 'approving' | 'swapping' | 'done'

interface SwapState {
  tokenIn: TokenConfig
  tokenOut: TokenConfig
  amountIn: string
  quote: string
  step: SwapStep
  error: string | null
  errorSource: 'quote' | 'action' | null
  txHash: string | null
  allowance: bigint | null
}

const SWAP_TOKENS = ['btcBeta', 'usdtBeta', 'ethBeta'] as const

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function Swap() {
  const { isConnected, signer, account } = useWalletContext()

  const [state, setState] = useState<SwapState>({
    tokenIn: TOKENS.btcBeta,
    tokenOut: TOKENS.usdtBeta,
    amountIn: '',
    quote: '',
    step: 'idle',
    error: null,
    errorSource: null,
    txHash: null,
    allowance: null,
  })

  const flipTokens = useCallback(() => {
    setState((s) => ({
      ...s,
      tokenIn: s.tokenOut,
      tokenOut: s.tokenIn,
      amountIn: '',
      quote: '',
      step: 'idle',
      error: null,
      errorSource: null,
      allowance: null,
    }))
  }, [])

  const checkAllowance = useCallback(async () => {
    if (!signer || !account) {
      setState((s) => ({ ...s, allowance: null }))
      return
    }

    try {
      const token = new Contract(state.tokenIn.address, ERC20_ABI, signer)
      const currentAllowance: bigint = await token.allowance(account, V2_ROUTER_ADDRESS)
      setState((s) => ({ ...s, allowance: currentAllowance }))
    } catch {
      setState((s) => ({ ...s, allowance: null }))
    }
  }, [account, signer, state.tokenIn.address])

  const fetchQuote = useCallback(async () => {
    if (!signer || !state.amountIn || parseFloat(state.amountIn) <= 0) {
      setState((s) => ({ ...s, quote: '' }))
      return
    }

    setState((s) => ({ ...s, step: 'loading_quote' }))

    try {
      const router = new Contract(V2_ROUTER_ADDRESS, UNISWAP_V2_ROUTER_ABI, signer)
      const amountInWei = parseUnits(state.amountIn, state.tokenIn.decimals)
      const path = [state.tokenIn.address, state.tokenOut.address]
      const amounts: bigint[] = await router.getAmountsOut(amountInWei, path)
      const quoteFormatted = formatUnits(amounts[1], state.tokenOut.decimals)
      setState((s) => ({
        ...s,
        quote: quoteFormatted,
        step: 'idle',
        error: s.errorSource === 'quote' ? null : s.error,
        errorSource: s.errorSource === 'quote' ? null : s.errorSource,
      }))
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : 'Failed to fetch quote'
      setState((s) => ({
        ...s,
        quote: '',
        step: 'idle',
        error: msg,
        errorSource: 'quote',
      }))
    }
  }, [signer, state.amountIn, state.tokenIn, state.tokenOut])

  useEffect(() => {
    const timer = setTimeout(() => {
      void checkAllowance()
    }, 500)

    return () => clearTimeout(timer)
  }, [checkAllowance, state.amountIn, state.tokenIn, account])

  useEffect(() => {
    const timer = setTimeout(fetchQuote, 400)
    return () => clearTimeout(timer)
  }, [fetchQuote])

  const approve = useCallback(async () => {
    if (!signer || !state.amountIn) return

    setState((s) => ({ ...s, step: 'approving', error: null }))

    try {
      const token = new Contract(state.tokenIn.address, ERC20_ABI, signer)
      const amountInWei = parseUnits(state.amountIn, state.tokenIn.decimals)
      const tx = await token.approve(V2_ROUTER_ADDRESS, amountInWei)
      await tx.wait()
      await checkAllowance()
      setState((s) => ({ ...s, step: 'idle', error: null, errorSource: null }))
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : 'Approve failed'
      setState((s) => ({ ...s, step: 'idle', error: msg, errorSource: 'action' }))
    }
  }, [checkAllowance, signer, state.amountIn, state.tokenIn])

  let amountInWei: bigint | null = null
  if (state.amountIn && parseFloat(state.amountIn) > 0) {
    try {
      amountInWei = parseUnits(state.amountIn, state.tokenIn.decimals)
    } catch {
      amountInWei = null
    }
  }

  const needsApproval = amountInWei !== null && state.allowance !== null && amountInWei > state.allowance

  const executeSwap = useCallback(async () => {
    if (!signer || !state.amountIn || !state.quote || needsApproval) return

    setState((s) => ({ ...s, step: 'swapping', error: null }))

    try {
      const token = new Contract(state.tokenIn.address, ERC20_ABI, signer)
      const amountInWeiLocal = parseUnits(state.amountIn, state.tokenIn.decimals)
      const allowance: bigint = await token.allowance(account!, V2_ROUTER_ADDRESS)

      if (allowance < amountInWeiLocal) {
        setState((s) => ({
          ...s,
          step: 'idle',
          error: 'Insufficient allowance. Please approve first.',
          errorSource: 'action',
        }))
        return
      }

      const router = new Contract(V2_ROUTER_ADDRESS, UNISWAP_V2_ROUTER_ABI, signer)
      const minOut = parseUnits(state.quote, state.tokenOut.decimals)
      const minOutWithSlippage = (minOut * BigInt(95)) / BigInt(100)
      const deadline = Math.floor(Date.now() / 1000) + 1200

      const tx = await router.swapExactTokensForTokens(
        amountInWeiLocal,
        minOutWithSlippage,
        [state.tokenIn.address, state.tokenOut.address],
        account,
        deadline,
      )
      await tx.wait()

      setState((s) => ({
        ...s,
        step: 'done',
        txHash: tx.hash,
        amountIn: '',
        quote: '',
        error: null,
        errorSource: null,
      }))
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : 'Swap failed'
      setState((s) => ({ ...s, step: 'idle', error: msg, errorSource: 'action' }))
    }
  }, [needsApproval, signer, state.amountIn, state.quote, state.tokenIn, state.tokenOut, account])

  const buttonDisabled =
    !isConnected ||
    !state.amountIn ||
    parseFloat(state.amountIn) <= 0 ||
    state.allowance === null ||
    state.step !== 'idle' ||
    needsApproval

  const buttonLabel = !isConnected
    ? 'Connect Wallet'
    : !state.amountIn
      ? 'Enter Amount'
      : state.allowance === null
        ? 'Checking Allowance...'
        : needsApproval
          ? 'Approve First'
          : state.step === 'loading_quote'
        ? 'Loading Quote...'
        : state.step === 'approving'
          ? 'Approving...'
          : state.step === 'swapping'
            ? 'Swapping...'
            : state.step === 'done'
              ? 'Done!'
              : 'Swap'

  const rate =
    state.amountIn && state.quote
      ? (parseFloat(state.quote) / parseFloat(state.amountIn)).toFixed(6)
      : null

  return (
    <div className="swap-container">
      <div className="swap-card">
        <h2 className="swap-title">Swap Tokens</h2>

        {/* Token In */}
        <div className="swap-field">
          <div className="swap-field__header">
            <label className="swap-field__label">You pay</label>
            <span className="swap-field__balance">
              {state.tokenIn.symbol}
            </span>
          </div>
          <div className="swap-field__row">
            <input
              type="number"
              className="swap-field__input"
              placeholder="0.0"
              value={state.amountIn}
              onChange={(e) =>
                setState((s) => ({ ...s, amountIn: e.target.value }))
              }
              min="0"
              step="any"
            />
            <select
              className="swap-field__token-select"
              value={state.tokenIn.address}
              onChange={(e) => {
                const token = Object.values(TOKENS).find(
                  (t) => t.address === e.target.value,
                )
                if (token) {
                  setState((s) => ({
                    ...s,
                    tokenIn: token,
                    amountIn: '',
                    quote: '',
                    allowance: null,
                    error: null,
                    errorSource: null,
                  }))
                }
              }}
            >
              {SWAP_TOKENS.map((key) => (
                <option key={key} value={TOKENS[key].address}>
                  {TOKENS[key].symbol}
                </option>
              ))}
            </select>
          </div>
        </div>

        {/* Flip button */}
        <div className="swap-flip">
          <button
            className="swap-flip__btn"
            onClick={flipTokens}
            type="button"
            aria-label="Flip tokens"
          >
            ↓
          </button>
        </div>

        {/* Token Out */}
        <div className="swap-field">
          <div className="swap-field__header">
            <label className="swap-field__label">You receive</label>
            <span className="swap-field__balance">
              {state.tokenOut.symbol}
            </span>
          </div>
          <div className="swap-field__row">
            <input
              type="text"
              className="swap-field__input swap-field__input--readonly"
              placeholder="0.0"
              value={state.quote}
              readOnly
            />
            <select
              className="swap-field__token-select"
              value={state.tokenOut.address}
              onChange={(e) => {
                const token = Object.values(TOKENS).find(
                  (t) => t.address === e.target.value,
                )
                if (token) {
                  setState((s) => ({
                    ...s,
                    tokenOut: token,
                    quote: '',
                    error: null,
                    errorSource: null,
                  }))
                }
              }}
            >
              {SWAP_TOKENS.map((key) => (
                <option key={key} value={TOKENS[key].address}>
                  {TOKENS[key].symbol}
                </option>
              ))}
            </select>
          </div>
        </div>

        {/* Rate display */}
        {rate && (
          <div className="swap-rate">
            <span className="swap-rate__label">Rate</span>
            <span className="swap-rate__value">
              1 {state.tokenIn.symbol} = {rate} {state.tokenOut.symbol}
            </span>
          </div>
        )}

        {/* Error message */}
        {state.error && (
          <div className="swap-error" role="alert">
            {state.error}
          </div>
        )}

        {/* Success message */}
        {state.txHash && (
          <div className="swap-success">
            Swap completed!{' '}
            <a
              href={`https://sepolia.etherscan.io/tx/${state.txHash}`}
              target="_blank"
              rel="noopener noreferrer"
              className="swap-success__link"
            >
              View on Etherscan
            </a>
          </div>
        )}

        {/* Action buttons */}
        <div className="swap-actions">
          {isConnected && state.amountIn && amountInWei !== null && needsApproval && (
            <button
              className="btn btn--secondary swap-actions__approve"
              onClick={approve}
              disabled={state.step !== 'idle'}
              type="button"
            >
              {state.step === 'approving' ? 'Approving...' : 'Approve'}
            </button>
          )}
          <button
            className="btn btn--primary swap-actions__swap"
            onClick={executeSwap}
            disabled={buttonDisabled}
            type="button"
          >
            {state.step === 'loading_quote' && (
              <span className="btn__spinner" />
            )}
            {buttonLabel}
          </button>
        </div>
      </div>
    </div>
  )
}
