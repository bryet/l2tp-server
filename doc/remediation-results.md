# 风险修复实施记录

日期：2026-12-13。对应 [remediation-plan.md](remediation-plan.md)，保持 `IKEv1/PSK → NAT-T ESP → L2TP → PPP/MS-CHAPv2 → 每会话 gVisor → sing-box`，未引入服务端系统 TUN 或主机 NAT。

## 修复范围

| 风险 | 落地内容 |
| --- | --- |
| R1 | 入站共享资源预算接入会话栈及 TCP/UDP 路由入口；超限拒绝、连接 Close/onClose 与会话 teardown 幂等释放；UDP NAT 同时设置 sing-tun MaxSize 与会话计数。 |
| R2 | CallUp 不分配地址，MS-CHAPv2 成功后由 AssignIP 分配并登记 byIP；未认证 setup 为 30s，未分配地址的 drain 立即删除；已分配地址保留 31s 隔离。 |
| R3 | AES-GCM/ChaCha ESP 显式 IV 使用单调 64-bit 计数器，溢出返回 rekey 错误；不再逐包读取 CSPRNG。 |
| R4 | PPP 生命周期回调在会话锁外按序派发；设备工厂、设备关闭离开收包同步路径；deviceGen 拒绝过期建栈结果。 |
| R5 | Main/Aggressive 明文错误 Notify 仅记录并丢弃，不能终止未认证握手。 |
| R6 | 空 users 在配置校验和 PostStart 都明确报错，HealthError 记录启动失败。 |
| R7 | 未知用户也验证 dummy 口令；按认证 IKE 身份及用户名设置有界 LRU 失败限速（1 分钟窗口、5 次失败）；已限流请求不再执行 MS-CHAPv2 密码运算。 |
| R8 | Informational ID 保留最近 4096 项，DPD 使用独立单调序列防重放，3072 项时请求 IKE renewal；Delete 另保留不可淘汰的有界 ID 防止旧删除重新生效；生命周期按最近事件调度并校验 timer 代次；Quick Mode 更新续期控制 SA 所属根会话的 ESP deadline。 |
| R9 | 授权记录绑定具体 serverCall 对象及账号，新增已认证 Call 使历史授权失效；授权 revision 缓存避免每包扫描所有账号；每 Peer 最多 16 个 SA，淘汰最旧非当前 SA 并同步清理 SPI 索引。 |
| R10 | MODP-2048/3072 使用 256/320-bit 私钥指数；PacketConn 使用 8192 项 LRU，不再全表清空，未变化地址走共享锁快速路径；启动与重载均限制配置为 4 MiB，并检查权限、提示 0600。 |
| R11 | SendCallPPP 在封装后释放 Tunnel.mu 再发包；ESP 入站保留前置与最终原子防重放检查，删除中间冗余锁；Server 高频索引读取改用 RWMutex。 |
| R12 | UDP socket 尝试 4 MiB 读写缓冲；未变化 NAT 地址不复制；Call 地址用 netip.Addr；carrier 当前项快速检查；UDP 封装 scratch 池化、CBC slices.Grow；核实 gVisor 内部复制后删除外层重复复制；DNS 使用会话 context、关闭清理 ICMP outbound 缓存。 |

### 有意保留的边界

- 不引入按 SPI 分片的 ESP worker：先移走实际阻塞的建栈/毁栈，继续保留单 SA 收包顺序。并行 worker 属于原计划“按需评估”项，需独立负载数据再决定。
- MemoryBytes 是估算准入预算，不是 RSS 硬限制；硬内存限制仍应使用 cgroup。
- 有界 LRU 不能保证永久保护一个不再收发的 Peer；持续活跃且执行回复 lookup 的 Peer 在洪泛测试中保持绑定。
- 防重放 ring 不可直接用于 Delete：独立 Delete 表达到容量后拒绝新 Delete，不影响正常 DPD；使用新的 IKE SA 恢复 Delete 容量。
- 已认证的异步设备工厂最终返回后会被代次校验接管或关闭；工厂 API 本身没有取消参数，不能强行中断永不返回的第三方工厂。

