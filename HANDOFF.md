# l2tp-server 会话交接

**本次自动交接**　2026-12-27 实测 56 次模型调用、207,547 tokens，达到 200,000 tokens 交接线。A1 第 58 个请求的逐包追踪和无等待对照均已结束，脱敏证据包已在隔离目录验证。待复制证据包、离线浏览页及报告并补文档索引。QEMU 已通过 ACPI 关机，无需重跑。

**此前接手进度**　已补齐爱快主动删除、原隧道失去全部承载、新 peer 验证、原 TCP 恢复的单次完整记录。成功轮使用临时服务端，主动续期推迟 15 秒。另两轮原 TCP 超时。

上次单一承载补测也有两次恢复。首次为临时服务器删除唯一 SA，随后由新 peer 接管。第二次为爱快发出 Delete，同一 peer 先更新并恢复，后续另一 peer 才验证成功。各轮代号和时刻彼此独立。

## 当前总目标与验收标准

在爱快 3.7.14 隔离固件测试中验证三账号拨号、单线重拨、批量启用、原 TCP 回显和双端可关联的 SA 删除顺序，以逐包证据区分删除后尚有承载和失去全部承载两种情况，并交付可离线复核的脱敏证据。

## 已完成改动清单

- 新增 `doc/ikuai-3.7.14-tcp-path.md`，记录受控轮第 58 个请求的多处观测、无等待对照以及控制隧道的复核范围。脱敏 ZIP 和独立 HTML 已生成，位置见下一步。原始采集、临时诊断服务器和提取脚本留在 `/var/tmp/ikuai-reboot.YwF2MJ0Z/tcp.Kr0lVfwo`。生产 Go 源码未改动。

- 2026-12-27 01:03:50 UTC 开始的对照轮已完成。新增 `doc/ikuai-3.7.14-renewal-control.md`，更新 `doc/testing.md` 和本文件。仅在隔离目录 `/var/tmp/ikuai-reboot.YwF2MJ0Z/control.EJdxrRXU` 取消上轮 `delay25` 的 `delay-renew` 标记，保留 P2 首包等待 25 秒。新包 `bin/ikuai-3.7.14-renewal-control.zip` 含本轮和上轮对照表。未修改生产源码。

- 新增 `doc/ikuai-3.7.14-delete-recovery.md`，更新 `doc/ikuai-3.7.14-sole-carrier.md`、`doc/testing.md` 和本文件。脱敏证据包为本地 `bin/ikuai-3.7.14-delete-recovery.zip`。仓库生产代码未改动。隔离目录为 `/var/tmp/ikuai-reboot.YwF2MJ0Z/overlap.m5uGBgg0`，成功轮在该目录，超时轮在 `delay15/` 和 `delay25/`。`bundle/` 为打包源，`extract_round.py` 配合 `audit.py` 和 `events.py` 从私有记录提取表。延迟和诊断只在临时源码中，不能带入生产构建。
- 本地提交 `0b54a78` 完成四次删除的双端关联复核，`23be499` 完成两次失去承载后的恢复补测，`439e5dc` 为上次手动交接。证据 ZIP 均保留在本地 `bin/`，未加入 Git。

- 新增 doc/ikuai-3.7.14-sole-carrier.md，更新 doc/testing.md、doc/ikuai-3.7.14-qemu-retest.md 和本文件。脱敏证据和复核脚本在本地 bin/ikuai-3.7.14-sole-carrier.zip。未改生产源码。隔离目录为 /var/tmp/ikuai-reboot.YwF2MJ0Z/sole.KMrkGZ41。src/internal/l2tp/sole_lab.go 的 withdrawForLab 仅在首次安装后接受一次本地标记，检查只有一个 SA 和隧道后调用原有 DeleteESP。
- 以下为 12 月 26 日拨号和 12 月 27 日对旧包的复核。T、P、S 和线路代号按轮次区分。
- 更新 `doc/ikuai-3.7.14-qemu-retest.md` 和 `doc/testing.md`，补充 4 次关联、T4/C4 原连接的回显窗口、管理页范围和复核方法。生产 Go 源码未改动。
- 新增本地 `bin/ikuai-3.7.14-qemu-delete-audit.zip`，包含脱敏关联表、管理页资源摘要、复核和反例脚本。原包不变。复核用的临时目录为 `/var/tmp/ikuai-reboot.YwF2MJ0Z/review.XLtfHOg8`，其中 `report/` 是打包源目录。
- 在被 `.gitignore` 忽略的 `bin/ikuai-3.7.14-qemu-retest.zip` 保存 11 个脱敏 TSV、一份说明和 12 条 SHA-256。压缩包不含原始地址、账号凭据、Cookie、SPI 数值、原始配置或原始报文。
- 隔离测试文件都在 `/var/tmp/ikuai-reboot.YwF2MJ0Z`。已复用同一虚拟盘，未再次下载镜像。诊断服务器基于 `6277db4` 的临时源码副本，只加入观测日志。

