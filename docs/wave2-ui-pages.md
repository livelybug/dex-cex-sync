# Wave 2 实施提示词：ui-pages

分支：`wave2/ui-pages`
模块：M8 价格走势图 + M10 用户数据

---

## 项目背景

在 Sepolia 测试网上构建简易 DEX 系统。Wave 0 和 Wave 1 已完成。你的任务是给前端添加价格走势图和用户数据页面。

## 你的分支

```bash
git checkout wave2/ui-pages
```

## 当前代码状态

ui/ 目录已有：

- `src/components/wallet/WalletButton.tsx` + `WalletProvider.tsx` — MetaMask 连接
- `src/hooks/useWallet.ts` — 钱包状态管理
- `src/hooks/useContracts.ts` — 合约交互
- `src/config/contracts.ts` — 合约地址配置（mock）
- `src/components/layout/Header.tsx` + `Layout.tsx` — 布局
- `src/components/ui/Button.tsx` — 通用按钮
- `src/App.tsx` — 主页面（已使用 Layout 包裹）
- 依赖：react 19, ethers 6, recharts 3, vite 8

你需要新增：

- `src/api/keeper.ts` — Keeper API 调用封装
- `src/components/PriceChart.tsx` — 价格走势图
- `src/components/PairSelector.tsx` — 交易对选择器
- `src/components/Balances.tsx` — 持仓页面
- `src/components/TransactionHistory.tsx` — 交易历史
- 修改 `src/App.tsx` — 加入新页面结构

## 设计决策（已确认）

| 决策 | 选择 |
|---|---|
| 前端数据更新 | 每 15s 轮询增量，默认 1 小时，`?hours=N` 扩展 |
| 价格快照池子 | 5 个池子（含 V2 BTC/USDT） |

## 详细步骤

### 2B.1 — API 调用封装

- 文件：`src/api/keeper.ts`
- 基础 URL：`import.meta.env.VITE_KEEPER_API_URL` || `http://localhost:8080`
- 类型定义和函数：

```typescript
export interface PriceDataPoint {
  pool_address: string
  pool_version: string
  pair: string
  chain_price: number
  binance_price: number
  deviation: number
  block_number: number
  timestamp: string
}

export interface BalanceEntry {
  address: string
  balances: {
    btc_beta: string
    eth_beta: string
    usdt_beta: string
  }
}

export interface TransactionEntry {
  block_number: number
  tx_hash: string
  log_index: number
  pool_address: string
  sender: string
  amount0_in: string
  amount1_in: string
  amount0_out: string
  amount1_out: string
  timestamp: string
}

export interface KeeperPoolStatus {
  pair: string
  pool_version: string
  deviation: number
  last_correction: string
}

export interface KeeperStatus {
  status: string
  last_checked_block: number
  pools: KeeperPoolStatus[]
}

export async function fetchPriceHistory(
  pair: string,
  pool?: string,
  hours?: number
): Promise<PriceDataPoint[]>

export async function fetchBalances(): Promise<BalanceEntry[]>

export async function fetchTransactions(
  address?: string
): Promise<TransactionEntry[]>

export async function fetchKeeperStatus(): Promise<KeeperStatus>
```

- 每个 fetch 函数内部用 `fetch()` + `.json()` 解析
- 错误处理：非 200 抛 Error，网络错误直接抛

### 2B.2 — 价格走势折线图

- 文件：`src/components/PriceChart.tsx`
- 使用 Recharts `<LineChart>` + `<Line>` + `<XAxis>` + `<YAxis>` + `<Tooltip>` + `<Legend>`
- 显示 chain_price 和 binance_price 两条线
- X 轴：时间（格式化 HH:mm:ss）；Y 轴：价格
- 数据获取：每 15 秒调用 `fetchPriceHistory(pair, pool, 1)` 增量拉取
- 增量逻辑：记录 lastTimestamp，下次请求后过滤新数据点拼接到已有 state
- Props: `pair: string`, `pool?: string`
- 用 `useEffect` + `setInterval` 实现定时刷新

### 2B.3 — 交易对选择器

- 文件：`src/components/PairSelector.tsx`
- 5 个选项：

```typescript
const POOLS = [
  { label: 'V2 BTC-USDT',  pair: 'BTC-USDT', pool: 'v2' },
  { label: 'V3 BTC-USDT',  pair: 'BTC-USDT', pool: 'v3' },
  { label: 'V4 BTC-USDT',  pair: 'BTC-USDT', pool: 'v4' },
  { label: 'V4 ETH-USDT',  pair: 'ETH-USDT', pool: 'v4' },
  { label: 'V4 ETH-BTC',   pair: 'ETH-BTC',  pool: 'v4' },
]
```

- Props: `selected: { pair: string; pool: string }`, `onSelect: (pair: string, pool: string) => void`
- 样式：按钮组，选中项高亮

### 2B.4 — 持仓页面

- 文件：`src/components/Balances.tsx`
- 调用 `fetchBalances()`
- 表格展示：地址 | BTC-Beta | ETH-Beta | USDT-Beta
- 数值从 wei 转换为人类可读（除以 1e18，保留 4 位小数）
- 工具函数：`formatWei(wei: string): string`
- 加载中显示 "Loading..."

### 2B.5 — 交易历史页面

- 文件：`src/components/TransactionHistory.tsx`
- 调用 `fetchTransactions()`
- 表格展示：区块号 | TxHash | 发送者 | Amount0In | Amount1In | Amount0Out | Amount1Out | 时间
- TxHash 显示可点击链接：`https://sepolia.etherscan.io/tx/${tx_hash}`
- 如果钱包已连接（useWallet 获取 address），默认过滤当前地址
- 时间格式化：ISO → 本地时间字符串

### 2B.6 — 整合到 App.tsx

修改 App.tsx，加入页面结构：

```
┌─────────────────────────────────────┐
│ Header (已有，含 WalletButton)      │
├─────────────────────────────────────┤
│ PairSelector                        │
├─────────────────────────────────────┤
│ PriceChart                          │
├─────────────────────────────────────┤
│ [持仓] [交易历史]  ← tab 切换      │
├─────────────────────────────────────┤
│ Balances 或 TransactionHistory      │
└─────────────────────────────────────┘
```

- 不需要 react-router，用 state 管理当前 tab 即可
- state: `selectedPool: { pair, pool }`, `activeTab: 'balances' | 'history'`

### 2B.7 — 验证

```bash
cd ui
npm run build
```

然后在浏览器中验证：价格图、持仓、交易历史均能展示数据。

## 风格要求

- TypeScript strict mode
- 函数组件 + hooks
- Props 用 interface 定义
- 不用 React.FC
- ethers.js v6 API（注意 v5/v6 差异）
- CSS 用已有 App.css 风格，或组件内 style 对象
- 不引入新的第三方依赖（已有 recharts、ethers、react）

## 验收标准

以下全部通过才算完成：

1. 价格走势图能展示至少一个交易对的数据
2. 多交易对选择器能切换
3. 持仓页面能展示地址余额
4. 交易历史页面能展示记录
5. `npm run build` 无错误
