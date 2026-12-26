# l2tp-server 会话交接

2026-12-26，触发原因为**用户手动交接**。交接开始时实测 68 次模型调用，最近一次请求共 155,139 tokens。仓库为 `/root/repos/l2tp-server`，交接前本地 `main` 位于 `75c96ba`，领先 `origin/main` 8 个提交，工作区与暂存区均干净。

已完成本地验收。代码提交为 `6277db4`，验收树为 `a1cb5b0fd40e93cfbdabd69a7c9fa42f726cfdcb`。本记录单独提交，发布包不含 `HANDOFF.md`。

## 当前总目标与验收标准

发布文件、运行说明及协议回归修复须在干净归档中通过普通、竞态、隔离网络测试和七架构打包校验，爱快固件兼容性另需目标设备验证。

## 已完成改动清单

- `42c5eee` 已补齐许可证、第三方声明、发布工作流、运行与测试文档，并恢复策略重载和拨号竞态测试。
- `6277db4` 已复核并提交上次保留的 22 个 Go 文件和本轮另改的 4 个测试文件，共 26 个。用 `git show --stat 6277db4` 查看完整文件清单。
- `internal/ikev1/` 明确 `PSKFor` 的分组查找规则，拒绝零 SPI，限制身份和载荷、属性、提案及变换数量，修正未设置数据到期时间时的调度。新增 `lifecycle_test.go` 和 `proposal_chain_test.go` 中的边界用例。
- `internal/l2tp/` 处理按会话创建设备时的空 TUN，关闭引擎持有的设备，保护原有 SPI 映射，限制每条控制消息的 AVP 数量。回归用例在 `concurrent_engine_test.go`、`message_test.go` 和 `remediation_test.go`。
- `internal/ppp/` 和 `l2tp/` 统一用户名 1 到 256 字节的限制，拒绝格式错误的认证响应，限制控制选项数量。JSON 入站和 `NewServer` 共用 `User.validate` 和 `parseServerNetwork`，在绑定前检查账号、地址池、IPv4 和端口。只有直接调用 `NewServer` 才能省略公网地址并沿用具体的监听地址。
- `internal/runtime/policy_shutdown_test.go` 和 `policy_update_test.go` 补充策略提交与中止并发、启动配置变更拒绝及配置未变的回归测试。
- `75c96ba` 仅更新了 `HANDOFF.md`。整理提交时确认没有遗留修改，保留原有提交历史。本次手动交接只更新该文件。

## 已运行验证与真实结果

- 在 Linux ARM64、Go 1.27.5 上使用 README 完整的 `tags` 和 `skip`，设置 `GOWORK=off`、`-mod=readonly`、`-buildvcs=false`。干净暂存树与 `git archive 6277db4` 导出的源码经 `diff -qr` 比对一致。`git diff --check`、`gofmt -l`、`go mod verify` 和 `go vet -race -tags "$tags" ./...` 均通过。
- `CGO_ENABLED=0 go test -trimpath -json -count=1 -tags "$tags" -ldflags '-checklinkname=0' -skip "$skip" ./...` 通过 16/16 包、443 个顶层用例。对应的 `go test -race` 通过 16/16 包、439 个顶层用例，按已有条件跳过 4 个分配计数用例。两轮均执行了 18 个 TestPolicy 开头的用例。
- 使用 `doc/testing.md` 所述的一次性 Linux 网络命名空间，以 `-race -p=1` 单独运行 `TestCloseUnblocksARealTUNRead`、`TestL2TPFullPipeline` 和 `TestSessionStackICMPRealPingPort`，三项全通过。另对多账号重拨与 SA 更新、设备关闭、配置边界和策略并发等 9 个用例执行 `-race -count=10`，全部通过。
- 直接执行 `.github/workflows/release-build.yml` 中的构建和生成校验和命令，amd64、arm64、386、s390x、armv7、armv6、armv5 全部通过。逐包解压核对 9 个文件、文件内容、相对链接和锚点、ELF 架构、Go 构建参数和版本，`sha256sum -c SHA256SUMS.txt` 全部通过。仅 ARM64 在本机实际执行了 `version` 和 `-h`。
- 本地验证包版本为 `v0.0.0-check.a1cb5b0f`，保存在已忽略的 `bin/accept-a1cb5b0f/`，没有提交。验证日志暂存 `/tmp/l2tp-accept.Z9znuoMn/`，含 `summary.txt`、`integration.log`、`repeat.log`、`matrix.log` 和 `verified.json`。临时文件跨会话可能清理。
- 手动交接时再次执行 `git diff --check origin/main HEAD` 和 `(cd bin/accept-a1cb5b0f && sha256sum -c SHA256SUMS.txt)`，均通过，7 个压缩包全部为 `OK`。交接没有改代码，未重复运行完整测试。

## 未完成事项与下一步第一条指令

1. 执行 `git status --short --branch && git log -3 --oneline`。若本地包仍在，可用 `(cd bin/accept-a1cb5b0f && sha256sum -c SHA256SUMS.txt)` 复核。已完成的代码和打包无需重复修改。
2. 有目标爱快路由器和固件环境后，按 `doc/usage/l2tp.md` 验收同一公网 IP 多账号并拨、单线断开重拨、SA 切换及其他线路持续可用，记录型号、固件、时序和脱敏日志。
3. 本次未推送、触发 Actions 或创建 Release。获得用户明确授权和发布版本后，再进行相应远程操作。

## 关键约束与已排雷结论

- 不在宿主网络中直接启用完整拨号。沙箱内 `unshare: unshare failed: Operation not permitted`，授权后可创建隔离网络并使用真实 TUN。普通与竞态测试也在该隔离网络中完成。
- 本机默认 Go 模块缓存缺少部分依赖，且未预装 GCC。验收用独立可写的 Go 缓存，按项目依赖下载并校验模块，临时解压 Ubuntu GCC 15 和开发头文件，未安装系统软件。本次临时工具链、Go 缓存和源码副本已清理，重跑竞态测试需重新准备 C 编译器及依赖，并启用 CGO。
- 本地模拟和真实 Linux 客户端均已通过，目标爱快设备、其他架构实机和远程发布尚未验证。不得把本地校验版本当作正式发布标签。
