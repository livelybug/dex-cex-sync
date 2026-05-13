# Remaining Bugs — Swap Execution

本文档记录所有尚未修复的 Bug，供新会话继续修复。

---

## Bug 1: V4 ExecuteSwap 直接调用 PoolManager.swap() — 必定失败 [CRITICAL]

### 根因
Uniswap V4 的 `PoolManager.swap()` 只能在 `unlockCallback` 内部调用。EOA（外部账户）无法实现 `unlockCallback`，直接调用会触发 `onlyWhenUnlocked` modifier 而 revert。

### 当前代码
`keeper/internal/chain/v4.go` 第 269-313 行：
```go
// ExecuteSwap calls PoolManager.swap() directly — THIS ALWAYS REVERTS
inputData, err := pmABI.Pack("swap", poolKey, swapParams, []byte{})
// ...
return c.tx.sendTransaction(ctx, c.rpc, c.poolManager, inputData, gasLimit)
```

### 正确的 V4 Swap 流程
1. EOA 调用 `SwapRouter.executeSwap(...)` 
2. SwapRouter 调用 `poolManager.unlock(abi.encode(swapParams))`
3. PoolManager 回调 `SwapRouter.unlockCallback(data)`
4. 在 callback 内：执行 `swap()`，然后 `settle()` 和 `take()` 处理所有 delta
5. PoolManager 验证所有 delta 为零后才完成

### 参考实现
项目已有 `contracts/contracts/V4Initializer.sol`，实现了 initialize 的 unlock 模式：
```solidity
function initializePool(...) external {
    bytes memory data = abi.encode(token0, token1, fee, tickSpacing, sqrtPriceX96);
    poolManager.unlock(data);
}

function unlockCallback(bytes calldata data) external returns (bytes memory) {
    require(msg.sender == address(poolManager));
    // decode and call poolManager.initialize(...)
}
```

### 修复方案
需要新建 `V4SwapRouter.sol` 合约，实现 swap 的 unlock/settle/take 模式：

```solidity
contract V4SwapRouter {
    IV4PoolManager public immutable poolManager;
    
    function executeSwap(
        PoolKey calldata key,
        bool zeroForOne,
        int256 amountSpecified,
        uint160 sqrtPriceLimitX96
    ) external returns (int256 swapDelta) {
        bytes memory data = abi.encode(key, zeroForOne, amountSpecified, sqrtPriceLimitX96);
        return abi.decode(poolManager.unlock(data), (int256));
    }
    
    function unlockCallback(bytes calldata data) external returns (bytes memory) {
        require(msg.sender == address(poolManager));
        // 1. Decode swap parameters
        // 2. Call poolManager.swap(key, params, "")
        // 3. Get delta (currency delta for the Keeper)
        // 4. For negative delta: transfer token to PoolManager + settle
        // 5. For positive delta: take token from PoolManager
    }
}
```

### 部署后需要
1. 编写 `V4SwapRouter.sol` 合约
2. 部署到 Sepolia（使用 Foundry 或 Hardhat）
3. 将 SwapRouter 地址加入 `deploy/config.json` 的 `uniswap_v4.swap_router` 字段
4. Keeper EOA 需要先给 SwapRouter 合约 approve ERC20（代币授权）
5. 修改 `v4.go` 的 `ExecuteSwap` 方法，改为调用 SwapRouter 合约

### 涉及文件
- 新建: `contracts/contracts/V4SwapRouter.sol`
- 新建: `contracts/scripts/deploy-v4-swap-router.ts`（或 Foundry 脚本）
- 修改: `keeper/internal/chain/v4.go` (ExecuteSwap 方法)
- 修改: `keeper/internal/chain/v4.go` (V4Client struct — 新增 swapRouter 字段)
- 修改: `keeper/internal/config/config.go` (新增 SwapRouter 地址配置)
- 修改: `deploy/config.json` (新增 v4_swap_router 地址)

### V4 SwapRouter 合约需要的 ERC20 处理
在 `unlockCallback` 中，SwapRouter 需要：
- 检查 `currencyDelta < 0`：Keeper 欠的代币 → `transferFrom(keeper, poolManager)` + `settle()`
- 检查 `currencyDelta > 0`：Keeper 应得的代币 → `take(currency, receiver)` 
- 如果 currency 是原生 ETH（address(0)），使用 `settle()` 的 value 参数

