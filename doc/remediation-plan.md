# `l2tp-server` 风险修复与优化实施计划

> 编写日期：2026-12-13  
> 适用范围：`cmd/l2tp`、`l2tp`、`dataplane`、`internal/ikev1`、`internal/esp`、`internal/l2tp`、`internal/ppp`、`internal/cryptoutil`、`internal/runtime`、`internal/userdb`  
> 约束原则：不改变现有协议链（`IKEv1/PSK → NAT-T ESP → L2TP → PPP/MS-CHAPv2 → 每会话 gVisor → sing-box`），不引入系统 TUN/主机 NAT，保持外部配置兼容性，分阶段推进并独立验证。

---

## 一、风险清单总览

| 编号 | 优先级 | 类别 | 核心问题 | 关键位置 |
| --- | --- | --- | --- | --- |
| R1 | P0 | 安全/资源 | `ResourceLimits` / `resourceBudget` 为死代码，未接入入站全生命周期 | `l2tp/limits.go`、`l2tp/inbound.go` |
| R2 | P0 | 安全/DoS | PPP 认证前即分配 IP 池且 Drain 占用 31s（合计 91s），易耗尽地址池 | `internal/l2tp/server_call.go:48-55,85,115` |
| R3 | P0 | 密码学 | ESP AEAD 使用 64 位随机 Nonce，存在生日碰撞风险与热路径 CSPRNG 开销 | `internal/cryptoutil/espcrypt.go:116-127` |
| R4 | P0 | 可用性 | 单 goroutine `recvNATT` 内同步执行 gVisor 建栈/毁栈，易阻塞全服收包 | `internal/l2tp/server.go:129-147`、`internal/ppp/server.go:289,434,486` |
| R5 | P0 | 安全/DoS | Phase 1 未认证前，非 Informational 明文 Notify 可中止 IKEv1 握手 | `internal/ikev1/session.go:428-437` |
| R6 | P0 | 稳定性 | `users` 为空时 `Inbound.Start()` 静默空跑且 `HealthError()` 报正常 | `l2tp/options.go:56-62`、`l2tp/inbound.go:48-50` |
| R7 | P1 | 安全/认证 | MS-CHAPv2 存在用户名枚举时间差，且缺少认证失败限速 | `internal/ppp/server.go:349-354` |
| R8 | P1 | 协议/稳定 | DPD 防重放表硬上限 4096 导致长寿命 SA 误断连；`maintain()` 每秒空转 | `internal/ikev1/dpd.go:138-140`、`internal/ikev1/lifecycle.go:76-127` |
| R9 | P1 | 安全/隔离 | `provedPeers` 跨 Peer 授权粒度覆盖整条控制隧道；`serverPeer.sas` 无上限 | `internal/l2tp/carrier.go:228`、`internal/l2tp/server_control.go:164`、`internal/l2tp/server.go:423-426` |
| R10 | P1 | 安全/DoS | `PacketConn.locals` 超 8192 全量清空；MODP-2048/3072 使用全宽指数；配置权限未检查 | `dataplane/pktconn_linux.go:292-295`、`internal/cryptoutil/dh.go:93-95`、`cmd/l2tp/serve.go:46` |
| R11 | P2 | 性能/锁 | `SendCallPPP` 持 `Tunnel.mu` 做加密与 UDP 写；入站单包 ~12 次加锁（含 `esp.go` 冗余锁） | `internal/l2tp/calls.go:45-64`、`internal/esp/esp.go:218,236,260`、`internal/l2tp/server.go` |
| R12 | P2 | 性能/GC | 热路径每包高频堆分配；UDP socket 未调优读写缓冲；DNS 上下文与 ICMP 缓存未随会话回收 | `l2tp/server.go:182`、`l2tp/device.go:56`、`l2tp/inbound.go:139`、`l2tp/icmp.go:34`、`internal/cryptoutil/espcrypt.go:158,192` |

---

## 二、阶段一（P0）：安全底线与高危稳定性修复

