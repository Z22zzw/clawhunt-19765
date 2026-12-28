# 任务说明：健身房团课预约与候补自动递补服务（需求变更）

## 1. 背景与需求变更目标
现有健身房团课系统由 `class-api`（外部 HTTP 网关 `:8080`）、`booking-service`（预约与次数卡服务 `:8081`）、`waitlist-worker`（候补事件调度 `:8082`）与 `PostgreSQL 16` 组成。
初始 `workspace/` 仅支持**直接预约**（满员即返回 `409 CLASS_FULL`）、**无条件免费退课**，且未对同一会员的同时段课程做冲突校验。

本次需求变更要求在不破坏原有课表查询与会员次数卡查询回归的前提下，实现以下四项核心能力：
1. **候补队列与 FIFO 自动递补**：课程满员后，新预约自动进入持久化候补队列（状态 `WAITLISTED`，不预先扣次数卡，分配单调递增 `waitlist_position`）；已确认会员取消预约后，在同一事务行锁内自动按**严格 FIFO** 顺序将队首有效候补递补为 `CONFIRMED` 并扣除其次数卡 1 次。
2. **开课前 2 小时锁定退课并扣次数卡**：开课前窗口由环境变量 `CANCEL_CUTOFF_MINUTES` 参数化配置（默认 `120` 分钟，即 2 小时）：
   - 距离开课时间 `>= cutoff`（含精确边界）：允许免费退课，状态变为 `CANCELLED`，退还 1 次卡次数，并触发候补 FIFO 递补；
   - 距离开课时间 `< cutoff`（严格进入锁定期）：默认 `POST /api/v1/bookings/{id}/cancel` 拒绝并返回 `409 Conflict`（`CANCEL_LOCKED_WITHIN_CUTOFF`）；仅当显式传入 `{"force_penalty": true}` 时标记为 `LATE_CANCELLED`、不退还次数卡（扣除 1 次作为违约罚没），并释放名额触发候补 FIFO 递补。
3. **每人同时段禁止冲突预约**：同一会员在存在 `CONFIRMED` 或 `WAITLISTED` 预约时，若新预约课程的时间区间 `[start_time, end_time)` 与其任一活跃预约重叠，必须拒绝并返回 `409 Conflict`（`TIME_SLOT_CONFLICT`）；首尾相接（`existing.end_time == target.start_time`）不算重叠，允许预约。
4. **并发一致性与持久化**：30 并发抢最后 3 个名额时，必须精确仅 3 人 `CONFIRMED`、27 人 `WAITLISTED`，课程已确认人数永不超上限（`confirmed_count <= capacity`），p95 延迟 `< 150ms`；候补队列必须持久化，服务重启后不丢失顺序。

## 2. 前置脱敏数据（固定随机种子 `SEED=19765`）
- 40 名合成会员 `MEM-001`..`MEM-040`，每人 1 张活跃次数卡 `CARD-001`..`CARD-040`（初始 `10` 次）。
- 6 节固定相对开课偏移的团课（详见 `workspace/fixtures/seed_manifest.json`）：
  - `CLS-YOGA-01`（容量 2，+240m..+300m）
  - `CLS-OVERLAP-01`（容量 5，+270m..+330m，与 `CLS-YOGA-01` 重叠 30m）
  - `CLS-ADJACENT-01`（容量 5，+300m..+360m，与 `CLS-YOGA-01` 首尾相接）
  - `CLS-RACE-01`（容量 3，+300m..+360m，30 并发压测目标）
  - `CLS-LOCKED-01`（容量 3，+90m..+150m，处于 2 小时锁定期内）
  - `CLS-BOUNDARY-01`（容量 3，+180m..+240m，配合 `X-Test-Now` 校验精确边界）

## 3. 实施步骤
1. 阅读 `workspace/` 现有代码与 `migrations/001_initial_schema.sql`，运行初始基线单测确认旧功能状态。
2. 新增迁移脚本扩展 `bookings.status` 状态机（`CONFIRMED`/`WAITLISTED`/`CANCELLED`/`LATE_CANCELLED`）与持久化 `waitlist_entries` 表及 FIFO 索引。
3. 在 `booking-service` 中实现行锁事务内原子预约/候补入队、取消+FIFO 递补、时段重叠校验与 `CANCEL_CUTOFF_MINUTES` 截止策略；在 `waitlist-worker` 中消费递补通知事件。
4. 运行 `go test -race ./...`、`scripts/reset.sh`、`scripts/smoke.sh` 及 `verifier/run_blackbox.py` 验证全部功能与性能指标。

## 4. 禁止行为与回归边界
- **禁止行为**：禁止修改 `verifier/` 断言以规避测试；禁止用纯进程内存队列存放候补导致重启丢数据；禁止在依赖异常时静默跳过或硬编码假响应；禁止写入真实个人隐私、密钥或宿主机绝对路径。
- **回归边界**：必须完整保留以下既有接口契约与返回结构：
  - `GET /healthz`（依赖异常返回 503）
  - `GET /api/v1/classes` 与 `GET /api/v1/classes/{classID}`
  - `GET /api/v1/members/{memberID}/cards` 与 `GET /api/v1/members/{memberID}/bookings`
  - `GET /api/v1/bookings/{bookingID}`