## 已运行验证与真实结果

### 12 月 27 日 TCP 回包逐包追踪

- 受控轮以 01:28:59 UTC 为原点。P2 首包等待 25 秒，服务端没有主动撤下 SA 或延后主动续期。只停 B 后，服务端在 +36.733635848 秒按爱快的 Delete 删除 P1/S1，随后 A 的 T2 显示 `available=0`。同一 peer 登记 S2，回显端读到 A58 并写回 8 字节，回环代理确认至 TCP 相对 ACK 456。首份对应响应在 +37.597767929 秒经 O2 到达虚拟 WAN，距 A1 超时约 19.181 秒。超时前共观察到 8 份 LAN 请求、5 份能与 WAN 匹配的服务端解封请求、8 份能与 WAN 匹配的响应。LAN 未见响应或对请求的 ACK。中断范围缩小到虚拟 WAN 与 LAN 之间，尚未定位固件内部环节。该结论仅适用于本轮逐包观测。
- 无等待轮以 01:30:28 UTC 为原点。停用三线并重启诊断服务和采集后，复用同一快照，移除首包等待。爱快删除 P1/S1 时，A 的 T2 尚有 P2/S2。A1 在 S2/O2 上收到第 59、60 次响应，间隔 97.38 毫秒。全轮 A1 有 362 次正确回显，其中 303 次在删除后。P1/S3 与 P3/S4 的账号验证都晚于第一次删除后回显。本轮没有发生失去全部承载的情况。旧 LAN 重传和带上轮 SPI 的 WAN 帧在 `carryover.tsv` 单列，未计入本轮统计。
- 两轮共 720 次正确回显，关联 5 次实际删除，其中 3 次在收尾停线后。2,922 条内层 TCP 记录各匹配唯一的 ESP 报文。各采集点的套接字丢弃计数为 0。ZIP 测试、53 项 SHA-256、`python3 -I verify.py`、`python3 -I negative.py` 的 38 个反例和 46 张表的逐字节再生成均通过。`python3 -I tunnels.py` 在 11 个服务端进程中核对出 41 次 PPP 上线各用独立控制隧道。用 Node.js 核对了 721 个请求视图，未检查实际浏览器渲染。
- 按 README 标签构建并在仅启用 lo 的命名空间执行 `internal/l2tp` 测试。普通和 `-race` 各通过 62 项测试及两个 fuzz 入口的种子。未运行全仓测试或持续模糊测试。QEMU ACPI 退出码为 0，试验进程均退出，原虚拟盘大小、mtime 和 ctime 未变。
- 自动交接收尾已核对源 ZIP 的 SHA-256、独立 HTML 文件、报告行内代码标记、交接命令的 Bash 语法及工作区空白检查。达到用量线后未重跑实验或发布文件。

### 12 月 27 日取消主动续期等待的对照轮

- 爱快只停 B 后，+33.122304449 秒服务端删除 P1/S1，+33.122324810 秒 A 的 T2 显示 `available=0`。P1 在 +33.836102221 秒登记 S2。A 回显端在 +34.014880447 秒读到第 58 个请求，A1 在 +53.186890373 秒报 `TimeoutError`。两次新 peer 验证成功都在 C 的 T3 上。A1、B1 分别收到 57、146 次正确回显。不能归因到某一段回程。
- 初版校验器沿用上轮“请求在超时后才到达”的预期，报 `FAIL late request after A timeout`。已回查私有逐次记录，按两轮实测顺序分别校验，增加颠倒顺序的反例。新 ZIP 测试、33 项 SHA-256、两轮 `python3 -I verify.py` 和 12 个反例均通过。该轮未重跑 Go 测试。虚拟机 ACPI 关机退出码 0，服务与保活进程均退出，原盘大小和时间戳未变，无占用。

### 12 月 27 日受控延后续期

