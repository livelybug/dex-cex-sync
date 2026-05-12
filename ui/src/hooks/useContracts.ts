import { useMemo } from 'react'
import { Contract } from 'ethers'
import type { JsonRpcSigner } from 'ethers'
import {
  TOKENS,
  POOLS,
  ERC20_ABI,
  UNISWAP_V2_PAIR_ABI,
} from '../config/contracts'
import type { TokenConfig, PoolConfig } from '../config/contracts'

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export interface TokenContract {
  config: TokenConfig
  contract: Contract
}

export interface PoolContract {
  config: PoolConfig
  contract: Contract
}

export interface UseContractsReturn {
  tokens: Record<string, TokenContract>
  pools: Record<string, PoolContract>
  isReady: boolean
}

// ---------------------------------------------------------------------------
// Hook
// ---------------------------------------------------------------------------

export function useContracts(
  signer: JsonRpcSigner | null,
): UseContractsReturn {
  return useMemo(() => {
    if (!signer) {
      return { tokens: {}, pools: {}, isReady: false }
    }

    const tokenEntries = Object.entries(TOKENS).map(([key, config]) => [
      key,
      {
        config,
        contract: new Contract(config.address, ERC20_ABI, signer),
      },
    ])

    const poolEntries = Object.entries(POOLS).map(([key, config]) => [
      key,
      {
        config,
        contract: new Contract(
          config.address,
          UNISWAP_V2_PAIR_ABI,
          signer,
        ),
      },
    ])

    return {
      tokens: Object.fromEntries(tokenEntries),
      pools: Object.fromEntries(poolEntries),
      isReady: true,
    }
  }, [signer])
}
