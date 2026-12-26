# l2tp-server 会话交接

2026-12-26，已按上一轮交接完成同一控制隧道下两个已认证账号的跨 peer 切换补测。接手时 main 位于 33044f3，工作区干净。原固件交接可用 `git show 33044f3:HANDOFF.md` 查看。本轮新增服务端隔离测试，没有再次启动爱快虚拟机。

## 当前总目标与验收标准

在同一 WAN 多账号拨号、单线重拨、SA 更新与跨 peer 切换中验证原会话归属和逐线收发，共享控制隧道须在全部已认证账号通过重挑战后才能交给新 peer，固件结论须有客户端与服务端可关联的实测证据。

## 已完成改动清单

- [双账号共享隧道补测](doc/l2tp-shared-carrier.md) 记录三种删除时序、两种验证顺序、重试、超时和原 TCP 连接回显。`doc/testing.md` 增加报告入口。更新 `HANDOFF.md`。仓库内 Go 源码、既有固件报告、校验包及发布流程未改动。
- 在 `git archive 33044f3` 的临时副本给 `internal/l2tp` 加入 `shared_carrier_acceptance_test.go` 和 `shared_carrier_tcp_test.go`。复用 `carrier_test.go`、`shared_call_test.go` 的测试设施，走 `serverPeer.handleESP`、`serverControl.receiveCandidate`、`commitCandidate` 和 `serverPeer.DeleteESP`。账号、密码和测试密钥仅供隔离环境使用。
- 忽略目录中的 `bin/l2tp-shared-carrier.zip` 含测试源码、复测脚本、8 份最终输出、统计、报告和清单。原固件报告见 [多拨验收](doc/ikuai-3.7.14.md) 和 [切换补测](doc/ikuai-3.7.14-repeat.md)，原证据包 `bin/ikuai-3.7.14-qemu.zip`、`bin/ikuai-3.7.14-repeat.zip` 保留不变。

## 已运行验证与真实结果

- 两个原始 ZIP 均通过完整性和清单复核，分别核对 7、10 份文件。原包九条 TCP 连接的 5828 次回显、最长间隔 2321.37 毫秒及加速构建的 1004 次回显均属前次 QEMU 记录。
- 按 README 标签在临时副本编译 `go test -c` 和 `go test -race -c`，以 `unshare --net` 仅启用 lo。最终 `TestSharedCarrierHandover`、`TestSharedCarrierRetry`、`TestSharedCarrierTimeout` 和 `TestSharedCarrierTCP` 普通、竞态各 323/323 个子测试通过。60 条 TCP 原连接共回显 1260 次，无重连，无竞态报告。普通和竞态模式的 `go vet` 均在 `./internal/l2tp` 通过，未重跑整个仓库测试。
- A、B 只有一方验证成功时，候选未接管。两方均成功时保留两条 PPP 会话、各自地址和设备。另一方始终不回应时约 20 秒清除候选，旧 SA 可用时两条线继续收发，无可用 SA 时从失去旧 SA 起约 25 秒释放隧道和会话。
- 初版 TCP 测试遇到 `wrong UDP endpoint or outbound SA`、`expected matching CHAP success` 和 `panic: test timed out after 2m0s`。按实际 SPI 解封后复现同端点 B 的重复 CHAP 挑战与旧 SA 业务交错。修正临时收包器并调整整组超时后复测通过，未修改服务端计时或账号校验。新 ZIP 及内部 21 项 SHA-256 已核对。

## 未完成事项与下一步第一条指令

1. 若有新的爱快侧日志，先执行 `git status --short --branch && cat doc/usage/l2tp.md`，再按同一组隧道、peer、双向 SPI 代号和已对齐的时钟，将客户端删除事件与服务端候选、验证、原连接逐次回包进行比对。先确认两端的 SPI 方向对应。原证据包无法单独判定客户端删除时序。
2. 有新证据时分别核验旧 SA 在新 peer 验证前、验证后删除，并确认原隧道当时是否还有其他可用 SA。既有爱快 3.7.14 的 9 次拨号均为独立隧道，固件侧同隧道双账号、严格同时协商、默认寿命续期和公网 NAT 未证实。没有新的证据时无需重复本轮测试。
3. 如需复核本轮数据，在仓库根目录执行 `python3 -m zipfile -t bin/l2tp-shared-carrier.zip`。解压到临时目录后按包内 `README.md` 校验、重新统计或复测。测试脚本以 33044f3 为基准，不依赖上一轮临时目录。

## 关键约束与已排雷结论

- 仅用独立测试账号和隔离网络。禁止在宿主网络直接拨号，禁止改动宿主路由、防火墙或物理磁盘，不向公网开放管理界面。不得提交原始凭据、配置、报文、未脱敏日志、固件或测试二进制。未推送、未触发 Actions、未创建 Release。
- 新测试预置 IKE peer、ESP SA 和控制隧道，直接调用 `DeleteESP`，不能算作爱快固件的删除顺序或共同接管实测。原固件包 `router.tsv` 的 133 条事件没有客户端 SPI 删除记录，`server.tsv` 中 8 条活动 SA 删除事件也未标注 SPI。`accounts=0` 不算已认证接管。保留逐账号所有权校验。