**注意：Keeper EOA 需要提前 approve 每种代币给 SwapRouter 合约。**

---

## Bug 2: V3/V4 SqrtPriceLimitX96=0 — Swap 将 Revert [HIGH]

### 根因
Uniswap V3/V4 的 swap 函数会验证 `sqrtPriceLimitX96`：
- `zeroForOne=true` 时：要求 `limit > MIN_SQRT_RATIO`（4295128738），0 不满足
- `zeroForOne=false` 时：要求 `limit < MAX_SQRT_RATIO` 且 `limit > currentPrice`，0 不满足

当前代码设置 `SqrtPriceLimitX96: big.NewInt(0)`，**必定导致 revert**。

### 当前代码
**V3** — `keeper/internal/chain/v3.go` 第 186 行：
```go
SqrtPriceLimitX96: big.NewInt(0),
```

**V4** — `keeper/internal/chain/v4.go` 第 293 行：
```go
SqrtPriceLimitX96: big.NewInt(0),
```

### 修复方案
根据 `zeroForOne` 方向设置安全边界：
- `zeroForOne=true`（卖 token0 买 token1）: `SqrtPriceLimitX96 = MIN_SQRT_RATIO + 1` (4295128739)
- `zeroForOne=false`（卖 token1 买 token0）: `SqrtPriceLimitX96 = MAX_SQRT_RATIO - 1` (14614467034852101032872730522039888223787239719434048974450736074256153926415)

常量定义：
```go
const (
    MinSqrtRatio = 4295128739   // MIN_SQRT_RATIO + 1
    MaxSqrtRatio = 14614467034852101032872730522039888223787239719434048974450736074256153926415 // MAX_SQRT_RATIO - 1
)
```

目前在 `v4.go` 和 `v3.go` 的 `ExecuteSwap` 中可以获取 `zeroForOne`：
- V4: 已计算 `zeroForOne` 变量（第 276 行）
- V3: 需要从 tokenIn vs pool token0 比较

### 涉及文件
- 修改: `keeper/internal/chain/v3.go` (ExecuteSwap — 替换 SqrtPriceLimitX96)
- 修改: `keeper/internal/chain/v4.go` (ExecuteSwap — 替换 SqrtPriceLimitX96)

---

## Bug 3: V4 minAmountOut 参数被忽略 [MEDIUM]

### 根因
V2 和 V3 的 `ExecuteSwap` 都使用 `minAmountOut` 参数作为最低输出保障，但 V4 的 `ExecuteSwap` 完全忽略了它。

### 当前代码
- V2 (`v2.go`): `amountOutMin: minAmountOut` ✅
- V3 (`v3.go`): `AmountOutMinimum: minAmountOut` ✅
- V4 (`v4.go`): `minAmountOut` 参数存在但未使用 ❌

### 修复方案
在 V4SwapRouter 合约中添加 `amountOutMinimum` 参数。到 callback 中检查实际输出 >= minimum，否则 revert。
或者在 Go 端，swap 后通过 `QuoteSwap` 验证预估输出 >= minAmountOut（不完美但可作为过渡方案）。

真正安全的做法是在合约层实现——V4 的 `SwapParams` 没有 `amountOutMinimum` 字段，需要在 `unlockCallback` 中手动检查 delta。

### 涉及文件
- 修改: `contracts/contracts/V4SwapRouter.sol` (新增 amountOutMinimum 检查)
- 修改: `keeper/internal/chain/v4.go` (传递 minAmountOut 给合约)

---

## Bug 4: 硬编码 2 gwei Gas Price [LOW]

### 根因
`keeper/internal/chain/tx.go` 使用硬编码的 2 gwei gas price，不跟随网络动态变化。

### 影响
- Sepolia 网络通常 gas price 远低于 2 gwei，可能多付 gas
- 如果网络 gas 价格飙升（不太可能在 Sepolia），交易可能延迟

### 修复方案
使用 `SuggestGasPrice` 或 `eth_gasPrice` RPC 获取当前 gas price，取 `max(suggested, 2*gwei)` 以确保交易能及时打包。

