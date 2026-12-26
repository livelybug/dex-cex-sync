import { useState } from 'react'
import { useWalletContext } from './WalletProvider'
import { Button } from '../ui/Button'

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

function truncateAddress(address: string): string {
  return `${address.slice(0, 6)}...${address.slice(-4)}`
}

function chainIdToName(chainId: number | null): string {
  if (chainId === 11155111) return 'Sepolia'
  if (chainId === 1) return 'Ethereum'
  if (chainId === null) return ''
  return `Chain ${chainId}`
}

// ---------------------------------------------------------------------------
// Component
// ---------------------------------------------------------------------------

export function WalletButton() {
  const { account, chainId, isConnected, error, connect, disconnect } =
    useWalletContext()
  const [isConnecting, setIsConnecting] = useState(false)

  const handleConnect = async () => {
    setIsConnecting(true)
    try {
      await connect()
    } finally {
      setIsConnecting(false)
    }
  }

  // Loading state
  if (isConnecting) {
    return (
      <Button variant="secondary" loading disabled>
        Connecting...
      </Button>
    )
  }

  // Connected state
  if (isConnected && account) {
    const networkName = chainIdToName(chainId)

    return (
      <div className="wallet-info">
        <span className="wallet-info__network">{networkName}</span>
        <span className="wallet-info__divider" aria-hidden="true" />
        <span className="wallet-info__address">
          {truncateAddress(account)}
        </span>
        <Button variant="ghost" onClick={disconnect}>
          Disconnect
        </Button>
      </div>
    )
  }

  // Error state
  if (error) {
    return (
      <div className="wallet-error">
        <span className="wallet-error__message">{error}</span>
        <Button variant="primary" onClick={handleConnect}>
          Retry
        </Button>
      </div>
    )
  }

  // Default: disconnected
  return (
    <Button variant="primary" onClick={handleConnect}>
      Connect Sepolia Wallet
    </Button>
  )
}
