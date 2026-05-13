# 测试环境搭建指南

链上合约已部署在 Sepolia 测试网，本文档仅指导启动本地 Keeper 和前端 UI。

## 前置条件

| 工具 | 最低版本 | 验证命令 |
|------|---------|---------|
| Node.js | ≥ 18 | `node -v` |
| npm | ≥ 9 | `npm -v` |
| Go | ≥ 1.22 | `go version` |

## 1. 确认配置文件

`deploy/.env` 已预填 Sepolia RPC 和 Keeper 私钥，确认以下四项存在即可：

```
SEPOLIA_RPC_URL=https://...
SEPOLIA_WS_URL=wss://...
PRIVATE_KEY=...
KEEPER_ADDR=0x...
```

`deploy/contracts.json` 和 `deploy/config.json` 包含已部署的合约地址，无需修改。

## 2. 启动 Keeper（后端）

```bash
# 编译
cd keeper && go build -o keeper ./cmd/keeper/ && cd ..

# 创建数据目录
mkdir -p keeper/data

# 启动（前台运行，Ctrl+C 停止）
cd keeper

CONFIG_PATH=../deploy/config.json \
SQLITE_PATH=data/keeper.db \
SEPOLIA_RPC_URL=$(grep SEPOLIA_RPC_URL ../deploy/.env | cut -d= -f2) \
SEPOLIA_WS_URL=$(grep SEPOLIA_WS_URL ../deploy/.env | cut -d= -f2) \
PRIVATE_KEY=$(grep PRIVATE_KEY ../deploy/.env | cut -d= -f2) \
./keeper

cd ..
```

> 后台运行：`cd keeper && nohup ./keeper > keeper.log 2>&1 & cd ..`（记得先设好环境变量）

启动成功后输出类似：

```
API server listening on :8080
```

Keeper HTTP API: `http://localhost:8080`

## 3. 启动前端 UI

```bash
# 安装依赖
cd ui && npm install && cd ..

# 配置 Keeper API 地址
echo 'VITE_KEEPER_API_URL=http://localhost:8080' > ui/.env

# 启动开发服务器（前台运行，Ctrl+C 停止）
cd ui && npx vite --host 0.0.0.0 && cd ..
```

> 后台运行：`cd ui && nohup npx vite --host 0.0.0.0 > vite.log 2>&1 & cd ..`

前端地址: `http://localhost:5173`

## 4. 验证

```bash
# Keeper API 应返回 JSON 状态
curl http://localhost:8080/api/keeper-status
```

浏览器打开 `http://localhost:5173`，确认能够：
- 连接 MetaMask 钱包（切换到 Sepolia 测试网）
- 查看价格走势折线图
- 查看 Keeper 运行状态
- 在 V2 BTC-Beta/USDT-Beta 池子执行 Swap

## 5. 停止服务

```bash
pkill -f "./keeper"
pkill -f "vite"
```

## 常见问题

**Keeper 启动报 "Insufficient ETH balance"** — Keeper 地址 Sepolia ETH 不足，从 [Sepolia Faucet](https://www.alchemy.com/faucets/ethereum-sepolia) 领取。

**前端无法连接 Keeper API** — 检查 `ui/.env` 中 `VITE_KEEPER_API_URL` 是否正确。

**MetaMask 看不到代币余额** — 手动添加代币合约地址（见 `contracts/tokens.json`）。

**端口被占用** — 修改 Keeper 端口：编辑 `deploy/config.json` 的 `api_port`，同步修改 `ui/.env` 的 `VITE_KEEPER_API_URL`。
