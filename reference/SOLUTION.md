# 参考实现说明（Reference Solution）

本目录 `reference/` 提供需求变更后的完整 Go 1.22 微服务参考实现，涵盖以下四项关键改造：

1. **状态机与持久化候补索引（`migrations/002_waitlist_and_status.sql`）**
   - 扩展 `bookings.status` 约束为 `CONFIRMED` / `WAITLISTED` / `CANCELLED` / `LATE_CANCELLED`，新增 `waitlist_position` 与 `penalty_applied` 字段。
   - 新增持久化 `waitlist_entries` 表与联合索引 `idx_waitlist_class_fifo (class_id, position ASC, created_at ASC)`，保障重启不丢候补且严格 FIFO。
   - 新增 `promotion_events` 出箱表供 `waitlist-worker` 轮询派发递补通知。

2. **行锁事务内原子取消与 FIFO 递补（`internal/store/store.go`）**
   - PostgreSQL 16 适配器（`PostgresStore`）在单个事务内对 `group_classes` 与 `bookings` 行加 `FOR UPDATE` 锁，并结合 `FOR UPDATE OF w SKIP LOCKED` 选取队首有效候补，在一次提交中原子完成：原预约取消、次数卡结算、候补转正、扣减递补会员次数卡与写入出箱事件。
   - 本地无 Docker 时的等价文件持久化适配器（`FileStore`）在进程互斥锁内执行等价事务语义，并通过临时文件原子 `os.Rename` 落盘，确保服务重启后候补顺序与状态完全保留。

3. **同时段重叠区间校验（`intervalsOverlap`）**
   - 预约前在事务内检查会员全部 `CONFIRMED` / `WAITLISTED` 活跃预约，采用左闭右开区间重叠判定 `a.start < b.end && b.start < a.end`：重叠即返回 `409 TIME_SLOT_CONFLICT`，首尾相接（`a.end == b.start`）正常放行。

4. **截止时间策略参数化配置（`CANCEL_CUTOFF_MINUTES`）**
   - 从环境变量读取 `CANCEL_CUTOFF_MINUTES`（默认 `120`）并在 `/healthz` 公开暴露，距离开课 `< cutoff` 时默认返回 `409 CANCEL_LOCKED_WITHIN_CUTOFF`，显式传入 `{"force_penalty": true}` 时标记 `LATE_CANCELLED` 并罚没 1 次卡次数。