- 接手时复核上轮三个 ZIP 的 40 项校验、两份 `verify.py` 和删除关联包 13 个反例，均通过。新快照刚启动时管理页连接失败，随后管理脚本缺少本地配置，报“账号或密码错误”。复用上轮隔离目录的配置后登录成功，确认三条线初始停用。
- `renew` 轮在 +18.360574307 秒本地撤下 P1/S1，A 先转到 P2/S2。只停 B 后，事件 19 在 +41.583301086 秒观察到爱快 Delete，+41.583742130 秒认证，+41.583793131 秒删除 P2/S2，+41.583810011 秒 T1 记录 `available=0`。随后才启用 C。P3/S3 在 +45.325893287 秒通过 T1 的 `accounts=1` 验证。A 回显端在 +48.333347770 秒读到第 252 个请求，A1 在 +48.334820466 秒收到正确回包。此请求耗时 6702.94 毫秒，探测超时为 20 秒。+57.219138695 秒 P2/S4 才登记，此前已恢复 90 次回显。
- `delay15`、`delay25` 两轮没有本地撤下操作，另对 P2 首包延时。A 的 T2 均未通过新 peer 验证。两次第 78 个请求都在探测端 `TimeoutError` 后约 7 秒才到回显端。第二轮验证成功的是 C 的 T3。三轮共 1022 次正确回显。新 ZIP 测试、解压后 49 项 SHA-256、`python3 -I verify.py`、`python3 -I negative.py` 的 23 个反例均通过。重新提取的 46 张表全部一致。
- 以 README 的标签编译 `./internal/l2tp` 定向测试，`unshare --net` 内只有 lo。初次竞态构建报 `cgo: C compiler "gcc" not found`，外层脚本仍打印通过，已作废。复用 `/tmp/ikuai-repeat.qAf82I5q/cc` 后核对两份日志，普通和 `-race` 模式相同的 8 项各通过一次，无跳过和竞态报告。测试分别覆盖 3 项 `TestIKuai`、同路由并发重拨、旧 SA 删除和过期、账号证明有效范围、共享隧道独立会话及同 peer 更新。未运行全仓测试。
- QEMU 退出码 0，保活和服务进程均退出，原盘大小、mtime、ctime 不变，`fuser` 确认无占用。主机网络未接入试验。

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

1. 在仓库根目录校对并复制已验证的 ZIP、HTML 和报告。无需重新生成或启动虚拟机。

   ~~~sh
   src=/var/tmp/ikuai-reboot.YwF2MJ0Z/tcp.Kr0lVfwo
   name=ikuai-3.7.14-tcp-path.zip
   printf '%s  %s\n' '0f3aa882f61d20e4fd8d68860d38212e20be5a45d5e348575ea270a45f352001' "$src/$name" | sha256sum -c - &&
     install -d bin /mnt/data &&
     install -m 0644 "$src/$name" "bin/$name" &&
     install -m 0644 "$src/$name" "/mnt/data/$name" &&
     install -m 0644 "$src/bundle/paths.html" /mnt/data/ikuai-3.7.14-tcp-path.html &&
     install -m 0644 doc/ikuai-3.7.14-tcp-path.md /mnt/data/ikuai-3.7.14-tcp-path.md
   ~~~

2. 在 `doc/testing.md` 和 `doc/ikuai-3.7.14-renewal-control.md` 增加指向 `doc/ikuai-3.7.14-tcp-path.md` 的链接，更新本节的发布状态。运行 `git diff --check`，核对两份 ZIP 的 SHA-256、独立 HTML 和报告与源文件一致，再查看 `git status --short --branch`。向用户提供 ZIP、HTML 和报告的下载链接。
3. 分开交付两轮结论，说明固件内部阶段未知、无等待轮未复现自然失去全部承载、同一控制隧道内多个账号共同切换仍未触发。交付已有结果无需额外运行验证。服务端构造测试另见 `doc/l2tp-shared-carrier.md`。

## 关键约束与已排雷结论

- 不在宿主网络拨号，不改宿主路由、防火墙或物理磁盘，不开放公网管理页。LAN/WAN 访问使用命名空间入口脚本验证 PID、工作目录和网络命名空间身份。
- 不把测试 PSK、密码、原始配置、未脱敏日志、镜像、虚拟磁盘或服务器二进制放进仓库。诊断和受控删除代码仅留在上述隔离目录的临时源码副本内。
- `accounts=0` 不作为已认证接管证据。WAN 报文与认证请求要匹配双方 Cookie、消息 ID 和密文摘要。续期后请求 Cookie 可不同于服务端原 peer 的 Cookie，旧脚本 `correlate.py` 在此处漏掉 3 次关联。复核还要求唯一出站 SPI、原日志相邻、安装与删除的 peer 和双向 SPI 一致、受影响 peer 一致。
- 回环 TCP 的 ACK 只确认本地代理收到响应。WAN 采样无法确认固件是否已解封。共用一个 SA 无法确认是否共用控制隧道。自然失去全部承载的时序仍待证实，切勿拼接不同轮次或把超时后的报文算成成功回显。
- 需要继续启动 VM 时复核 `/var/tmp/ikuai-reboot.YwF2MJ0Z/qemu.pid` 和虚拟盘是否被进程占用，再用现有磁盘。不要重跑会重新写盘的初次下载脚本。
