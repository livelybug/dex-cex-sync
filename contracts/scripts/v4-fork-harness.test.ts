// Pure offline unit test for fullRangeLiquidity (v4-fork-harness.ts) — the
// math that turns desired token amounts into a full-range V4 liquidity value
// at the pool's current sqrt price (L = min(L0, L1), TickMath bounds as
// sqrtPa/sqrtPb). It decides how many real tokens the Sepolia seeder
// approves and commits, so a drift here must be caught before any tx.
//
// Run: npm run test:v4-fork-harness  (ts-node + node:assert; no RPC, no
// anvil, no network, no test framework). Every expected value below is
// hand-computed or taken from DEPLOYMENT.md — never by calling
// fullRangeLiquidity itself.

import assert from "node:assert/strict";

import { fullRangeLiquidity } from "./v4-fork-harness";

// TickMath bounds (tick ±887220) — mirror of the harness constants, used
// only to build the vector-3 inputs.
const MIN_SQRT_RATIO = 4295128739n;
const MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342n;

// ---------------------------------------------------------------------------
// Vector 1 — the DEPLOYMENT.md-documented btcUsdt seed (2026-10-17):
//   L = 2847755256337875992, actually spent 0.01 BTCB + 810.971 USDTB.
//
// Inputs:
//   a0 = 0.01e18 BTCB, a1 = 2000e18 USDTB (seed-v4-liquidity.ts LIQ_AMOUNTS,
//   18 decimals; BTCB is currency0 — 0x5dF7… sorts below USDTB 0x9213…, see
//   pools.json v4.btcUsdt). BTCB was spent in full → the token0 side binds →
//   L = L0 = floor(a0·sqrtP·MAX / (Q96·(MAX − sqrtP))).
//
// The seed-time sqrtP is not recorded as a number (the pool was initialized
// from a live Binance price), so it is derived by inverting that exact
// integer relation for the documented L:
//   L·Q96·(MAX − x) ≤ a0·x·MAX  ⟺  x ≥ L·Q96·MAX / (a0·MAX + L·Q96)
//                                 = 22562241624998773287599260555985.3…
//   → x = 22562241624998773287599260555986 (first integer above the bound;
//     every x up to 22562241624998773295522076807410 yields the same L, a
//     ~7.9e12-wide window that contains the on-chain slot0).
//   Exact check: floor(a0·x·MAX/(Q96·(MAX−x))) = 2847755256337875992 = L.
// Sanity vs the documented spend: price = 810.971/0.01 = 81097.1 USDTB per
// BTCB → sqrtP ≈ sqrt(81097.1)·2^96 ≈ 2.2562241624998773e+31 — matches x to
// 15 significant digits. L1(x) ≈ 7.02e18 > L (only ~811e18 raw USDTB of the
// 2000e18 desired is spent), so min = L0 for this pool.
// ---------------------------------------------------------------------------
{
  const sqrtP = 22562241624998773287599260555986n;
  const a0 = 10000000000000000n; // 0.01e18 BTCB desired
  const a1 = 2000000000000000000000n; // 2000e18 USDTB desired
  const got = fullRangeLiquidity(sqrtP, a0, a1);
  assert.equal(
    got,
    2847755256337875992n,
    `btcUsdt seed vector: expected DEPLOYMENT.md L=2847755256337875992, got ${got}`
  );
  console.log("vector 1 (btcUsdt seed, min = L0): L = 2847755256337875992 — ok");
}

// ---------------------------------------------------------------------------
// Vector 2 — asymmetric round numbers with the min on the L1 side (vector 1
// already covers the L0 side, so together they prove min() is taken rather
// than one side unconditionally):
//   sqrtP = 2^97 (price = (2^97/2^96)^2 = 4 token1 per token0), a0 = 5000, a1 = 1000.
//   L0 = floor(5000·2^97·MAX / (2^96·(MAX − 2^97)))
//      = floor(10000·MAX / (MAX − 2^97))
//      = 10000 + floor(10000·2^97 / (MAX − 2^97)) = 10000 + 0 = 10000
//        (10000·2^97 ≈ 1.6e32 << MAX − 2^97 ≈ 1.46e48)
//   L1 = floor(1000·2^96 / (2^97 − MIN))
//      = 500 + floor(500·MIN / (2^97 − MIN)) = 500 + 0 = 500
//        (500·MIN ≈ 2.1e12 << 2^97 ≈ 1.58e29)
//   min(L0, L1) = 500 — note it equals neither input amount, so the sqrtP
//   scaling of both branches is exercised.
// ---------------------------------------------------------------------------
{
  const sqrtP = 1n << 97n;
  const got = fullRangeLiquidity(sqrtP, 5000n, 1000n);
  assert.equal(
    got,
    500n,
    `asymmetric vector (L1 < L0): expected hand-computed L1=500, got ${got} (returning L0/max unconditionally would give 10000)`
  );
  console.log("vector 2 (asymmetric, min = L1 = 500): ok");
}

// ---------------------------------------------------------------------------
// Vector 3 — out-of-range sqrtP (≤ MIN or ≥ MAX) must throw (the harness
// guard rejects both boundaries before any division).
// ---------------------------------------------------------------------------
{
  for (const bad of [0n, MIN_SQRT_RATIO - 1n, MIN_SQRT_RATIO, MAX_SQRT_RATIO]) {
    assert.throws(
      () => fullRangeLiquidity(bad, 5000n, 1000n),
      /out of range/,
      `sqrtP=${bad} should throw`
    );
  }
  console.log("vector 3 (sqrtP at/beyond both TickMath bounds throws): ok");
}

console.log("\nv4-fork-harness fullRangeLiquidity: ALL VECTORS PASSED");