### 1.1 接入 `ResourceLimits` / `resourceBudget` 全生命周期管控（对应 R1、部分 R12）
- **涉及文件**：`l2tp/inbound.go`、`l2tp/device.go`、`l2tp/icmp.go`、`l2tp/limits.go`、`l2tp/options.go`
- **实施步骤**：
  1. 在 `Inbound` 新增 `budget *resourceBudget`，在 `newInbound` / `Start` 中以 `newResourceBudget(i.options.Limits)` 初始化。
  2. **会话栈预算**：`newSessionDevice` 创建 gVisor 栈前调用 `release := i.budget.reserve(user, true)`；拒绝则直接返回预算超限错误；成功则将 `release` 挂接到 `packetDevice.Close()`（经 `sync.Once` 保证幂等释放，含 `NewStack` / `stack.Start` 失败回退）。
  3. **TCP/UDP 连接预算**：在 `sessionHandler.NewConnectionEx` 与 `NewPacketConnectionEx` 入口调用 `release := h.inbound.budget.reserve(h.user, false)`；拒绝则关闭 `conn` 并触发 `onClose` 不进入路由；成功则包装 `onClose` 在流结束时释放配额。
  4. **每会话 UDP NAT 限制与资源生命周期对齐**：
     - 在 `sessionHandler` 维护每会话活跃 UDP 流计数，执行 `UDPNATPerSession` 上限。
     - 将 `NewDNSPacket` 中 `h.inbound.ctx` 改为会话上下文 `d.ctx`，保证会话断开即取消在途 DNS 查询。
     - 在 `packetDevice.Close()` 中清理 `sessionHandler.icmpPorts` 映射，避免策略重载后滞留旧 outbound 引用。
- **验收标准**：新增 `l2tp/limits_test.go`，覆盖超 `Sessions` 拒建、超 `Connections` / `ConnectionsPerUser` / `UDPNATPerSession` / `MemoryBytes` 拒连，以及会话与连接关闭后配额准确归零。

### 1.2 延迟 IP 地址池分配至 PPP 认证后 & 禁止空 `users` 静默空跑（对应 R2、R6）
- **涉及文件**：`internal/ppp/server.go`、`internal/l2tp/server_call.go`、`l2tp/options.go`、`l2tp/inbound.go`
- **实施步骤**：
  1. `ppp.ServerConfig` 新增可选回调 `AssignIP func(username string) (net.IP, error)`（保留原有 `ClientIP` 字段兼容既有测试与调用方）。
  2. 当 `AssignIP != nil` 时，PPP 状态机在 MS-CHAPv2 认证成功后、进入 `phaseIPCP` 之前调用 `AssignIP(username)` 获取内网地址；若分配失败（如地址池耗尽），立即结束 PPP 会话。
  3. `internal/l2tp/server_call.go`：
     - `CallUp` 不再调用 `s.pool.Allocate()`，仅登记未分配 IP 的 `serverCall` 并缩短未认证超时（如 30s）。
     - 在 `AssignIP` 回调内加锁分配 IP 并注册到 `s.byIP`。
     - `drain` / `removeCall` 对尚未分配 IP（未认证）的 Call 直接跳过 31s `drainTimer` 立即释放资源；已分配 IP 的 Call 仅在存在地址时归还 `s.pool` 并清理 `s.byIP`。
  4. `l2tp/options.go`：`Options.validate()` 要求 `len(o.Users) > 0`（返回明确校验错误），消除 `Inbound.Start()` 在空用户配置下静默跳过监听、且 `HealthError()` 仍返回 `nil` 的隐患。
- **验收标准**：新增单测验证大量未认证 `ICRQ`/`ICCN` 呼叫不消耗 `AddrPool`；认证成功后正常下发 IPCP 地址并在断开后回收；空 `users` 配置启动阶段直接报错退出。

