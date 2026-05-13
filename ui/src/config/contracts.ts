// ---------------------------------------------------------------------------
// Contract ABI and address configuration
// Mock addresses are used as fallback until real deployment addresses exist.
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// Types
// ---------------------------------------------------------------------------

export interface TokenConfig {
  address: string
  symbol: string
  decimals: number
}

export interface PoolConfig {
  address: string
  token0: TokenConfig
  token1: TokenConfig
  version: 'V2' | 'V3' | 'V4'
  fee?: number
}

// ---------------------------------------------------------------------------
// Mock addresses (replace with real deployment addresses later)
// ---------------------------------------------------------------------------

const MOCK = {
  tokens: {
    btcBeta: '0x0000000000000000000000000000000000000001',
    usdtBeta: '0x0000000000000000000000000000000000000002',
    ethBeta: '0x0000000000000000000000000000000000000003',
  },
  pools: {
    btcUsdtV2: '0x0000000000000000000000000000000000000011',
    btcUsdtV3: '0x0000000000000000000000000000000000000012',
    btcUsdtV4: '0x0000000000000000000000000000000000000013',
    ethUsdtV4: '0x0000000000000000000000000000000000000014',
    ethBtcV4: '0x0000000000000000000000000000000000000015',
  },
}

// ---------------------------------------------------------------------------
// Token configuration
// ---------------------------------------------------------------------------

export const TOKENS: Record<string, TokenConfig> = {
  btcBeta: {
    address: MOCK.tokens.btcBeta,
    symbol: 'BTC-Beta',
    decimals: 18,
  },
  usdtBeta: {
    address: MOCK.tokens.usdtBeta,
    symbol: 'USDT-Beta',
    decimals: 18,
  },
  ethBeta: {
    address: MOCK.tokens.ethBeta,
    symbol: 'ETH-Beta',
    decimals: 18,
  },
}

// ---------------------------------------------------------------------------
// Pool configuration
// ---------------------------------------------------------------------------

export const POOLS: Record<string, PoolConfig> = {
  btcUsdtV2: {
    address: MOCK.pools.btcUsdtV2,
    token0: TOKENS.btcBeta,
    token1: TOKENS.usdtBeta,
    version: 'V2',
  },
  btcUsdtV3: {
    address: MOCK.pools.btcUsdtV3,
    token0: TOKENS.btcBeta,
    token1: TOKENS.usdtBeta,
    version: 'V3',
    fee: 3000,
  },
  btcUsdtV4: {
    address: MOCK.pools.btcUsdtV4,
    token0: TOKENS.btcBeta,
    token1: TOKENS.usdtBeta,
    version: 'V4',
  },
  ethUsdtV4: {
    address: MOCK.pools.ethUsdtV4,
    token0: TOKENS.ethBeta,
    token1: TOKENS.usdtBeta,
    version: 'V4',
  },
  ethBtcV4: {
    address: MOCK.pools.ethBtcV4,
    token0: TOKENS.ethBeta,
    token1: TOKENS.btcBeta,
    version: 'V4',
  },
}

// ---------------------------------------------------------------------------
// Sepolia network config
// ---------------------------------------------------------------------------

export const SEPOLIA_CHAIN_ID = 11155111
export const SEPOLIA_CHAIN_ID_HEX = '0xaa36a7'

export const SEPOLIA_NETWORK = {
  chainId: SEPOLIA_CHAIN_ID_HEX,
  chainName: 'Sepolia Testnet',
  rpcUrls: ['https://sepolia.infura.io/v3/'],
  blockExplorerUrls: ['https://sepolia.etherscan.io'],
  nativeCurrency: {
    name: 'Sepolia Ether',
    symbol: 'ETH',
    decimals: 18,
  },
}

// ---------------------------------------------------------------------------
// Minimal ABIs
// ---------------------------------------------------------------------------

export const V2_ROUTER_ADDRESS = '0x0000000000000000000000000000000000000000'

export const ERC20_ABI = [
  'function balanceOf(address account) view returns (uint256)',
  'function transfer(address to, uint256 amount) returns (bool)',
  'function approve(address spender, uint256 amount) returns (bool)',
  'function allowance(address owner, address spender) view returns (uint256)',
  'function decimals() view returns (uint8)',
  'function symbol() view returns (string)',
  'function name() view returns (string)',
] as const

export const UNISWAP_V2_PAIR_ABI = [
  'function getReserves() view returns (uint112 reserve0, uint112 reserve1, uint32 blockTimestampLast)',
  'function token0() view returns (address)',
  'function token1() view returns (address)',
] as const

export const UNISWAP_V2_ROUTER_ABI = [
  'function swapExactTokensForTokens(uint256 amountIn, uint256 amountOutMin, address[] path, address to, uint256 deadline) returns (uint256[] amounts)',
  'function getAmountsOut(uint256 amountIn, address[] path) view returns (uint256[] amounts)',
] as const
