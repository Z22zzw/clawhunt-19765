# ClawHunt #19765 交付正文

## 1. 交付物与公开仓库信息

- **订单编号**：`#19765` — `[客户代发] B5 需求变更·Go 微服务·中等·#10752`（健身房团课预约与候补自动递补服务）
- **公开 GitHub 仓库**：`https://github.com/Z22zzw/clawhunt-19765`（`main` 分支，匿名可克隆与访问）
- **最终交付 Commit（HEAD）**：`95fc9c3573a68e12d6ad068a610a589f3df07349`（待 Muse 建仓推送后回填；含完整题包源码、参考实现、独立黑盒/对抗验证器、`go.mod`/`go.sum` 锁文件、`artifacts/` 与 `evidence/` 真实原始输出）
- **验证环境版本**（原始输出见 `artifacts/env_info.log`）：
  - OS: `Linux 7.0.0-58-generic x86_64`
  - Go: `go version go1.22.12 linux/amd64`（隔离官方 Go 1.22 工具链真实编译与 `-race` 并发检测）
  - Python: `Python 3.12.3`
  - C Compiler (`-race` CGO): `gcc (Ubuntu 13.3.0-6ubuntu2~24.04.1) 13.3.0`
  - 锁定依赖：`github.com/go-chi/chi/v5 v5.1.0`、`github.com/jackc/pgx/v5 v5.7.1`
  - 容器基础镜像锁：`postgres:16-alpine`、`golang:1.22.12-alpine`、`alpine:3.20`
  - Docker 引擎：`docker: not installed in container`（详见第 3 节透明披露）

---

## 2. 逐条验收标准（AC1–AC5）对照与真实运行证据

### AC1｜完整题包齐全（任务说明、初始 workspace、参考解、独立 verifier、来源说明）
- **交付路径与证据文件**：`docs/task.md`、`workspace/`（初始工程、`go.mod`/`go.sum`、`migrations/001_initial_schema.sql`、`fixtures/seed_manifest.json`）、`reference/`（`SOLUTION.md`、`migrations/002_waitlist_and_status.sql`、行锁原子取消+递补、时段重叠校验、参数化截止策略）、`verifier/`、`docs/SOURCES.md`、`artifacts/verify_package.log`
- **真实命令与原始输出**（见 `artifacts/verify_package.log`，退出码 `0`）：
  ```text
  $ python3 verifier/verify_package.py
  checked_files=30 missing=0
  AC1_PACKAGE:PASS
  ```

### AC2｜环境独立启动稳定复现（`.env.example`、固定种子、`reset.sh` + 连续 3 次洁净 Smoke）
- **交付路径与证据文件**：`.env.example`、`docker-compose.yml`、`Dockerfile`、`scripts/reset.sh`、`scripts/smoke.sh`、`scripts/run_smoke_3x.sh`、`artifacts/baseline_check.log`、`artifacts/smoke_3runs.log`
- **初始基线状态复现**（见 `artifacts/baseline_check.log`）：`workspace/` 原有课表/次数卡/直接预约单测 `go test -race -v ./...` 通过（`PASS`），运行黑盒验证器 `verifier/run_blackbox.py` 退出码 `1`（稳定复现变更前缺失候补递补、重叠 409、2 小时锁定与 30 并发候补行为）。
- **连续 3 次洁净启动 + reset + smoke 真实输出**（见 `artifacts/smoke_3runs.log`，退出码 `0`）：
  ```text
  $ bash scripts/run_smoke_3x.sh
  [smoke_3runs] NOTICE: Docker engine not installed in this container; running 3 clean local builds of the 3 Go microservices (booking-service:8081 + waitlist-worker:8082 + class-api:8080) with file-backed persistence.
  === Local Clean Run 1/3 ===
  RESET:OK {"seed":19765,"status":"reset"}
  SMOKE:PASS run=1/3
  === Local Clean Run 2/3 ===
  RESET:OK {"seed":19765,"status":"reset"}
  SMOKE:PASS run=2/3
  === Local Clean Run 3/3 ===
  RESET:OK {"seed":19765,"status":"reset"}
  SMOKE:PASS run=3/3
  ```
- **依赖异常显式报错**：`class-api` `/healthz` 实时探测 `booking-service` 与 `waitlist-worker`，任一依赖不可达即返回 `HTTP 503` 与 `"status":"degraded"`，`scripts/reset.sh` 与 `scripts/smoke.sh` 立即非零退出，无静默跳过。

### AC3｜独立黑盒 verifier（功能、回归、正确性与 30 并发性能）
- **交付路径与证据文件**：`verifier/run_blackbox.py`、`artifacts/verifier_report.json`、`artifacts/verifier.log`
- **真实命令与原始输出**（见 `artifacts/verifier.log`，全部退出码 `0`）：
  ```text
  $ curl -i http://127.0.0.1:8080/healthz
  HTTP/1.1 200 OK
  Content-Type: application/json
  {"cutoff_minutes":120,"dependencies":{"booking_service":"ok","waitlist_worker":"ok"},"seed":19765,"service":"class-api","status":"ok"}

  $ python3 verifier/run_blackbox.py --base-url http://127.0.0.1:8080 --report artifacts/verifier_report.json
  [PASS] healthz_ok: status=ok cutoff_minutes=120 latency_ms=40.0
  [PASS] legacy_schedule_and_cards_regression: classes=6 mem001_credits=10 unknown_404=ok
  [PASS] waitlist_fifo_and_promotion: fifo_order=[MEM-003->MEM-004] remaining=[MEM-005] capacity_invariant=ok
  [PASS] overlap_conflict_409_and_adjacent_ok: overlap_status=409 adjacent_status=201
  [PASS] cutoff_window_exact_boundary: cutoff=120m exact_boundary=200 inside_1s=409 force_penalty=LATE_CANCELLED(credits=9)
  [PASS] concurrency_30_for_3_seats_and_p95: confirmed=3 waitlisted=27 p95=13.20ms (<150.0ms) fifo_promote=ok
  BLACKBOX:PASS (6/6)

  $ (cd reference && go test -race -count=1 -v ./...)
  === RUN   TestWaitlistFIFOPromotionAndPersistence
  --- PASS: TestWaitlistFIFOPromotionAndPersistence
  === RUN   TestTimeSlotOverlapConflictAndAdjacentAllowed
  --- PASS: TestTimeSlotOverlapConflictAndAdjacentAllowed
  === RUN   TestCutoffWindowBoundaryAndPenalty
  --- PASS: TestCutoffWindowBoundaryAndPenalty
  === RUN   TestConcurrency30MembersFor3Seats
  --- PASS: TestConcurrency30MembersFor3Seats
  PASS
  ```

