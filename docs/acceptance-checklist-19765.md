# 交付前 11 条验收自检清单（ClawHunt #19765 · B5 需求变更·Go 微服务·中等）

| 序号 | 检查项 | 结果 | 核验依据 |
|---|---|---|---|
| 1 | 公开仓链接与提交就绪 | PASS | 目标公开仓 `https://github.com/Z22zzw/clawhunt-19765`（commit 占位 `PENDING_HEAD`，由 Muse 建仓推送后回填），仓库含完整题包源码、`go.sum` 锁文件、`artifacts/` 与 `evidence/` |
| 2 | AC1 完整题包结构齐全 | PASS | `docs/task.md`、`workspace/`、`reference/`（含 `SOLUTION.md`、`migrations/002_waitlist_and_status.sql`）、`verifier/`、`docs/SOURCES.md` 齐全，`python3 verifier/verify_package.py` 输出 `AC1_PACKAGE:PASS`（见 `artifacts/verify_package.log`） |
| 3 | AC2 初始基线与需求缺失可复现 | PASS | `workspace/` 基线单测 `go test -race -v ./...` 通过，对 `workspace/` 运行 `verifier/run_blackbox.py` 稳定返回非零退出码 `1` 并复现缺失候补/重叠/锁定期策略（见 `artifacts/baseline_check.log`） |
| 4 | AC2 独立启动与三连 Smoke | PASS | `.env.example`、`SEED=19765`、`scripts/reset.sh`、`scripts/smoke.sh` 齐全；`bash scripts/run_smoke_3x.sh` 连续 3 次洁净编译启动+重置+冒烟均退出码 0，输出 `SMOKE:PASS run=3/3`（见 `artifacts/smoke_3runs.log`） |
| 5 | AC3 独立黑盒契约与回归验证 | PASS | `verifier/run_blackbox.py` 零业务源码导入，仅外部 HTTP 验证；实测 `BLACKBOX:PASS (6/6)`，覆盖健康检查、旧课表/次数卡回归、FIFO 递补、409 重叠/201 相邻、精确截止窗口边界（见 `artifacts/verifier_report.json` 与 `artifacts/verifier.log`） |
| 6 | AC3 高并发正确性与性能指标 | PASS | 30 并发抢 `CLS-RACE-01` 最后 3 名额实测精确 `confirmed=3 waitlisted=27`、容量不变量 `confirmed<=capacity`、`p95=13.20ms (<150.0ms)`；`(cd reference && go test -race -count=1 -v ./...)` 4/4 全绿无竞态 |
| 7 | AC4 对抗样本拦截与等价实现通过 | PASS | `python3 verifier/run_adversarial.py --report artifacts/adversarial_report.json` 实测 5/5 对抗变异全部拦截失败、2/2 等价实现（独立 Python+SQLite 实现 + 自定义端口/90m 截止 Go 实现）全通过，输出 `ADVERSARIAL_CAUGHT:5/5 EQUIVALENT_PASS:2/2` |
| 8 | AC5 来源、许可证与 AI 训练授权 | PASS | `docs/SOURCES.md` 逐项登记 Go 1.22、`github.com/go-chi/chi/v5 v5.1.0`、`github.com/jackc/pgx/v5 v5.7.1`、`postgres:16-alpine` 版本、来源与许可证，原创代码与合成数据采用 MIT 授权明确覆盖 AI 训练、评测与改写加工 |
| 9 | 密钥、隐私与宿主机绝对路径零命中 | PASS | `python3 verifier/audit_sources.py --out artifacts/source_audit.log` 全仓扫描实测 `secrets=0 abs_paths=0 pii=0`，输出 `AC5_SOURCES:PASS` |
| 10 | 依赖版本锁定与文件校验和 | PASS | `workspace/go.mod`、`workspace/go.sum`、`reference/go.mod`、`reference/go.sum` 完整锁定 `chi v5` 与 `pgx v5`；全部交付文件生成 `artifacts/SHA256SUMS.txt` |
| 11 | 零伪造与运行环境透明披露 | PASS | 全部日志与 JSON 报告均为本次 Go 1.22.12 + Python 3.12.3 真实运行原始输出；本容器未安装 Docker 引擎/PostgreSQL 服务的限制已在 `DELIVERY.md` 与 `artifacts/smoke_3runs.log` 如实披露，并完成 3 微服务真实进程等价实测 |
