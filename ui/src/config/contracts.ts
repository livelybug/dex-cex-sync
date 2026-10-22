// ---------------------------------------------------------------------------
// Contract ABI and address configuration
// Addresses from deploy/contracts.json (post-deployment).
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
// Deployed contract addresses (from deploy/contracts.json)
// ---------------------------------------------------------------------------

const DEPLOYED = {
  tokens: {
    btcBeta: '0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B',
    usdtBeta: '0x921368666E8BeaD92fE8548C1F95004e3f1AF07e',
    ethBeta: '0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14',
  },
  pools: {
    btcUsdtV2: '0xF12Ff16672469b6F8bc8EAF6179f231B752eCAd4',
    btcUsdtV3: '0xe2F57390C759065159DA0fe8391C0c88964C8085',
    btcUsdtV4: '0xE03A1074c86CFeDd5C142C4F04F1a1536e203543',
    ethUsdtV4: '0xE03A1074c86CFeDd5C142C4F04F1a1536e203543',
    ethBtcV4: '0xE03A1074c86CFeDd5C142C4F04F1a1536e203543',
  },
}

// ---------------------------------------------------------------------------
// Token configuration
// ---------------------------------------------------------------------------

export const TOKENS: Record<string, TokenConfig> = {
  btcBeta: {
    address: DEPLOYED.tokens.btcBeta,
    symbol: 'BTC-Beta',
    decimals: 18,
  },
  usdtBeta: {
    address: DEPLOYED.tokens.usdtBeta,
    symbol: 'USDT-Beta',
    decimals: 18,
  },
  ethBeta: {
    address: DEPLOYED.tokens.ethBeta,
    symbol: 'ETH-Beta',
    decimals: 18,
  },
}

// ---------------------------------------------------------------------------
// Pool configuration
// ---------------------------------------------------------------------------

export const POOLS: Record<string, PoolConfig> = {
  btcUsdtV2: {
    address: DEPLOYED.pools.btcUsdtV2,
    token0: TOKENS.btcBeta,
    token1: TOKENS.usdtBeta,
    version: 'V2',
  },
  btcUsdtV3: {
    address: DEPLOYED.pools.btcUsdtV3,
    token0: TOKENS.btcBeta,
    token1: TOKENS.usdtBeta,
    version: 'V3',
    fee: 3000,
  },
  btcUsdtV4: {
    address: DEPLOYED.pools.btcUsdtV4,
    token0: TOKENS.btcBeta,
    token1: TOKENS.usdtBeta,
    version: 'V4',
  },
  ethUsdtV4: {
    address: DEPLOYED.pools.ethUsdtV4,
    token0: TOKENS.ethBeta,
    token1: TOKENS.usdtBeta,
    version: 'V4',
  },
  ethBtcV4: {
    address: DEPLOYED.pools.ethBtcV4,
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
  rpcUrls: ['https://ethereum-sepolia-rpc.publicnode.com'],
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

export const V2_ROUTER_ADDRESS = '0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3'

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
