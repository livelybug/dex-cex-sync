# Remaining Bugs — Swap Execution

## 全部 Bug 已修复 ✅

### Bug 1: V4 ExecuteSwap 直接调用 PoolManager.swap() — 必定失败 [FIXED]
- 创建了 `V4SwapRouter.sol` 合约，实现 unlock/settle/take 回调模式
- 已部署到 Sepolia: `0x6aaECF1F047e0C7e089d039cF6FE63Aa45F2eBc5`
- 所有权已转移给 Keeper EOA (`0x347a...`)
- `v4.go` 的 ExecuteSwap 重写为调用 V4SwapRouter
- config.json 新增 `swap_router` 字段

### Bug 2: V3/V4 SqrtPriceLimitX96=0 — 必定 Revert [FIXED]
- V3: MinSqrtRatioPlusOne = 4295128739 和 maxSqrtRatioMinusOne() 函数
- V4: 复用 V3 的同一常量
- zeroForOne=true → MinSqrtRatioPlusOne, zeroForOne=false → maxSqrtRatioMinusOne()

### Bug 3: V4 minAmountOut 被忽略 [FIXED]
- V4SwapRouter 合约接受 amountOutMinimum 参数做滑点保护
- Go 代码将 minAmountOut 传递为 amountOutMinimum

### Bug 4: 硬编码 2 gwei Gas Price [FIXED]
- 改用 SuggestGasPrice RPC 动态获取 gas price，最低 1 gwei 保底

### 部署后自动操作
- Keeper 启动时自动 approve BTC/ETH/USDT-Beta 到 SwapRouter
- 可独立运行 Hardhat 脚本 approve-swap-router.ts（需要 Keeper 私钥）

### 关键地址（Sepolia）
| 角色 | 地址 |
|---|---|
| V4SwapRouter | 0x6aaECF1F047e0C7e089d039cF6FE63Aa45F2eBc5 |
| PoolManager | 0xE03A1074c86CFeDd5C142C4F04F1a1536e203543 |
| Quoter | 0x61b3f2011a92d183c7dbadbda940a7555ccf9227 |
| V3 SwapRouter | 0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E |
| Keeper EOA | 0x347a8539dfeC1f900B5030b13e4ed89b922dc3D7 |