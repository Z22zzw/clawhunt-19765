# ClawHunt #19765 — 健身房团课预约与候补自动递补服务（Go 微服务需求变更题包）

## 目录结构
- `docs/task.md`：任务需求说明、前置数据、禁止行为与回归边界
- `docs/SOURCES.md`：原创声明、脱敏数据说明、开源依赖版本与许可证（覆盖 AI 训练/评测/改写）
- `docs/acceptance-checklist-19765.md`：交付前 11 条验收自检清单
- `workspace/`：需求变更前初始基线工程（Go 1.22 + chi v5 + pgx v5 + `go.sum`）
- `reference/`：需求变更后完整参考实现（含 `migrations/002_waitlist_and_status.sql` 与 `SOLUTION.md`）
- `verifier/`：独立黑盒验证器（`verify_package.py`、`run_blackbox.py`、`run_adversarial.py`、`audit_sources.py`）
- `scripts/`：`reset.sh`、`smoke.sh`、`run_smoke_3x.sh`
- `artifacts/` & `evidence/`：真实运行原始日志、JSON 报告与 `SHA256SUMS.txt`

## 四步复核指南（干净目录可复现）

### 第 1 步：启动服务
- **Docker Compose 环境**（推荐，含 `postgres:16-alpine`）：
  ```bash
  cp .env.example .env
  docker compose up --build --wait
  ```
- **无 Docker 本地等价启动**（Go 1.22 + 文件持久化）：
  ```bash
  bash scripts/run_smoke_3x.sh
  ```

### 第 2 步：重置初始态并冒烟
```bash
bash scripts/reset.sh
bash scripts/smoke.sh
```

### 第 3 步：执行全部验证器
```bash
python3 verifier/verify_package.py
python3 verifier/run_blackbox.py --base-url http://127.0.0.1:8080 --report artifacts/verifier_report.json
(cd reference && go test -race ./...)
curl -i http://127.0.0.1:8080/healthz
python3 verifier/run_adversarial.py --report artifacts/adversarial_report.json
python3 verifier/audit_sources.py --out artifacts/source_audit.log
```

### 第 4 步：查阅验收报告
- `artifacts/baseline_check.log`：初始 `workspace/` 基线单测与需求缺失复现日志
- `artifacts/smoke_3runs.log`：连续 3 次洁净启动 + reset + smoke 日志
- `artifacts/verifier_report.json` + `artifacts/verifier.log`：黑盒功能/回归/30并发性能报告
- `artifacts/adversarial_report.json`：5 组对抗样本拦截与 2 组等价实现通过明细
- `artifacts/source_audit.log` + `artifacts/SHA256SUMS.txt`：来源合规零泄露审计与文件校验和
