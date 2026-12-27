# l2tp-server 会话交接

2026-12-27 UTC，触发原因为预警后当前小步收尾。预警时实测 80 次调用、179,835 tokens。用户最新指令是「继续执行剩余任务」。本轮完成回环测试排查和浏览器验证，固件补测还未启动。

已接续并完成提交 `5cebfe9` 所列的离线复核、报告、脱敏归档和下载副本。上一份完整交接可用 `git show 5cebfe9:HANDOFF.md` 阅读。本次没有重启虚拟机。

## 当前总目标与验收标准

在爱快 3.7.14 隔离试验中核实 WAN 至 L2TP 虚拟接口的 TCP 回包路径、无等待下全承载丢失后的原连接恢复和固件同一控制隧道内多账号切换，交付能按轮次复核的脱敏证据，并明确哪些时序或内部处理仍无证据。

## 已完成改动清单

- 调整测试文件 `internal/l2tp/engine_test.go` 的 `runClientServerLoopback`，增加 `waitForServerCallReady`，使用原建连期限核对服务端会话就绪，退出时关闭模拟 TUN 输入。在 `internal/l2tp/concurrent_engine_test.go` 复用这一检查。在 `internal/l2tp/packet_device_test.go` 增加 `TestPacketAdmissionDuringDeviceSetup`，用通道区分设备创建中和就绪后的两个包。生产 Go 源码未改。
- 新增 `doc/ikuai-3.7.14-loopback-review.md`，更新 `doc/testing.md`，本地 `bin/ikuai-3.7.14-loopback-review.zip` 含 460 条顶层测试结果、临时观测脚本、浏览器验证脚本及截图。下载副本 `/mnt/data/ikuai-3.7.14-loopback-review.zip` 和同名 `.md`，独立截图 `/mnt/data/ikuai-a87-1440.png`、`/mnt/data/ikuai-a87-390.png`。ZIP 的 SHA-256 为 `63dc4287557bb37b5bc6b21c6e4730250f1573079ef4dae428a83a3ea37ecc79`。临时工作目录 `/tmp/ikuai-loop.MYQLxqbY`。之前的 A87 报告和包保留当时的历史结果。

- 新增 `doc/ikuai-3.7.14-l2tp-interface.md`，在 `doc/testing.md` 补充索引。原 A58 报告、ZIP 和独立 HTML 保持不变。仓库生产 Go 源码、构建文件和接手前已有改动的 `AGENTS.md` 均未修改。
- 本地 `bin/ikuai-3.7.14-l2tp-interface.zip` 按仓库惯例由 Git 忽略。下载文件为 `/mnt/data/ikuai-3.7.14-l2tp-interface.zip`、同名 `.md` 和 `.html`。ZIP 的 SHA-256 为 `ced162c525af5f249cc5924c96dcc616c099f0e0091fefdef14d8208c22afafc`。
- 私有试验根目录 `/var/tmp/ikuai-reboot.YwF2MJ0Z` 下的 `diagnose.mAEYcoNK` 和 `order.z2fVkqf8` 分别保留前两轮和后三轮的原始记录。最终离线提取工作目录 `/tmp/ikuai-a87.fSAOePC1`，其中 `collect.sh`、`paths.py`、`guest.py`、`admin.py`、`review.py` 提取五轮表，`gotable.py` 整理独立的 Go 测试，`view.py` 生成浏览页，`pack.py` 校验并打包。仅 `bundle/` 内列入发布清单的文件可交付。原 `diagnose.mAEYcoNK/review/bundle` 为未完成的旧暂存目录。
- 复核脚本 `verify.py` 的 `attached` 按真实相邻日志行收集各次删除的状态，`detail_rows` 分别查 A 自己的隧道、删除后回包与新发请求，`clock_rows` 提取时钟锚点，`admin_checks` 核对监控、CHAP 和双向 SPI。`negative.py` 与 `checkview.js` 分别执行反例和视图核对。

## 已运行验证与真实结果

