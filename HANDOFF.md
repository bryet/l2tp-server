# 项目风险审查与修复交接

## 当前总目标与验收标准

用户要求阅读 AGENTS.md 后继续项目风险审查并修复。本轮因达到 80 次调用预警线自动交接。目标是验证最后的多层出站变更修复在完整运行环境中生效，不破坏正常连接、拨号及停机，并对多轮重载后的资源释放做一次有界的回归检查。以普通、竞态、隔离集成测试通过且没有可复现的资源持续增长为通过条件。

## 已完成改动清单

- internal/runtime/runtime.go 的 decodeOptions、start、Stop 统一整份配置解析，串行启停并拒绝二次启动。internal/runtime/box.go 和 policy_runtime.go 共用策略资源管理，隔离服务注册表，启动失败或关闭时释放已构造资源，统一检查路由出站。
- internal/runtime/policy_update.go、policy_router.go 将当前版本及配置同步读写，拒绝过期提交并清理候选。policy_runtime.go 隔离 URLTest 测速历史和订阅。最新一步把 includeDependentOutbounds 提前到默认出站已解析、探测尚未启动的阶段，按新旧出站依赖关系传播受影响的标签，再由 copyProbeHistory 只复制未受影响的记录。
- internal/runtime/config_test.go、policy_construction_test.go、policy_lifecycle_test.go、policy_shutdown_test.go、policy_update_test.go 增加回归测试并适配发布逻辑。doc/usage/l2tp.md 补充配置错误处理说明。
- 开始时 main 为 78ac83a，工作区已有大量变动，无暂存。本次首次交接只提交本线程修改及 HANDOFF.md。混合文件按改动块区分，保留先前未提交的策略回收实现、相关测试以及文档首段。发布函数移动后，原先未提交的 owner 赋值和清理变更部分会体现在 policy_update.go。不要将这些遗留差异当成新任务待提交文件。最终以 git status 和最近提交为准。

## 已运行验证与真实结果

- 最后一步前，按 README 标签及跳过规则执行 go vet ./...、go test ./...、go test -race ./...，16 个包均通过。定向竞态回归 20 轮通过。按 doc/testing.md 隔离部署的 TestL2TPFullPipeline、TestSessionStackICMPRealPingPort、TestCloseUnblocksARealTUNRead 普通和竞态模式都通过。
- Linux ARM64、AMD64 静态编译成功。ARM64 在临时网络命名空间做进程测试，错误配置启动和 SIGHUP 拒绝，3 次有效重载成功，SIGTERM 退出码为 0，两个监听端口均可重新绑定。此前临时文件已清理。
- 最新追加的 TestPolicyProbeHistoryFollowsDetours 在修复前失败，报错为 changed path "outer" must invalidate both connections and probe history 及 middle 同样报错。修复后 TestPolicy 系列通过，测速、选择性重载、并发和过期提交定向竞态测试连续 10 轮通过。go vet 的 internal/runtime 包、跳过特权集成项后 internal/runtime、cmd/l2tp、internal/manager 的 -race 测试和 git diff --check 通过。
- 最后一次多层出站代码调整后尚未重跑完整 16 包及隔离拨号。以上验证针对带有先前未提交改动的实际工作区。Go 环境提示 GOPATH 与 GOROOT 相同，不影响上述结果。未复测爱快硬件或固件。

## 未完成事项与下一步第一条指令

1. 按 AGENTS.md 检查用量并核对工作区及最近提交后，执行以下命令验证最终工作树。不要重复编写已通过的修复。

```bash
set -eu
export GOWORK=off
tags='with_quic,with_grpc,with_utls,with_acme,with_gvisor,with_tailscale,with_openconnect,with_openvpn,badlinkname,tfogo_checklinkname0'
skip='^(TestL2TPFullPipeline|TestSessionStackICMPRealPingPort|TestCloseUnblocksARealTUNRead)$'
go vet -mod=readonly -tags "$tags" ./...
go test -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -count=1 -skip "$skip" ./...
go test -mod=readonly -race -tags "$tags" -ldflags '-checklinkname=0' -count=1 -skip "$skip" ./...
```

2. 按 doc/testing.md 用 unshare --net 重跑完整拨号及 ICMP，另将 dataplane 编成测试程序，在同一隔离环境执行真实 TUN 关闭测试。不要在宿主网络直接运行。用临时测试或单独的新测试文件，在本地 hosts DNS 配置下对成功提交、候选放弃、错误配置交替多轮执行，确认旧策略排空后代数稳定、停止后文件描述符与协程可回收。区分运行时预热与持续增长。
3. 有可复现异常则定位并修复、补回归测试。通过后报告本轮实际结果并完成，不无限延长审查。若由调度器启动，按 AGENTS.md 后台规则回复，不自行提交或重启调度。

## 关键约束与已排雷结论

- 每次操作遵从当前根目录 AGENTS.md。用户本次指令是继续项目风险审查，未要求复现旧交接中的爱快 QEMU 专项。先前记录为官方镜像下载受阻，历史归档不能当作本次实测。不改物理网络、宿主路由、外部服务，不推送或切换分支。
- 保留既有 AGENTS.md、scripts/、README、依赖、UDP、内存设备、流量处理、配置文件读取、策略回收及文档等未提交改动。不要覆盖用户文件、打印凭据或提交无关差异。工作树混合改动与暂存部分的边界见上文。后台调度器拒绝提交本轮开始前已改动的路径，新增测试宜单独建文件。
- 配置解析保留注释。测速历史和连接失效必须引用一致的多层依赖结果。测试只使用本地样例，不访问实际代理或上游。若临时空间不足，将 GOTMPDIR 设为磁盘上的独立临时目录。
