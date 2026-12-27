# l2tp-server 会话交接

**触发原因**　用户手动交接。2026-12-27 收到指令后停止开发，首次用量检查为 74 次调用、162,734 tokens。交接前本地 `main` 工作区干净，未推送。

2026-12-27，爱快 3.7.14 单一承载补测已完成。服务端两次记录 A 原隧道 available=0，原 PPP 会话和原 TCP 均恢复。首次为临时服务器删除唯一 SA，随后由新 peer 接管。第二次为爱快发出 Delete，同一 peer 先更新并恢复，后续另一 peer 才验证成功。虚拟机已正常关机。

## 当前总目标与验收标准

在爱快 3.7.14 隔离固件测试中验证三账号拨号、单线重拨、批量启用、逐线原 TCP 回显和双端可关联的 SA 删除顺序，并区分删除后另有承载与失去全部承载两种情况。

## 已完成改动清单

- 本地提交 `0b54a78` 完成四次删除的双端关联复核，`23be499` 完成两次失去承载后的恢复补测。此次手动交接仅更新 `HANDOFF.md`。三个证据 ZIP 均保留在本地 `bin/`，未加入 Git。

- 新增 doc/ikuai-3.7.14-sole-carrier.md，更新 doc/testing.md、doc/ikuai-3.7.14-qemu-retest.md 和本文件。脱敏证据和复核脚本在本地 bin/ikuai-3.7.14-sole-carrier.zip。未改生产源码。隔离目录为 /var/tmp/ikuai-reboot.YwF2MJ0Z/sole.KMrkGZ41。src/internal/l2tp/sole_lab.go 的 withdrawForLab 仅在首次安装后接受一次本地标记，检查只有一个 SA 和隧道后调用原有 DeleteESP。
- 以下为 12 月 26 日拨号和 12 月 27 日对旧包的复核。T、P、S 和线路代号按轮次区分。
- 更新 `doc/ikuai-3.7.14-qemu-retest.md` 和 `doc/testing.md`，补充 4 次关联、T4/C4 原连接的回显窗口、管理页范围和复核方法。生产 Go 源码未改动。
- 新增本地 `bin/ikuai-3.7.14-qemu-delete-audit.zip`，包含脱敏关联表、管理页资源摘要、复核和反例脚本。原包不变。复核用的临时目录为 `/var/tmp/ikuai-reboot.YwF2MJ0Z/review.XLtfHOg8`，其中 `report/` 是打包源目录。
- 在被 `.gitignore` 忽略的 `bin/ikuai-3.7.14-qemu-retest.zip` 保存 11 个脱敏 TSV、一份说明和 12 条 SHA-256。压缩包不含原始地址、账号凭据、Cookie、SPI 数值、原始配置或原始报文。
- 隔离测试文件都在 `/var/tmp/ikuai-reboot.YwF2MJ0Z`。已复用同一虚拟盘，未再次下载镜像。诊断服务器基于 `6277db4` 的临时源码副本，只加入观测日志。

## 已运行验证与真实结果

手动交接时复查 `python3 -m zipfile -t bin/ikuai-3.7.14-sole-carrier.zip`，输出 `Done testing`。未重启虚拟机或重复拨号。

### 12 月 27 日单一承载补测

- 冷启动第一次报 RuntimeError: line did not reach requested state，稍后才上线，已有多个 SA。没有执行实验删除或启动回显。停用 A、重启隔离测试服务并确认三线停用后，正式运行成功。
- +18.347550699 秒临时服务端撤下 P1/S1，T1 记录 available=0。+23.213340455 秒 P2/S2 通过 T1 已认证账号重挑战，A1 原连接继续回显。相邻回包间隔 6785.76 毫秒，第 74 个请求耗时 6689.80 毫秒。探测读超时由原 6 秒延长至 20 秒，未自动重连。
- 仅停 B 后，+43.437832116 秒 tapwan 观察到爱快发出的 Delete，+43.438655884 秒服务端删除 P2/S2，T1 再次 available=0。P2/S3 更新后 A1 恢复，间隔 933.95 毫秒。P3/S4 通过 T1 验证前 A1 已收到 63 次回显。两段不能拼成同一次跨 peer 恢复。
- A1、B1、C1 分别 458、62、74 次正确回显，共 594 次，三个回显端计数一致。ZIP 测试、解压后 sha256sum -c SHA256SUMS.txt 的 13 项和 python3 -I verify.py 均通过。临时服务端按仓库标签构建成功，未跑整个 Go 测试。ACPI 关机，QEMU 和保活进程均退出，fuser 无占用，原盘大小、mtime、ctime 未变。

