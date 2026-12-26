# 爱快 3.7.14 切换补测

2026-12-26，本轮在隔离网络中重新执行了 12 项服务端测试，并复核了上轮 QEMU 固件验收的逐次回显。没有重启虚拟机。固件、网络拓扑和代号见同目录的 ikuai-3.7.14.md。

## B 停线和恢复期间的业务

从发出停用 B 请求（+148.228 秒）至发出启用 B 请求（+157.214 秒），A、C 原连接各有 90 次正确回显，回包间隔最大分别为 103.87、105.89 毫秒。仅取管理页确认离线至请求重拨的区间，A、C 各有 32、33 次回显。

从请求重拨 B 至 B 新连接第一次回显（+166.437 秒），A、C 分别有 92、73 次正确回显。A 最长间隔 105.83 毫秒。C 在这个阶段出现 2075.71 毫秒间隔，随后在原连接恢复。旧 B 会话清理所在的 +181 至 +183 秒区间内，A、C 各回显 20 次，最长间隔分别为 102.36、102.14 毫秒。按后一回包完成时间计入区间，左闭右开。

## 回包间隔复核

原包 9 条连接的 5828 次成功回显形成 5819 个相邻间隔。以 500 毫秒筛选长间隔，共 6 次，分布在 4 条连接上。4 次间隔超过 2 秒，其中只有 1 次请求的应用层往返耗时超过 2 秒。探测约每 100 毫秒发起一次，套接字超时 6 秒。停用 B 后原连接的读超时没有后续回包，单独列在原报告中。

| 连接 | 隧道 | 相对秒 | 间隔（毫秒） | 往返（毫秒） | 同隧道候选记录（秒 / peer / SPI） |
| --- | --- | --- | ---: | ---: | --- |
| C1 | T3 | 164.208–166.283 | 2075.71 | 1979.583 | 164s/P1/S6 |
| B2 | T4 | 175.037–177.039 | 2001.67 | 1906.726 | 175s/P3/S7 |
| B3 | T5 | 265.416–267.470 | 2053.32 | 1956.644 | 265s/P4/S16,267s/P3/S17 |
| B3 | T5 | 267.774–270.096 | 2321.37 | 2226.091 | 267s/P3/S17,269s/P2/S18,270s/P6/S19 |
| A2 | T6 | 279.292–281.110 | 1817.16 | 1725.06 | 279s/P5/S20,281s/P1/S21 |
| B3 | T5 | 279.306–281.107 | 1800.5 | 1711.014 | 279s/P5/S20 |

最长间隔出现在反向拨号的 B3，启用 A 后 B3 原连接出现了 2321.37 毫秒的回包间隔。另一次 A2 与 B3 的停顿几乎同时发生。6 个间隔覆盖的整秒内都记录了同一隧道的候选验证，账号数为 1。服务端日志精度为秒，同一秒可能出现多个候选。现有记录只能说明时间重叠，无法确定重挑战重试、TCP 重传或虚拟机调度各自造成的延迟。

## 服务端回归

普通模式与 Go 竞态检测模式各运行 12 项测试，每项 10 次，合计 240 次通过，无跳过，无数据竞争报告。覆盖旧 SA 在验证之前或之后删除、同路由多账号重拨、共享控制隧道的独立 PPP 会话、同 peer 更新、重复和交叉续期以及账号证明的有效范围。两种删除顺序由服务端测试构造。爱快固件侧仍缺可关联 SPI 的删除记录，未确认同一控制隧道内多个账号一起跨 peer 接管。

按 README 设置构建标签。普通模式使用 CGO_ENABLED=0，竞态模式使用 CGO_ENABLED=1 和 -race。按包编译测试二进制后，在仅启用 lo 的临时网络命名空间运行，参数为 -test.count=10、-test.shuffle=对应种子和 -test.timeout=120s。用 -test.run 精确选择下列同包测试。种子控制测试顺序，不能固定系统调度。

### internal/l2tp

普通模式种子为 1798322578066451265，竞态模式种子为 1798322661174290181。

- `TestCarrierProofCannotAuthorizeFutureCall`
- `TestConcurrentUsersSameRouterDisconnectRedialAndRekey`
- `TestIKuaiReplacementRejectsWrongAccountAndSurvivesEarlyDelete`
- `TestIKuaiTwoLinesProveReplacementBeforeOldSADelete`
- `TestOldESPDeleteAndExpiryPreserveCurrentSA`
- `TestSamePeerRekeyPreservesSharedCallsAndRejectsUnobservedSiblingSA`
- `TestSharedControlAuthenticatesIndependentPPPUsersAndRedials`

### internal/ikev1

普通模式种子为 1798322605951383778，竞态模式种子为 1798322714175708848。

- `TestCrossedIKERenewalsAllowIndependentControlSelection`
- `TestDeleteRequiresAuthenticatedInformational`
- `TestRenewedQuickModeExtendsOwnerDeadline`
- `TestRepeatedQuickModeAndControlSARenewal`

### internal/ppp

普通模式种子为 1798322606478574410，竞态模式种子为 1798322715872632696。

- `TestCarrierProofRequiresFreshChallengeAndOriginalAccount`