---

## 已修复的 Bug（供参考）

以下 Bug 已在 commit `edb5d1c` 中修复：

1. **DerivedPrice 方向错误** — `DerivedPrice` 使用 token0/token1 而非 baseToken/quoteToken 计算，导致 eth_btc 偏差 124000%
2. **V2/V3 BaseToken 全部硬编码为 BTC** — `buildPoolEntries()` 对所有池子使用 btcAddr 作为 BaseToken，导致 eth_usdt 池子价格方向错误（偏差 -100%）
3. **V4 GetPoolPrice 未排序 token** — Currency0/Currency1 未按地址排序，导致 V4 池子价格计算错误
4. **config.json eth_btc currency 顺序错误** — currency0=ETH > currency1=BTC 违反 V4 的排序要求
5. **snapshot.go 派生价格错误处理** — `if err != nil` 分支仍赋值 derivedPrice，改为 `continue`
6. **targetPrice 查找键不匹配** — 使用 `binancePairMap[pool.Pair]` 替代直接用 pool.Pair 查找 binancePrices
7. **V3 重复函数体** — 编辑遗留的重复代码已删除
8. **未使用的 refPrice 变量** — 已清理
9. **Binance pair name 映射** — btc_usdt→BTCUSDT 等映射已添加
10. **私钥解析崩溃** — 0x 前缀兼容处理
11. **SQLITE_PATH 环境变量** — 已支持

---

## 关键代码位置索引

| 文件 | 行号 | 内容 |
|---|---|---|
| `keeper/internal/chain/v4.go` | 269-313 | ExecuteSwap — 直接调用 PoolManager（Bug 1） |
| `keeper/internal/chain/v3.go` | 154-206 | ExecuteSwap — SqrtPriceLimitX96=0（Bug 2） |
| `keeper/internal/chain/v4.go` | 293 | SqrtPriceLimitX96: big.NewInt(0)（Bug 2） |
| `keeper/internal/chain/v2.go` | 126-160 | ExecuteSwap — 正常（V2 用 Router） |
| `keeper/internal/chain/tx.go` | ~50 | sendTransaction — 硬编码 2 gwei（Bug 4） |
| `contracts/contracts/V4Initializer.sol` | 全文 | 参考 unlock 模式实现 |
| `keeper/internal/keeper/keeper.go` | 295-360 | processBlock 主循环（调用链） |
| `keeper/internal/executor/search.go` | — | 二分搜索最优 swap 量 |
| `keeper/internal/executor/direction.go` | — | deviation→direction 逻辑 |
| `deploy/config.json` | 全文 | 合约地址配置 |

## 关键地址（Sepolia）

| 角色 | 地址 |
|---|---|
| BTC-Beta | 0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B |
| ETH-Beta | 0x6406e1F75E487bDb1bCE15AB5274DAA4c1f9Eb14 |
| USDT-Beta | 0x921368666E8BeaD92fE858C1F95004e3f1AF07e |
| V2 Router | 0xeE567Fe1712Faf6149d80dA1E6934E354124CfE3 |
| V3 SwapRouter | 0x3bFA4769FB09eEfC5a80d6E87c3B9C650f7Ae48E |
| V4 PoolManager | 0xE03A1074c86CFeDd5C142C4F04F1a1536e203543 |
| V4 Quoter | 0x52f0A55671Be5e9F27b0eeB4de1D78898fdf5e0B |
| Keeper EOA | 0x347a8539dfeC1f900B5030b13e4ed89b922dc3D7 |

## Uniswap V4 特殊注意事项

- V4 `currency0 < currency1` — 所有地址必须排序
- V4 使用 `extsload` 读 slot0（PoolManager 无 getSlot0 函数）
- V4 `PoolKey` 序列化包含 fee, tickSpacing, hooks
- V4 swap 必须通过 `unlock/unlockCallback` 模式
- V4 delta 处理：负值 → settle（代币入池），正值 → take（代币出池）
- V4 的 `settle()` 需要先 `transfer` 代币到 PoolManager，然后调用 `settle()`
- V4 的 `take()` 调用后 PoolManager 将代币发给接收者