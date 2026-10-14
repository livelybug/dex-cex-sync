# 测试环境搭建指南

链上合约已部署在 Sepolia 测试网，本文档仅指导启动本地 Keeper 和前端 UI。云端部署（Keeper → Cloudflare Containers，UI → Workers 静态资源）见 [DEPLOYMENT.md](DEPLOYMENT.md) §11–§12：推送 `main` 会自动重新部署 UI，`./deploy/cloudflare-keeper.sh` 与 `./deploy/cloudflare-ui.sh` 负责管理。本地流程保留，但云端部署是当前主路径。

## 前置条件

| 工具 | 最低版本 | 验证命令 |
|------|---------|---------|
| Node.js | ≥ 18 | `node -v` |
| npm | ≥ 9 | `npm -v` |
| Go | ≥ 1.22 | `go version` |

## 1. 确认配置文件

`deploy/.env` 已预填 Sepolia RPC 和 Keeper 私钥，确认以下三项存在即可：

```
SEPOLIA_RPC_URL=https://...
SEPOLIA_WS_URL=wss://...
PRIVATE_KEY=...
```

KEEPER_ADDR 已不再需要——Keeper 地址由 `PRIVATE_KEY` 推导（DEPLOYMENT.md §6）。

`deploy/contracts.json` 和 `deploy/config.json` 包含已部署的合约地址，无需修改。

## 2. 启动 Keeper（后端）

```bash
# 编译
cd keeper && go build -o keeper ./cmd/keeper/ && cd ..

# 创建数据目录
mkdir -p keeper/data

# 启动（前台运行，Ctrl+C 停止）
scripts/start-local.sh
```

启动成功后输出类似：

```
API server listening on :8080
```

Keeper HTTP API: `http://localhost:8080`

## 3. 启动前端 UI

```bash
# 安装依赖
cd ui && npm install && cd ..

scripts/start-ui.sh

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

