# l2tp-server 会话交接

2026-12-26，触发原因为**用户手动交接**。交接开始时实测 49 次模型调用，最近一次请求共 148,483 tokens。仓库为 `/root/repos/l2tp-server`，交接前本地 `main` 位于 `84057ed`，领先 `origin/main` 9 个提交。用户指定在新会话执行爱快虚拟机测试，本会话止于可行性核对。

## 当前总目标与验收标准

在一次性隔离网络中用 QEMU TCG 启动爱快官方 x86 固件，验证同一 WAN 出口多账号并拨、单线断开重拨、SA 更新与跨 peer 重挑战、其他线路持续可用，以固件版本、双端时序、脱敏日志和逐线业务记录为依据，逐项标明通过、失败、未触发或证据不足。

## 已完成改动清单

- `42c5eee` 补齐发布文件、许可证和运行说明。`6277db4` 修正协议边界、设备回收、账号与网络配置校验及策略竞态回归。已验收源码树为 `a1cb5b0fd40e93cfbdabd69a7c9fa42f726cfdcb`。此前的完整验收记录可用 `git show 84057ed:HANDOFF.md` 查看。
- 本轮由两名子代理分别核对日志和回归测试覆盖范围。修订 `doc/usage/l2tp.md` 的爱快验收步骤，区分同一 peer 更新、新 peer 接管与普通重拨，说明三种计时及业务连续性的取证方法。更新 `HANDOFF.md`。未改 Go 服务代码、工作流或原校验包。
- Git 忽略的 `bin/accept-a1cb5b0f/` 含七架构校验包和 SHA256SUMS.txt。宿主机使用 `l2tp-server-linux-arm64.tar.gz`，版本为 `v0.0.0-check.a1cb5b0f`。包内说明仍为旧版，验收以当前仓库文档为准。
- 本地 `bin/ikuai-a1cb5b0f/` 和同名 ZIP 内有现场记录表 `README.md`、脱敏工具 `timeline.py`、Linux 对照结果 `linux.log`、`linux.events` 及临时测试源码 `acceptance_test.go.txt`。均在忽略目录，未提交。临时验证目录为 `/tmp/l2tp-lines.oi5MQffr/`，随时可能清理。

## 已运行验证与真实结果

- 上轮在 Linux ARM64、Go 1.27.5 上对 `6277db4` 完成干净归档验证。普通测试 16/16 包、443 项通过，竞态测试 16/16 包、439 项通过、4 项按条件跳过。三个真实网络及 TUN 用例隔离通过。七架构均完成构建和包检查。此次复核历史日志，未重跑整个套件。
- 本轮新增临时 `TestLocalMultiLinePackage`，在 `unshare --net` 内运行 ARM64 校验包和三个同回环 IP 的 Linux TUN 客户端，32.85 秒通过。B 停止约 1.2 秒时 A、C 各完成 24 次 TCP 回显，原连接各完成 656 次。B 重拨获得新租约，完成 580 次回显。三条线路先更新原 peer 的 SA，后续均匹配到新 peer 的验证成功记录，各为 `accounts=1`。旧 B 清理时其余线路仍可用。
- `python3 bin/ikuai-a1cb5b0f/timeline.py` 从上述服务端日志提取 57 条事件，核对了 3 组接管及会话清理顺序。无匹配、用户名转义和零账号等样本检查通过。七架构文档复制检查均通过，每份核对 8 个非二进制文件、13 个链接和示例 JSON。
- 交接时 `git diff --check`、`python3 -m zipfile -t bin/ikuai-a1cb5b0f.zip`、`(cd bin/accept-a1cb5b0f && sha256sum -c SHA256SUMS.txt)` 均通过，7 个包皆为 OK。
- 环境为 Ubuntu 26.04.1 ARM64，2 核、约 11 GiB 内存，仓库所在磁盘约 42 GiB 可用。沙箱中未见 `/dev/kvm`，没有 QEMU 或爱快镜像。`apt-get -s --no-install-recommends install qemu-system-x86` 仅模拟依赖解析，显示新增 22 个包。尚未下载或安装 QEMU、固件，未创建虚拟机，未验证 TAP、镜像启动、管理界面、爱快拨号或实际公网 NAT。

## 未完成事项与下一步第一条指令

1. 在仓库根目录执行 `git status --short --branch && git log -3 --oneline && uname -m && apt-cache policy qemu-system-x86 seabios && cat doc/usage/l2tp.md`。按 AGENTS.md 首批并行检查当前线程用量。查看 `doc/testing.md`、`doc/security.md`，若本地工具包仍在，读取 `bin/ikuai-a1cb5b0f/README.md`。核对 `internal/ikev1/ikuai.go`、`internal/ikev1/ikuai_test.go` 里的 3.7.14 样本范围。
2. 确认能获取并校验官方 ISO 或 IMG，优先 3.7.14，官方历史下载是否仍提供该版尚未确认。若使用其他可取得的官方版本，记录实际版本和来源。优先在临时目录准备 ARM64 主机版 QEMU、SeaBIOS 及依赖，用 `qemu-system-x86_64 -accel tcg`、独立虚拟磁盘、两块虚拟网卡和隔离的 WAN/LAN 验证启动、控制台和管理界面。64 位方案可从 4 GiB 内存开始。不要把服务端的 amd64 校验包当作爱快镜像。
3. 让爱快经虚拟 WAN 拨入隔离网内的 ARM64 服务端，LAN 侧分别绑定 A、B、C 的持续测试流。按运行说明做顺序与同时拨号、只断 B 并重拨、Quick Mode 与 IKE 续期、新 peer 接管和旧 SA 删除前后两种时序，观察其他线路是否重置。保存脱敏后的每项结果和缺口。无需重复已通过的 Linux 三线对照。可按需让子代理并行核对虚拟机配置、网络拓扑及日志判读。

## 关键约束与已排雷结论

- 沙箱内曾报 `unshare: unshare failed: Operation not permitted`。此前获准在沙箱外创建一次性网络命名空间并使用真实 TUN。新会话按当时权限处理下载及隔离操作。不得在宿主网络直接启用完整拨号，不改宿主路由、防火墙或物理磁盘，不向公网开放管理界面。只在虚拟磁盘内安装固件。
- ARM64 上模拟 x86 走 TCG 软件模拟。资源及依赖检查只说明方案值得尝试。虚拟固件的功能结果与实体机网卡、吞吐和时序分开记录。3.7.14 仅有第一阶段真实提案样本，原测试的 Quick Mode 使用合成数据。目标固件是否响应 PPP 网络阶段重挑战仍待验证。
- `internal/l2tp/carrier.go` 中候选验证期限 20 秒，失去全部可用承载后最多等待 25 秒。`internal/l2tp/server_call.go` 中已分配地址的旧会话可延迟 31 秒清理。跨 peer 验证要关联原 `PPP up`、新 peer 的 `accounts > 0` 以及同一组 tunnel、cookie、SPI 的 validating 与 verified，并核对原连接和回包。并拨也会触发候选探测。只有 SPI 变化、单独探测或账号数为零均不足以确认接管。保留账号所有权验证。
- 仅使用独立测试凭据，禁止提交原始日志、配置、密码或 PSK。未推送、未触发 Actions、未创建 Release。远程发布需用户明确授权和版本号，本地校验版本不能用作正式发布标签。