### 12 月 26 日数据和上一轮复核

- 爱快管理页确认版本为 3.7.14 x64 Build202408011011。LAN 管理页返回 HTTP 302 并完成了 4 次 ping 回复。WAN 静态连接完成 3 次 ping 回复。LAN、WAN 均处在独立网络命名空间，没有经过物理网络或上游 NAT。
- 普通 ARM64 校验包复测得到 7 条原 TCP 探测流，共 4011 次正确回显。A、B、C 三条批量启用流的共同传输区间约 21.6 秒。只停 B 后，B1 原连接以 6 秒读超时结束，B2 使用新连接恢复。A1、C1 在确认离线至请求重拨期间分别得到 65、66 次正确回显。
- 诊断轮记录 4 条 PPP 会话的普通和重拨活动。合计 11 条探测连接的 9240 次回显均匹配预期出口及序号。诊断轮 A3、C3、B5 有约 118 秒共同传输，随后依次停用 A、C、B。观测到的最长回包间隔约 2.36 秒，受 TCG 调度和探测发送周期影响，不能用于性能或丢包率结论。
- 诊断抓包在 +312.973256197 秒观察到客户端 Informational Delete，服务端在 +312.973621481 秒删除 P2/S2。P3/S3 更早在 T1、T2 对 `accounts=1` 的账号验证成功。另 3 次实际删除也均匹配到 WAN 报文和受认证请求。18 条请求中只有 4 条对应实际删除。复核了 147 条高精度观测及 9240 次回显。
- +468.718545185 秒删除 P2/S6，13.600 微秒后 T4 仍有 P4/S5 可用。+481.717042211 秒 P1/S8 首次通过 T4 的 `accounts=1` 认证。B5 自删除至发起验证收到 110 次回显，验证期间 0 次，验证后 9 次。4 次删除后的 10 条状态均为 `available=1`。
- 2026-12-27 只在隔离 LAN 上用原盘临时快照复核 `l2tp_client`、`ipsec-vpn`、`ike_client` 页面。未改配置、未重新拨号。QEMU 退出码 0，两个命名空间的保活进程均已退出。原盘大小、mtime、ctime 不变，`fuser` 确认无占用。
- 原包与复核包的 `python3 -m zipfile -t` 均通过，分别核对 12 和 15 条 SHA-256。复核包内 `python3 -I verify.py` 通过，`python3 -I negative.py` 拒绝 13/13 条错误样本。从私有日志重新提取的 10 张表与复核包完全一致。`git diff --check` 通过。未运行 Go 测试。

## 未完成事项与下一步第一条指令

1. 复核执行 `cd /root/repos/l2tp-server && git status --short --branch && cat doc/ikuai-3.7.14-sole-carrier.md && python3 -m zipfile -t bin/ikuai-3.7.14-sole-carrier.zip`。解压到临时目录后按报告校验。前次的双端关联见 doc/ikuai-3.7.14-qemu-retest.md。
2. 如有新双端记录，优先查找同一条原隧道上爱快主动删除、服务端 available=0、期间没有同 peer 更新或其他承载、新 peer 对 accounts>0 验证后原 TCP 才恢复的完整时序。不能把服务端本地删除标为爱快发出的 Delete。没有新条件时无需重复已完成轮次。
3. 固件同一控制隧道多账号共同切换仍未触发。服务端构造测试见 doc/l2tp-shared-carrier.md。

## 关键约束与已排雷结论

- 不在宿主网络拨号，不改宿主路由、防火墙或物理磁盘，不开放公网管理页。LAN/WAN 访问使用命名空间入口脚本验证 PID、工作目录和网络命名空间身份。
- 不把测试 PSK、密码、原始配置、未脱敏日志、镜像、虚拟磁盘或服务器二进制放进仓库。诊断和受控删除代码仅留在上述隔离目录的临时源码副本内。
- `accounts=0` 不作为已认证接管证据。WAN 报文与认证请求要匹配双方 Cookie、消息 ID 和密文摘要。续期后请求 Cookie 可不同于服务端原 peer 的 Cookie，旧脚本 `correlate.py` 在此处漏掉 3 次关联。复核还要求唯一出站 SPI、原日志相邻、安装与删除的 peer 和双向 SPI 一致、受影响 peer 一致。
- 需要继续启动 VM 时复核 `/var/tmp/ikuai-reboot.YwF2MJ0Z/qemu.pid` 和虚拟盘是否被进程占用，再用现有磁盘。不要重跑会重新写盘的初次下载脚本。
