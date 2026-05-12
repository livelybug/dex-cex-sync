import { useState, useEffect, useCallback } from 'react'
import { BrowserProvider } from 'ethers'
import type { JsonRpcSigner } from 'ethers'
import {
  SEPOLIA_CHAIN_ID,
  SEPOLIA_CHAIN_ID_HEX,
  SEPOLIA_NETWORK,
} from '../config/contracts'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export interface WalletState {
  account: string | null
  chainId: number | null
  isConnected: boolean
  provider: BrowserProvider | null
  signer: JsonRpcSigner | null
  error: string | null
}

export interface WalletActions {
  connect: () => Promise<void>
  disconnect: () => void
}

export type UseWalletReturn = WalletState & WalletActions

// ---------------------------------------------------------------------------
// Constants
// ---------------------------------------------------------------------------

const ERRORS = {
  NO_METAMASK:
    'MetaMask is not installed. Please install MetaMask to continue.',
  CONNECT_REJECTED: 'Wallet connection was rejected.',
  CONNECT_FAILED: 'Failed to connect wallet.',
  SWITCH_CHAIN_FAILED: 'Failed to switch to Sepolia network.',
} as const

// ---------------------------------------------------------------------------
// Helper: extract error message from unknown error
// ---------------------------------------------------------------------------

function getErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof Error) return err.message
  return fallback
}

// ---------------------------------------------------------------------------
// Hook
// ---------------------------------------------------------------------------

export function useWallet(): UseWalletReturn {
  const [account, setAccount] = useState<string | null>(null)
  const [chainId, setChainId] = useState<number | null>(null)
  const [provider, setProvider] = useState<BrowserProvider | null>(null)
  const [signer, setSigner] = useState<JsonRpcSigner | null>(null)
  const [error, setError] = useState<string | null>(null)

  const isConnected = account !== null && chainId !== null

  // -----------------------------------------------------------------------
  // Switch to Sepolia network
  // -----------------------------------------------------------------------

  const switchToSepolia = useCallback(async () => {
    const eth = window.ethereum
    if (!eth) return

    try {
      await eth.request({
        method: 'wallet_switchEthereumChain',
        params: [{ chainId: SEPOLIA_CHAIN_ID_HEX }],
      })
    } catch (switchError: unknown) {
      const code =
        switchError instanceof Error &&
        'code' in switchError
          ? (switchError as { code: number }).code
          : null

      if (code === 4902) {
        try {
          await eth.request({
            method: 'wallet_addEthereumChain',
            params: [SEPOLIA_NETWORK],
          })
        } catch {
          throw new Error(ERRORS.SWITCH_CHAIN_FAILED)
        }
      } else {
        throw new Error(ERRORS.SWITCH_CHAIN_FAILED)
      }
    }
  }, [])

  // -----------------------------------------------------------------------
  // Connect wallet
  // -----------------------------------------------------------------------

  const connect = useCallback(async () => {
    const eth = window.ethereum
    if (!eth) {
      setError(ERRORS.NO_METAMASK)
      return
    }

    try {
      const accounts = (await eth.request({
        method: 'eth_requestAccounts',
      })) as string[]

      if (!accounts || accounts.length === 0) {
        setError(ERRORS.CONNECT_REJECTED)
        return
      }

      const chainIdHex = (await eth.request({
        method: 'eth_chainId',
      })) as string

      const currentChainId = Number.parseInt(chainIdHex, 16)

      if (currentChainId !== SEPOLIA_CHAIN_ID) {
        await switchToSepolia()
      }

      const browserProvider = new BrowserProvider(eth)
      const walletSigner = await browserProvider.getSigner()

      setAccount(accounts[0])
      setChainId(SEPOLIA_CHAIN_ID)
      setProvider(browserProvider)
      setSigner(walletSigner)
      setError(null)
    } catch (err: unknown) {
      const msg = getErrorMessage(err, ERRORS.CONNECT_FAILED)
      if (msg.toLowerCase().includes('rejected')) {
        setError(ERRORS.CONNECT_REJECTED)
      } else {
        setError(msg)
      }
    }
  }, [switchToSepolia])

  // -----------------------------------------------------------------------
  // Disconnect wallet (clears local state only; MetaMask stays connected)
  // -----------------------------------------------------------------------

  const disconnect = useCallback(() => {
    setAccount(null)
    setChainId(null)
    setProvider(null)
    setSigner(null)
    setError(null)
  }, [])

  // -----------------------------------------------------------------------
  // Auto-connect on mount if already authorized
  // -----------------------------------------------------------------------

  useEffect(() => {
    const eth = window.ethereum
    if (!eth) return

    const autoConnect = async () => {
      try {
        const accounts = (await eth.request({
          method: 'eth_accounts',
        })) as string[]

        if (!accounts || accounts.length === 0) return

        const chainIdHex = (await eth.request({
          method: 'eth_chainId',
        })) as string

        const currentChainId = Number.parseInt(chainIdHex, 16)

        const browserProvider = new BrowserProvider(eth)
        const walletSigner = await browserProvider.getSigner()

        setAccount(accounts[0])
        setChainId(currentChainId)
        setProvider(browserProvider)
        setSigner(walletSigner)
      } catch {
        // Silently fail — user can connect manually
      }
    }

    autoConnect()
  }, [])

  // -----------------------------------------------------------------------
  // Listen for account and chain changes
  // -----------------------------------------------------------------------

  useEffect(() => {
    const eth = window.ethereum
    if (!eth) return

    const handleAccountsChanged = (...args: unknown[]) => {
      const accounts = args[0] as string[]
      if (!accounts || accounts.length === 0) {
        disconnect()
      } else {
        setAccount(accounts[0])
      }
    }

    const handleChainChanged = (...args: unknown[]) => {
      const chainIdHex = args[0] as string
      setChainId(Number.parseInt(chainIdHex, 16))
    }

    eth.on('accountsChanged', handleAccountsChanged)
    eth.on('chainChanged', handleChainChanged)

    return () => {
      eth.removeListener('accountsChanged', handleAccountsChanged)
      eth.removeListener('chainChanged', handleChainChanged)
    }
  }, [disconnect])

  return {
    account,
    chainId,
    isConnected,
    provider,
    signer,
    error,
    connect,
    disconnect,
  }
}
