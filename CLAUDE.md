# CLAUDE.md

## 项目概述

在 Sepolia 测试网上构建简易 DEX 系统：一键部署 ERC20 代币 + Uniswap V2/V3/V4 池子 + Go 价格同步机器人（Keeper）+ React Web UI。Keeper 监控链上价格与 Binance 参考价格偏差，超 ±1% 自动执行修正 swap。

## 仓库结构

```
dex-cex-sync/
├── contracts/          # Hardhat 部署脚本 + Solidity 合约 + Foundry 单元测试
├── keeper/             # Go 价格同步机器人（go-ethereum + SQLite + HTTP API）
├── ui/                 # React 前端（ethers.js + MetaMask + Recharts）
├── deploy/             # docker-compose.yml + contracts.json（部署输出）
├── scripts/            # 集成测试脚本
└── docs/               # PRD.md, PLAN.md, CONTEXT.md, UI-DESIGN.md
```

## 技术栈

| 组件 | 技术 |
|------|------|
| 合约 | Solidity + Hardhat（部署）+ Foundry（测试） |
| 后端 | Go（go-ethereum, modernc.org/sqlite（纯 Go，免 CGO）, net/http） |
| 前端 | React + ethers.js + MetaMask + Recharts |

- If lack of knowledge or not fully confident due to lack of reference, use context7 MCP to check:
    + The 技术栈, like: docs.soliditylang.org, hardhat.org/docs,www.getfoundry.sh
    + developers.uniswap.org/docs (V2/V3/V4)
    + ethereum.org/developers/

## Agent skills

### Deploy
If questions on Cloudflare deployment command wrangler, use MCP context7 to check.

### Issue tracker

Issues are tracked as GitHub Issues (via `gh`). See `docs/agents/issue-tracker.md`.

### Triage labels

Default triage vocabulary: needs-triage, needs-info, ready-for-agent, ready-for-human, wontfix. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one GLOSSARY.md + docs/adr/ at the repo root. See `docs/agents/domain.md`.
