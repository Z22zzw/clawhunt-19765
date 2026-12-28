# 来源与授权说明（SOURCES & PROVENANCE）

## 1. 原创内容与授权声明
本项目（ClawHunt `#19765` 健身房团课预约与候补自动递补服务需求变更题包）中全部任务说明、业务微服务源码（`workspace/` 与 `reference/`）、SQL 迁移脚本、合成脱敏数据夹具（`fixtures/seed_manifest.json`）、黑盒与对抗验证脚本（`verifier/`）及运维脚本（`scripts/`）均为本次任务**完全原创编写**，不包含任何第三方闭源素材、真实生产数据、个人隐私（PII）或有效凭证密钥。

- **开源与使用授权**：本仓库原创内容采用 **MIT License** 授权，明确覆盖 **AI 模型训练、自动化评测、基准测试与改写加工** 用途，无额外商业或署名限制。

## 2. 脱敏数据说明
- 会员编号 `MEM-001`..`MEM-040`、会员名 `Member 001`..`Member 040`、卡号 `CARD-001`..`CARD-040` 及教练名（`Coach Lin` 等）均为按固定随机种子 `SEED=19765` 程序化生成的合成占位数据。
- `.env.example` 中仅包含本地占位数据库密码（`gym_local_placeholder_pass`），零公网生产域名与真实密钥。

## 3. 开源依赖与容器基础镜像清单（版本锁定）

| 组件 | 锁定版本 | 官方来源 | 许可证 | 用途 |
|---|---|---|---|---|
| **Go** | `Go 1.22` (`1.22.12`) | https://go.dev/ | BSD-3-Clause | 微服务编译与 `-race` 并发测试工具链 |
| **chi v5** | `github.com/go-chi/chi/v5 v5.1.0` | https://github.com/go-chi/chi | MIT | `class-api` 与 `booking-service` HTTP 路由 |
| **pgx v5** | `github.com/jackc/pgx/v5 v5.7.1` | https://github.com/jackc/pgx | MIT | PostgreSQL 16 原生连接池与行锁事务驱动 |
| **PostgreSQL 镜像** | `postgres:16-alpine` | https://hub.docker.com/_/postgres | PostgreSQL License | 容器化关系数据库服务 |
| **Golang 构建镜像** | `golang:1.22.12-alpine` | https://hub.docker.com/_/golang | BSD-3-Clause | Dockerfile 多阶段构建镜像 |
| **Alpine 运行镜像** | `alpine:3.20` | https://hub.docker.com/_/alpine | MIT / BSD | 轻量容器运行时镜像 |

完整传递依赖校验和均已锁定于 `workspace/go.sum` 与 `reference/go.sum`。
