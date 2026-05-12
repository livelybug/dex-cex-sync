# Web UI 设计决策清单

生成时间：2026-05-12

## 页面与路由

| 页面 | 路由 | 承载模块 | 说明 |
|---|---|---|---|
| Dashboard（仪表盘） | `/` | M8 价格走势 + Keeper 状态摘要 | 首页，一眼看完所有池子和价格 |
| Swap（交易） | `/swap` | M9 正常 swap + 闪电操控 | 独立页面，完整交互区域 |
| Portfolio（资产） | `/portfolio` | M10 持仓状态 + 交易历史 | 当前连接钱包的数据 |
| Keeper（状态） | `/keeper` | M10 Keeper 运行详情 | 运维视角 |

导航模型：顶部导航栏（Dashboard / Swap / Portfolio / Keeper）+ 右侧钱包连接按钮。

## 数据流

| 数据 | 来源 | 获取方式 |
|---|---|---|
| 价格走势折线图 | 链上 Swap 事件 | 先查历史事件初始化 → 再订阅新事件实时追加 |
| 用户持仓 / 交易历史 | Keeper HTTP API（SQLite） | fetch API |
| Keeper 状态（在线、偏差、修正记录） | Keeper HTTP API | fetch API |
| Swap / 闪电操控交易 | 链上合约 | ethers.js 调用 |

## 各页面设计决策

### Dashboard `/`

**价格走势折线图区域：**
- 5 个交易对，2×3 网格迷你折线图
- 交易对：V2 BTC/USDT、V3 BTC/USDT、V4 BTC/USDT、V4 ETH/USDT、V4 ETH/BTC
- 默认时间窗口：最近 5 分钟
- 数据粒度：每 Swap 事件一个数据点
- 点击迷你图进入全屏大图
- Keeper 修正交易用不同颜色标记（区分自然交易）
- 空状态：「等待首次交易...」
- 加载状态：骨架屏

**Keeper 状态摘要（Dashboard 底部或侧栏）：**
- 运行状态指示灯（绿/红）
- 当前各池子最大偏差

### Swap `/swap`

**单一面板，模式切换：**

正常模式（默认）：

```
┌──────────────────────────┐
│  [卖出 BTC-Beta] [卖出 USDT-Beta]  ← 方向 tab
│                          │
│  数量: [______]          │
│           ↓↑ 翻转        │
│  获得: ~XXX token        │
│                          │
│  池子价格: 1 BTC = X USDT│
│  滑点容忍: 0.5%          │
│                          │
│  [执行 Swap]             │
└──────────────────────────┘
```

闪电操控模式（toggle 切换）：

```
┌─────────────────────────────┐
│  闪电操控                    │
│  目标价格: [______] USDT     │
│  当前价格: 102,350.00        │
│                             │
│  ── 计算结果 ──              │
│  需买入: 0.5 BTC-Beta       │
│  需支付: ~51,175 USDT-Beta  │
│  预期滑点: 0.32%             │
│  预估 Gas: 0.0025 ETH       │
│  总成本: ~51,275 USDT 等值   │
│                             │
│  [⚡ 执行操控]               │
└─────────────────────────────┘
```

- 固定交易对：BTC-Beta/USDT-Beta（V2），无 token 选择器
- 「最低成本优化」不作为独立组件，融入闪电操控面板的计算结果区

### Portfolio `/portfolio`

**上半部分 — 持仓卡片（3 张并排）：**
- BTC-Beta / USDT-Beta / ETH-Beta
- 每张：余额（大数字）、当前价格、USDT 等值估值
- 空状态：「Connect wallet to view your portfolio」

**下半部分 — 交易历史表格：**
- 列：时间 / 交易对 / 方向（Buy/Sell） / 数量 / 价格 / TxHash（缩略 + Etherscan 链接）
- 默认时间倒序，最近 20 条
- 空状态：「No transactions yet」

### Keeper `/keeper`

**顶部 — 状态横幅：**
- 状态指示器（绿点「运行中」/ 红点「离线」）
- 最后心跳时间（如「上次检查: 2 秒前」）
- 运行的交易对列表

**中部 — 当前偏差卡片（3 张并排）：**
- BTC-Beta/USDT-Beta：V3 偏差 + V4 偏差
- ETH-Beta/USDT-Beta：V4 偏差
- ETH-Beta/BTC-Beta：V4 偏差（派生，信息性展示）
- 每张：Binance 参考价 / 链上价 / 偏差 % / 是否超阈值

**下部 — 修正记录表格：**
- 列：时间 / 池子 / 方向 / 金额 / TxHash / 修正前偏差 → 修正后偏差
- 最近 50 条，分页

## 钱包连接行为

| 状态 | 展示 |
|---|---|
| 未连接 |「Connect Wallet」按钮 |
| 正在连接 | 按钮 loading |
| 已连接 | 地址缩写 + 余额下拉面板 |
| 错误网络 | 自动调 switchEthereumChain + 警告提示 |

点击已连接地址 → 弹出余额下拉面板：显示 BTC-Beta / USDT-Beta / ETH-Beta 余额。

## 错误与空状态

| 场景 | 处理 |
|---|---|
| MetaMask 未安装 | 全局提示安装 MetaMask，提供链接 |
| 钱包未连接 | Dashboard / Portfolio 显示占位引导 |
| 正在加载价格数据 | 折线图区域骨架屏 |
| 暂无 Swap 事件（新池子） | 折线图空状态「等待首次交易...」 |
| API 不可达（Keeper 离线） | Portfolio / Keeper 页错误 banner + 重试 |
| Swap 交易失败 | 错误提示（reverted / insufficient funds 等） |
| 网络错误（RPC 不可用） | 顶部全局错误 banner |

## 视觉方向

**Dark Terminal 专业仪表盘：**
- 深色背景 + 高对比数据
- 绿色/红色编码涨跌
- 低饱和蓝灰调辅助
- 类似 Bloomberg Terminal / TradingView 的专业感
- 无 UI 组件库，从零编写所有组件

## 技术栈

| 类别 | 选型 |
|---|---|
| 构建工具 | Vite |
| 框架 | React + TypeScript |
| 链上交互 | ethers.js v6 |
| 图表库 | Recharts |
| CSS | Tailwind CSS |
| 路由 | React Router v6 |
| UI 组件库 | 不使用 |

## 响应式

仅支持 Desktop（≥1024px）。低于此宽度显示「请在桌面端打开」提示。

## 数据模型

### PricePoint（价格数据点）

```ts
type PricePoint = {
  timestamp: number      // 区块时间戳 (ms)
  price: number          // 成交价格 (token1/token0)
  amount0: string        // swap 数量
  isKeeperTrade: boolean // 是否来自 Keeper 地址（着色区分）
}
```