### 1.3 修复 ESP AEAD 64 位随机 Nonce 碰撞风险（对应 R3）
- **涉及文件**：`internal/cryptoutil/espcrypt.go`
- **实施步骤**：
  1. 在 `espAEAD` 增加单调递增的 64 位计数器字段 `ivSeq uint64`（初始为 0，每次 `Seal` 自增并大端编码至 `nonce[4:12]`，与 4 字节 `salt` 拼装为 12 字节 GCM/ChaCha20 Nonce）。
  2. 溢出保护：当 `ivSeq == math.MaxUint64` 时返回明确错误拒绝继续加密，强制上层触发 SA rekey。
  3. 移除 `espAEAD.Seal` 中每包的 `crypto/rand.Read`。
- **验收标准**：补充单元测试验证连续加密生成的显式 IV 严格单调唯一且无重复，溢出边界返回错误；运行 `internal/cryptoutil` 与 `internal/esp` 基准测试确认吞吐提升。

### 1.4 解除 `recvNATT` 热路径中的同步建栈/毁栈阻塞（对应 R4）
- **涉及文件**：`internal/l2tp/server_call.go`、`internal/ppp/server.go`
- **实施步骤**：
  1. 排查 `ppp.ServerSession.Receive` 中触发 `h.NetworkUp` / `h.NetworkDown` 的锁持有状态，确保触发外部重型操作不持有 `ppp.ServerSession.mu`。
  2. 在 `serverCall` 中将 `NetworkUp` 调用 `PacketDeviceFactory`（构造并启动 gVisor 栈）以及 `NetworkDown` / `drain` 调用 `device.Close()` 移出 `recvNATT` 同步路径，改为异步执行并引入状态代次（`deviceGen uint64`）防乱序竞态：
     - 若异步建栈完成时 Call 已发生 `NetworkDown`、`drain` 或 `closed`，立即关闭新创建的 `device` 而不写入 `c.device`。
- **验收标准**：新增并发测试（含 `-race`），模拟耗时 200ms 的 `PacketDeviceFactory`，验证建栈期间同服务器其他会话 ESP 收发延迟不受影响，且建栈与断开并发时无 goroutine 或设备泄漏。

### 1.5 修复 IKEv1 未认证明文 Notify 断连漏洞（对应 R5）
- **涉及文件**：`internal/ikev1/session.go`、`internal/ikev1/notify.go`
- **实施步骤**：
  1. 修改 `internal/ikev1/session.go:428-437`：当 `h.flags&flagEncryption == 0` 且 Phase 1 尚未认证完成时，报文内携带的错误类 Notify（`< 16384`）仅记录诊断日志并丢弃，**禁止返回错误触发 `failLocked` 终止握手**，使其与 `exchangeInformational`（第 409 行）保持一致的防伪造策略。
- **验收标准**：在 `internal/ikev1/session_test.go` 补充测试：向处于 `stWaitMM2`/`stWaitMM3`/`stWaitMM4`/`stWaitAM2` 的会话注入明文 `NO_PROPOSAL_CHOSEN` Notify，断言会话不终止且后续合法报文可顺利完成握手。

---

## 三、阶段二（P1）：协议健壮性、认证加固与抗 DoS

### 2.1 MS-CHAPv2 消除用户名枚举并增加认证失败限速（对应 R7）
- **涉及文件**：`internal/ppp/server.go`、`internal/l2tp/server.go`
- **实施步骤**：
  1. `internal/ppp/server.go:349`：用户不存在（`!known`）时使用固定 dummy 口令执行一次等成本 `verifyResponse(...)` 再返回 `chapFailure`，消除未知用户短路造成的时间侧信道。
  2. 在 `internal/l2tp/server.go` 增加轻量级 PPP 认证失败限速（例如按 `(peerIdentity, username)` 维护有界 LRU 失败计数器，短时间内连续失败达到阈值则拒绝/退避）。
- **验收标准**：在 `internal/ppp/server_test.go` 与 `internal/l2tp/` 补充未知用户认证流程与高频失败限流测试。