- 最新进展优先于下方 A87 归档时的历史记录。回环超时已复现并定位。基于 `5cebfe9` 使用 `go test -overlay` 临时观测 `serverCall.dataFrame`，仅 lo 的命名空间运行 30 次原测试，26 次成功，第 12、16、19、21 次在 `engine_test.go:124` 报 `client->server: timed out waiting for packet`，四次均在合法首包到达时记录 `ready=false creatingDevice=true closed=false draining=false`。这解释了本次观测的 4 次超时。早先的 3 次没有同样的状态观测。不要把本地首包上行和固件 A87 下行中断合并。
- 调整测试同步后，在仓库按 README 标签编译普通和竞态模式的 `./internal/l2tp` 测试，再用 `unshare --net` 只启用 lo 分别运行。两种模式各通过整包 63 项及 2 个 fuzz 入口种子，另以 `-test.count=50 -test.run '^Test(ClientServerLoopback(Shaped)?|PacketAdmissionDuringDeviceSetup)$'` 分别通过 150/150，无跳过、数据竞争或其他失败。普通与竞态 `go vet` 均通过。`gofmt -l` 无输出，`git diff --check` 通过。生产代码仍会丢弃设备就绪前的包。未跑整个仓库。
- Chromium 实际检查已补齐。npm 离线缓存初报 `ENOTCACHED`，临时目录下载 Playwright 1.66.1 和 Chromium。apt 临时依赖下载报 `Failed to setgroups`，获准后仅在临时目录解包并加载。浏览器离线模式核对 A87 下载页的 1440 × 960 与 390 × 844 两种视口，五轮和 A1/B1 切换、A86/A87、翻页、边界与页面无横向溢出均通过，无脚本错误及外部请求。没有逐像素人工验收。最初汇总脚本期望诊断日志包含 lo 行，原诊断仅通过 shell 条件检查接口数，已按实际日志修正。补充 ZIP 完整性、解压后 8 项摘要和 `python3 -I verify.py` 通过，下载副本与源文件一致。
- 新一轮固件补测只完成启动前检查。已在获准的 `unshare --net` 中验证 lo 和 /dev/net/tun，沙箱内直接查看没有 TUN。2026-12-27 UTC 再次确认原盘元数据一致、无占用、没有活动 qemu.pid、旧保活退出，`order.z2fVkqf8/trace` 等同于 `tcp.Kr0lVfwo/trace.normal`。本轮没有启动 VM。

### 以下为先前 A87 归档时的结果

- `bc_first.reset` 确认三条线均停用、服务停止。`vm.code` 为 0，ACPI 关机完成，`cmp disk-before disk-after` 通过，原盘大小、mtime、ctime 未变，`fuser` 无占用，保活进程已退出。
- `python3 -I compare-local.py` 与原结果逐字节一致。第三轮首次提取时原工作目录只读，获准在隔离目录执行后，旧 `paths.py` 对跨轮 SPI 报 `AssertionError`。复核受控、B/C 先启用两轮的首个 WAN 帧，分别与上一轮 S16、S6 同值，均早于本轮首个 SA 登记，已单列并排除内层匹配。第一次写锚点表时 TSV 分隔符转义有误，报 `TypeError: "delimiter" must be a unicode character, not a string of length 2`，已修正。
- 受控 A87 首份 LAN 请求比删除早 12.486 毫秒。T2 失去全部可用承载，同一 peer 更新后，回显端成功写回 8 字节。超时前虚拟 WAN 观察到 8 份响应与 3 份覆盖该请求的纯 ACK，固件 L2TP 接口和 LAN 各有 8 份请求，均未见相应响应或确认。固件接口有前 86 对正常请求和响应，172 个时钟锚点。T2 没有通过新 peer 账号验证，稍后的 T4 属于另一次 PPP 上线。
- 无等待的四轮均未采到 A 原隧道失去全部承载。先 B、先 A、A/B 同批、B/C 先启用的 A1 分别成功回显 364、480、430、430 次。批停 B/C 的第一次删除后 T3 有 S3，第二次只记录 T1、T2 状态。A179 在第二次删除后通过 S3/O3 成功，早于 T3 首次有效账号验证。C 再次在 T4 上线，原因未定位。五轮 17 次 PPP 上线各用独立控制隧道。14 个管理监控窗口都有回显，A 的 L2TP 包计数始终为零。另有 3 条固件 CHILD_SA 日志与服务端双向 SPI 对应，均来自无等待轮。
- `bash again.sh` 在新目录重新提取，140 张表和独立 HTML 逐字节一致。下载 ZIP 经 `python3 -m zipfile -t`、解压后 `sha256sum -c SHA256SUMS.txt` 的 145 项、`python3 -I verify.py`、`python3 -I negative.py` 的 50 个反例、`node checkview.js` 的 2,362 个请求视图检查均通过。5 轮合计 2,361 次正确回显、1 次读超时、18 次认证删除、9,586 条内层记录匹配唯一 ESP 帧。未检查实际浏览器渲染。新旧两组 ZIP、HTML 和 Markdown 下载副本与源文件一致。`git diff --check` 通过。
- 按 README 标签编译 `./internal/l2tp` 的普通和竞态测试文件。首次 `unshare` 权限不足，获准后在只启用 lo 的命名空间运行。首次竞态构建报 `libisl.so.23: cannot open shared object file`，加载已有 `/tmp/ikuai-shared.lE4qcMnW/env.sh` 后构建成功。两种模式最终整包各通过 62 项和两个 fuzz 入口的种子，无跳过或竞态报告。此前普通整包出现一次 `TestClientServerLoopback` 超时。独立以 `-test.count=20 -test.run '^TestClientServerLoopback$'` 复测，普通 17/20，第 4、12、18 次在 `engine_test.go:124` 报 `client->server: timed out waiting for packet`，竞态 20/20。记录见包内 `loopback.tsv`。未运行全仓测试和持续模糊测试。

