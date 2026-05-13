# Remaining Bugs & Tasks — Swap Execution

本文档记录尚未完成的工作，供新会话继续。

---

## Bug 1: V4 ExecuteSwap — 已修复 ✅

V4 `ExecuteSwap` 已从直接调用 `PoolManager.swap()` 改为调用 `V4SwapRouter.executeSwap()` 合约。
V4SwapRouter.sol 已创建，Go 代码已更新，config 已添加 `swap_router` 字段。

**剩余步骤（部署相关）：**
1. 部署 V4SwapRouter.sol 到 Sepolia: `npx hardhat run scripts/deploy-v4-swap-router.ts --network sepolia`
2. 将部署得到的地址填入 `deploy/config.json` 的 `uniswap_v4.swap_router` 字段
3. 同时更新 `contracts/scripts/export-keeper-config.ts` 中 `UNISWAP.v4SwapRouter` 的值
4. Keeper EOA 需要给 SwapRouter 合约 approve ERC20 代币授权

## Bug 2: V3/V4 SqrtPriceLimitX96=0 — 已修复 ✅

V3 和 V4 的 `ExecuteSwap` 现在使用 MIN/MAX 边界值：
- `zeroForOne=true` → `SqrtPriceLimitX96 = MinSqrtRatioPlusOne (4295128739)`
- `zeroForOne=false` → `SqrtPriceLimitX96 = maxSqrtRatioMinusOne() (2^160-2)`

常量定义在 `keeper/internal/chain/v3.go`，V4 复用同一包内的定义。

## Bug 3: V4 minAmountOut 被忽略 — 已修复 ✅

V4 `ExecuteSwap` 现在将 `minAmountOut` 传递为 V4SwapRouter 合约的 `amountOutMinimum` 参数。
合约在 `unlockCallback` 中检查输出量 >= amountOutMinimum，否则 revert。

## Bug 4: 硬编码 2 gwei Gas Price [LOW — 未修复]

### 根因
`keeper/internal/chain/tx.go` 使用硬编码的 2 gwei gas price。

### 修复方案
使用 `SuggestGasPrice` RPC 获取当前 gas price，取 `max(suggested, 2*gwei)`。

---

## 部署清单

### 已完成的代码更改（commit 链）：
1. `edb5d1c` — 价格方向和偏差计算 Bug 修复
2. `a6ac983` — V3 SqrtPriceLimitX96 修复 + DerivedPrice 测试修复
3. `a4ea768` — V4SwapRouter.sol 合约创建
4. `7755dee` — v4.go ExecuteSwap 重写 + config 更新
5. `8d01176` — 部署脚本 + config swap_router 字段

### 部署步骤：

```bash
# 1. 编译合约（验证编译通过）
cd contracts && npx hardhat compile

# 2. 部署 V4SwapRouter
npx hardhat run scripts/deploy-v4-swap-router.ts --network sepolia
# 记录输出的 SwapRouter 地址

# 3. 更新配置
# 将 SwapRouter 地址填入 deploy/config.json 的 uniswap_v4.swap_router
# 同时更新 contracts/scripts/export-keeper-config.ts 的 UNISWAP.v4SwapRouter

# 4. Keeper EOA 给 SwapRouter approve ERC20 代币
# 需要为 BTC-Beta, ETH-Beta, USDT-Beta 各 approve
# 可以在 Hardhat 脚本中完成，或手动调用 approve

# 5. 重启 Keeper
./scripts/start-local.sh
```

### 关键代码位置索引

| 文件 | 说明 |
|---|---|
| `contracts/contracts/V4SwapRouter.sol` | V4 swap 路由合约（unlock/settle/take 模式） |
| `contracts/scripts/deploy-v4-swap-router.ts` | 部署脚本 |
| `keeper/internal/chain/v4.go` | V4 客户端（ExecuteSwap 调用 SwapRouter） |
| `keeper/internal/chain/v3.go` | V3 客户端（SqrtPriceLimitX96 已修复） |
| `keeper/internal/config/config.go` | V4Config 含 SwapRouter 字段 |
| `keeper/internal/chain/execute_test.go` | 测试（swapRouter 更新） |
| `deploy/config.json` | 运行时配置（swap_router 待填） |
| `contracts/scripts/export-keeper-config.ts` | 配置导出脚本（含 v4SwapRouter） |

### 关键地址（Sepolia）

| 角色 | 地址 |
|---|---|
| BTC-Beta | 0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B |
| ETH-Beta | 0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14 |
| USDT-Beta | 0x921368666E8BeaD92fE8548C1F95004e3f1AF07e |
| V2 Router | 0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3 |
| V3 SwapRouter | 0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E |
| V4 PoolManager | 0xE03A1074c86CFeDd5C142C4F04F1a1536e203543 |
| V4 Quoter | 0x52f0A55671Be5e9F27b0eeB4de1D78898fdf5e0B |
| Keeper EOA | 0x347a8539dfeC1f900B5030b13e4ed89b922dc3D7 |
| V4 SwapRouter | **待部署** |

### V4SwapRouter 合约关键设计
- `executeSwap(key, zeroForOne, amountSpecified, sqrtPriceLimitX96, amountOutMinimum)` — 仅 owner 可调用
- `unlockCallback(data)` — 解码参数，调用 `poolManager.swap()`，处理 settle/take
- zeroForOne=true: 结算 currency0 借方余额，取出 currency1 贷方余额
- zeroForOne=false: 结算 currency1 借方余额，取出 currency0 贷方余额
- ERC20 处理: `transferFrom(owner, this)` + `approve(poolManager)` + `settle()`
- 原生 ETH (address(0)): `settle{value: amountToSettle}()`
- 滑点保护: `amountOutMinimum` 检查实际输出量
- `recoverTokens()` 紧急恢复