### 2.2 修复 IKEv1 DPD 4096 上限断连与 `maintain()` 每秒空转（对应 R8）
- **涉及文件**：`internal/ikev1/dpd.go`、`internal/ikev1/session.go`、`internal/ikev1/lifecycle.go`
- **实施步骤**：
  1. **DPD / Informational 防重放改进**：
     - 将 `informationalIDs` 改为定长环形/队列淘汰结构（如保留最近 4096 个 ID），同时对 DPD `R-U-THERE` 结合 `seq` 做单调/窗口防重放；在计数达到预警阈值（如 3072）且启用 `ManageLifetime` 时主动触发 `RenewIKE()`，避免长寿命 SA 误拒 DPD。
  2. **精准事件驱动调度**：
     - 重构 `internal/ikev1/lifecycle.go` 的 `maintain()`，计算下一个最近触发事件 `min(espRekeyAt, espDeadline, ikeRenewAt, ikeDeadline, earliestQuickExchangeExpiry)`，仅按该差值调度下一次 `time.AfterFunc`，彻底移除每秒空转唤醒。
- **验收标准**：在 `internal/ikev1/dpd_test.go` 验证连续发送 >5000 次 DPD 探活不触发断连；在 `lifecycle_test.go` 验证 rekey/renew/expiry 准时触发且无高频 timer 唤醒。

### 2.3 收紧跨 Peer 切换授权（`provedPeers`）与单 Peer SA 数量上限（对应 R9）
- **涉及文件**：`internal/l2tp/carrier.go`、`internal/l2tp/server_control.go`、`internal/l2tp/server.go`
- **实施步骤**：
  1. 在 `internal/l2tp/server.go` 引入 `maxSAsPerPeer = 16`；`Established` 插入新 SA 前若达到上限，优先淘汰最旧的非当前活跃 SA 并同步从 `s.bySPI` 删除。
  2. 收紧 `provedPeers` 边界：将隧道级 `provedPeers map[*serverPeer]bool` 细化为按 `(peer, callID/username)` 或记录已验证 Call 集合的授权校验；新建立的 Call 始终要求独立完成 MS-CHAPv2 认证，不可借历史 `provedPeers` 绕过隔离。
- **验收标准**：在 `internal/l2tp/carrier_test.go`、`shared_call_test.go` 补充多账号复用控制隧道切换及单 Peer 超过 16 个 SA 自动淘汰的单元测试。

### 2.4 抗洪泛加固：DH 短指数、`PacketConn.locals` LRU、配置权限检查（对应 R10）
- **涉及文件**：`internal/cryptoutil/dh.go`、`dataplane/pktconn_linux.go`、`cmd/l2tp/serve.go`
- **实施步骤**：
  1. `internal/cryptoutil/dh.go`：MODP-2048 使用 256-bit 随机私钥指数、MODP-3072 使用 320-bit 随机私钥指数（符合 RFC 3526 推荐安全强度），保留现有公钥合法性区间校验 `[2, p-2]`，将握手 DH CPU 成本降至约 1/6~1/8。
  2. `dataplane/pktconn_linux.go`：用 `container/list` + `map` 实现固定容量（8192）LRU 缓存替代“超限全表清空”；`remember` 仅在 `local` 地址发生变化或距离上次刷新超过 `peerAddrIdle/2` 时才加锁更新 LRU，显著降低锁竞争并抵御伪造源包清表攻击。
  3. `cmd/l2tp/serve.go`：读取 `config.json` 前校验文件大小上限（如 4 MiB）并检测文件权限，若 `mode & 0077 != 0` 在 stderr 打印明确安全警告（提醒设置为 `0600`）。
- **验收标准**：在 `dataplane/pktconn_test.go` 模拟 10000 个伪造源包洪泛后验证活跃合法 Peer 的本地地址绑定不丢失；在 `internal/cryptoutil/modp3072_test.go` 与 `cmd/l2tp/main_test.go` 补充对应单测。

---

## 四、阶段三（P2）：数据面锁优化、零碎分配消除与吞吐提升