## 未完成事项与下一步第一条指令

1. 继续尚未完成的真实固件验证。先运行 `cd /var/tmp/ikuai-reboot.YwF2MJ0Z/order.z2fVkqf8 && cat start.sh ns.sh trial.sh scenario.py reset.sh && stat -Lc '%s %y %z' router.img | cmp disk-before - && test ! -e qemu.pid && test ! -e ../qemu.pid && ! fuser -s router.img`。阅读 `doc/ikuai-3.7.14-l2tp-interface.md` 和 `doc/ikuai-3.7.14-loopback-review.md`。回环、浏览页和已归档的五轮无需重做。发现占用时先查清，勿重启或强停。
2. 尚可直接做一个不同于前四种顺序的有限无等待对照。建议用新私有目录及原盘临时快照，沿用正常管理脚本和无等待诊断服务，A/B/C 三线同批启用，只持续 A1 一个原 TCP 探测，尽早批停 B、C，减少此前等待 B1 和多次管理查询的时间。核对 A 有真实双向回显后再停其余两线。尽量在固件 A 接口同步抓包，核实三线同批时是否各用独立控制隧道，A 自己的所有 SA 是否确实消失、首次回包及新发成功请求是否晚于有效账号验证。此顺序是可选试验设计，可按实测调整。不要为得到目标结果人为拖延或撤下 SA，不得改写固件或生产源码。若无新证据直接报告边界，不无限重复已有组合。只有 A1 时不能照搬要求 A/B 两条 TCP 的旧提取器。管理页日志和计数不足以定位逐包解封，限于正常诊断能力。
3. 采集收尾、ACPI 退出及原盘复核后，将新增结果单独脱敏验证归档，保留既有下载副本，向用户报告实际结果及限制。若没有其他可验证途径即可结束。接续过程中不要因读取历史交接而自动再开线程。

## 关键约束与已排雷结论

- 保持隔离命名空间、原盘临时快照和正常管理页流程。不下载或改写原盘，不改宿主网络，生产 Go 代码不变。禁止发布原始日志、报文、凭据、配置、地址、SPI 数值、Cookie、原始摘要和固件。
- 固件接口的抓包丢弃计数未知。管理页 L2TP 零计数不能用来推断有无流量。回环 ACK 只确认代理收包。A58、A87 与其他独立轮次不可拼接。`accounts=0` 不能用作已认证账号的证明。共享 SA 不等于共享控制隧道。受控恢复与服务端共隧道构造测试分别见 `doc/ikuai-3.7.14-delete-recovery.md`、`doc/l2tp-shared-carrier.md`。