## 回归覆盖

新增：

- `l2tp/limits_test.go`、`l2tp/flows_test.go`：各类配额、并发释放、路由入口拒绝、UDP NAT、会话关闭、NewStack/Start 失败回退、DNS context 取消。
- `internal/cryptoutil/espcrypt_test.go`：GCM/ChaCha 10000 个递增 IV、溢出、短 DH 指数及非法公钥。
- `internal/ppp/remediation_test.go`：认证成功/失败/未知账号/限流/池耗尽与 AssignIP、锁外可重入回调。
- `internal/l2tp/remediation_test.go`：大量未认证 Call 不占池、即时回收、慢工厂期间其他 ESP Call 收发、断开与工厂并发、发包不持 Tunnel 锁、失败限速、SA 上限与跨 Call 授权。
- `internal/ikev1/remediation_test.go`：四个 Phase 1 等待状态注入伪造 Notify 后完成合法握手、5500 次 DPD、Delete replay、精确事件 timer、续期后 Quick Mode deadline。
- 原 `dataplane/pktconn_test.go`、`cmd/l2tp/main_test.go`：活跃 Peer 在 10000 源洪泛后保持绑定，配置大小和权限检查。

原先依赖“未认证立即分配 IP”或“同步建栈/毁栈”的测试已调整为认证后分配和等待异步结果；并发 rekey 测试等待两端 SA 安装后才断言单包无丢失。

## 验证与性能

使用计划中的全部 build tags、`GOWORK=off`、`-mod=readonly` 和 `-ldflags '-checklinkname=0'`：

- `go vet ./...`、CLI build、全量普通测试、全量 `-race` 测试。
- 按 `doc/testing.md` 编译后进入隔离网络命名空间，完整拨号 `TestL2TPFullPipeline`（alice/bob）和真实 ICMP `TestSessionStackICMPRealPingPort`。
- 普通/竞态门禁排除计划列出的三个真实网络/TUN 测试；完整拨号与 ICMP 另行隔离验证。

本机 linux/arm64 单次基准对比（仅趋势，非统计显著性结论）：

| 基准 | 修复前 ns/op | 修复后 ns/op | allocs/op 前 → 后 |
| --- | ---: | ---: | ---: |
| DHGenerate/MODP-2048 | 13165911 | 1723246 | 32 → 29 |
| DHComputeSecret/MODP-2048 | 13171392 | 1716034 | 25 → 25 |
| FullHandshakePSK | 53019795 | 7011259 | 767 → 761 |
| ESPEncapsulate/AES128-GCM/64B | 705.0 | 293.0 | 1 → 1 |
| ESPEncapsulate/AES128-GCM/1400B | 1416 | 1022 | 1 → 1 |
| ESPEncapsulate/AES256-GCM/64B | 742.7 | 312.1 | 1 → 1 |
| ESPEncapsulate/AES256-GCM/1400B | 1555 | 1154 | 1 → 1 |
| ESPEncapsulate/AES256-CBC-SHA256/1400B | 3838 | 3789 | 3 → 3 |

完整基准命令的 dataplane UDP receive 基准在修改前后均失败：`BenchmarkUDPRecvSingle` 报 `i/o timeout`，`BenchmarkUDPRecvBatch` 报 `ReadBatch returned 1 of 8` / `9 of 16` / `57 of 64` / `185 of 256`。这些接收基准未作为修复通过证据；独立密码学、ESP、IKE 基准及普通 dataplane 单测通过。未为了让门禁变绿改写这些已有基准。

CLI 验证产物：`/tmp/l2tp-check`。初次修复验证时目录尚无 `.git` 元数据；后续已补齐 git 仓库，修复代码、回归测试与本记录一并纳入提交。
