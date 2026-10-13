// [DEBUG-c4v2] throwaway: read V2 BTC-USDT pool state on Sepolia, compare with keeper-recorded price
import { ethers } from 'ethers'
import { readFileSync } from 'node:fs'

const env = readFileSync(new URL('../../deploy/.env', import.meta.url), 'utf8')
const rpcUrl = /^SEPOLIA_RPC_URL=(.*)$/m.exec(env)?.[1]?.trim().replace(/^"|"$/g, '')
if (!rpcUrl) throw new Error('SEPOLIA_RPC_URL not found')

const provider = new ethers.JsonRpcProvider(rpcUrl)
const POOL = '0xF12Ff16672469b6F8bc8EAF6179f231B752eCAd4'
const erc20 = (a) => new ethers.Contract(a, ['function decimals() view returns (uint8)'], provider)
const pool = new ethers.Contract(
  POOL,
  [
    'function getReserves() view returns (uint112, uint112, uint32)',
    'function token0() view returns (address)',
    'function token1() view returns (address)',
  ],
  provider,
)

const [[r0, r1], t0, t1] = await Promise.all([
  pool.getReserves(),
  pool.token0(),
  pool.token1(),
])
const [d0, d1] = [await erc20(t0).decimals(), await erc20(t1).decimals()]

const q0 = Number(r0) / 10 ** Number(d0)
const q1 = Number(r1) / 10 ** Number(d1)
console.log('token0:', t0, 'decimals:', d0.toString(), 'qty:', q0)
console.log('token1:', t1, 'decimals:', d1.toString(), 'qty:', q1)
console.log('price token1/token0 (human):', q1 / q0)
console.log('price token0/token1 (human):', q0 / q1)
console.log('keeper-recorded chain_price: 8031.40678608 ; binance: ~82774')