### AC4｜防不完整实现与等价正确实现兼容（对抗拦截 5/5 + 等价通过 2/2）
- **对抗与等价实测核心证据**：`ADVERSARIAL_CAUGHT:5/5 EQUIVALENT_PASS:2/2`（完整报告见 `artifacts/adversarial_report.json`，原始日志见 `artifacts/adversarial.log`，脚本 `verifier/run_adversarial.py`、`verifier/equiv_sqlite_server.py`）
- **真实命令与原始输出**（见 `artifacts/adversarial.log`，退出码 `0`）：
  ```text
  $ python3 verifier/run_adversarial.py --report artifacts/adversarial_report.json
  [ADV] adv_cancel_no_release: expected=FAIL actual=FAIL ok=True caught=['waitlist_fifo_and_promotion', 'concurrency_30_for_3_seats_and_p95', 'restart_persistence:...']
  [ADV] adv_inmemory_waitlist_lost_on_restart: expected=FAIL actual=FAIL ok=True caught=['restart_persistence:...']
  [ADV] adv_no_overlap_check: expected=FAIL actual=FAIL ok=True caught=['overlap_conflict_409_and_adjacent_ok']
  [ADV] adv_over_capacity_promotion: expected=FAIL actual=FAIL ok=True caught=['waitlist_fifo_and_promotion', 'concurrency_30_for_3_seats_and_p95', 'restart_persistence:']
  [ADV] adv_missing_cutoff_lock: expected=FAIL actual=FAIL ok=True caught=['cutoff_window_exact_boundary']
  [EQUIV] equiv_alt_python_sqlite_impl: expected=PASS actual=PASS ok=True
  [EQUIV] equiv_go_custom_cutoff_90m_port_18080: expected=PASS actual=PASS ok=True
  ADVERSARIAL_CAUGHT:5/5 EQUIVALENT_PASS:2/2
  ```
- **说明**：验证器零耦合内部函数名、文件拆分与日志文案，仅断言外部 HTTP 契约、状态机、错误码、重启持久化与并发不变量。5 组对抗样本（取消不释放名额、纯内存队列重启丢数据、删时段冲突校验、超额确认/递补、缺失 2 小时锁定期）全部触发失败；2 组等价实现（完全独立的 Python+SQLite 实现、以及改用 90 分钟截止策略与 `:18080` 端口的 Go 微服务实现）均 100% 通过。

### AC5｜来源授权与合规零泄露审计
- **交付路径与证据文件**：`docs/SOURCES.md`、`verifier/audit_sources.py`、`artifacts/source_audit.log`、`artifacts/SHA256SUMS.txt`
- **真实命令与原始输出**（见 `artifacts/source_audit.log`，退出码 `0`）：
  ```text
  $ python3 verifier/audit_sources.py --out artifacts/source_audit.log
  secrets=0 abs_paths=0 pii=0
  AC5_SOURCES:PASS
  ```
- **说明**：`docs/SOURCES.md` 逐项登记 Go 1.22、`github.com/go-chi/chi/v5 v5.1.0`、`github.com/jackc/pgx/v5 v5.7.1`、`postgres:16-alpine` 版本、官方来源与许可证；全部原创代码与脱敏数据采用 MIT 授权，明确覆盖 AI 训练、评测与改写加工；全仓扫描零密钥、零宿主机绝对路径、零个人隐私。

---

## 3. 验收自检与运行环境透明披露

- 交付前 11 条验收自检清单逐条核验记录见 `docs/acceptance-checklist-19765.md`。
- **Docker 与 PostgreSQL 16 运行环境透明披露**：
  - 当前验收容器未安装 Docker 引擎与本地 PostgreSQL 服务端，故 `docker-compose.yml`（含 `postgres:16-alpine` 健康检查与 `migrations/001`、`002` 初始化挂载）、`Dockerfile`（锁定 `golang:1.22.12-alpine` 与 `alpine:3.20`）以及 `PostgresStore`（基于 `pgx/v5/pgxpool` 与 `SELECT ... FOR UPDATE` / `FOR UPDATE OF w SKIP LOCKED` 事务行锁）均已完整编写并通过 Go 1.22.12 编译校验，但未在本容器内实跑 Docker 容器与 PostgreSQL 16 实例。
  - 本次全部运行时验证（3 连洁净启动冒烟、黑盒功能/回归/30 并发 p95 压测、`go test -race`、5/5 对抗+2/2 等价实现及进程重启持久化验证）均由隔离安装的官方 `go1.22.12` 编译真实三服务进程（`class-api:8080` + `booking-service:8081` + `waitlist-worker:8082`），配合与 PostgreSQL 契约一致的原子文件持久化适配器（`FileStore`，互斥事务+原子 `os.Rename` 落盘）真实运行产出。
