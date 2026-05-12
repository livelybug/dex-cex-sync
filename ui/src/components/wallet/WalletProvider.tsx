import { createContext, useContext } from 'react'
import type { ReactNode } from 'react'
import { useWallet } from '../../hooks/useWallet'
import type { UseWalletReturn } from '../../hooks/useWallet'

// ---------------------------------------------------------------------------
// Context
// ---------------------------------------------------------------------------

const WalletContext = createContext<UseWalletReturn | null>(null)

// ---------------------------------------------------------------------------
// Provider
// ---------------------------------------------------------------------------

interface WalletProviderProps {
  children: ReactNode
}

export function WalletProvider({ children }: WalletProviderProps) {
  const wallet = useWallet()

  return (
    <WalletContext.Provider value={wallet}>
      {children}
    </WalletContext.Provider>
  )
}

// ---------------------------------------------------------------------------
// Consumer hook
// ---------------------------------------------------------------------------

export function useWalletContext(): UseWalletReturn {
  const ctx = useContext(WalletContext)
  if (!ctx) {
    throw new Error(
      'useWalletContext must be used within a WalletProvider',
    )
  }
  return ctx
}