### 3.1 解除出站持锁发包 & 降低入站锁争用（对应 R11）
- **涉及文件**：`internal/l2tp/calls.go`、`internal/l2tp/server.go`、`internal/esp/esp.go`
- **实施步骤**：
  1. `internal/l2tp/calls.go:45-64`：`SendCallPPP` 在 `t.mu` 内仅完成状态检查、读取 `tid`/`call.peerID`、递增 `call.dataNS` 并封装头部，**释放 `t.mu` 后再调用 `t.send(out)`**，避免 ESP 加密与 UDP 系统调用串行阻塞整个控制隧道。
  2. `internal/esp/esp.go:236`：移除 `Decapsulate` 中与第 260 行重复的第二次 `s.mu` 加锁检查，将单包 `s.mu` 加锁次数从 3 次降为 2 次。
  3. `internal/l2tp/server.go`：将 `Server.bySPI`、`Server.byTunnel`、`Server.byIP` 的高频读路径改为 `sync.RWMutex`（或写时复制 `atomic.Pointer`），消除多连接并发下的全局 `s.mu` 独占争用。
  4. 按需评估在 `recvNATT` 批量收包后按 `SPI % N` 分片至固定数量 worker 并行解密与注入（同一 SA 落入同一 worker 保持保序）。

### 3.2 消除热路径高频分配 & 调优 UDP Socket 缓冲区（对应 R12）
- **涉及文件**：`l2tp/server.go`、`internal/l2tp/server.go`、`internal/l2tp/server_control.go`、`internal/l2tp/server_call.go`、`internal/cryptoutil/espcrypt.go`、`l2tp/device.go`
- **实施步骤**：
  1. `l2tp/server.go`：`listenServerUDP` 对 `ikeConn` 与 `nattConn` 尝试调用 `SetReadBuffer(4<<20)` 与 `SetWriteBuffer(4<<20)`（若受内核 `rmem_max`/`wmem_max` 限制失败，仅记录提示日志，不阻断启动）。
  2. `internal/l2tp/server.go`：`noteAddr` 先对比 IP 与 Port 是否变化，无变化直接返回，消除每包 `cloneUDPAddr` 堆分配。
  3. `internal/l2tp/server_call.go`：`serverCall.address` 改存不可变 `netip.Addr`（或 `[4]byte`），消除 `dataFrame` 与 `sendIP` 中每包 `append(net.IP(nil), c.address...)` 拷贝。
  4. `internal/l2tp/server_control.go`：`carrierLocked()` 快速路径直接检验 `t.current` 命中即返回，仅在失效时才遍历 `t.carriers`，消除每包 `keys` 切片分配。
  5. `internal/cryptoutil/espcrypt.go`：`espCBC.Seal`/`Open` 使用 `slices.Grow` + 切片扩容替代 `append(dst, make([]byte, ...)...)` 消除二次堆分配；配合 `sync.Pool` 复用 ESP/L2TP 临时缓冲。
  6. `l2tp/device.go:56`：核实 `gVisor` `buffer.MakeWithData` 是否已内部复制数据，若是则移除多余的 `append([]byte(nil), b...)`。

---

## 五、回归验证与验收门禁

每个阶段提交前，在项目根目录执行以下全量门禁：

```sh
tags='with_quic,with_grpc,with_utls,with_acme,with_gvisor,with_tailscale,with_openconnect,with_openvpn,badlinkname,tfogo_checklinkname0'
skip='^(TestL2TPFullPipeline|TestSessionStackICMPRealPingPort|TestCloseUnblocksARealTUNRead)$'

# 1. 编译与静态检查
GOWORK=off go vet -mod=readonly -tags "$tags" ./...
GOWORK=off go build -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -o /tmp/l2tp-check ./cmd/l2tp

# 2. 全量单元测试
GOWORK=off go test -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -skip "$skip" ./...

# 3. 并发竞态检测（重点覆盖 P0 异步建栈/配额释放 与 P2 解锁发包）
GOWORK=off go test -mod=readonly -race -tags "$tags" -ldflags '-checklinkname=0' -skip "$skip" ./...

# 4. 性能基准对比（P2 阶段前后记录 ns/op 与 allocs/op）
GOWORK=off go test -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -bench=. -benchmem ./internal/cryptoutil ./internal/esp ./internal/ikev1 ./dataplane
```

完整拨号与真实 ICMP 验收按 `doc/testing.md` 在隔离 Linux 网络命名空间中补充验证。
