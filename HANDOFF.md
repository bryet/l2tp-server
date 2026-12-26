# l2tp-server 会话交接

2026-12-26，触发原因为**自动交接，达到 80 次模型调用**。交接时实测 79 次，最近一次请求共 154990 tokens，用量记录存在滞后，计入本次交接调用按 80 次处理。本地 main 交接前位于 d1a28ac。用户最新要求为“继续启动爱快虚拟机测试”。**爱快已实际启动，管理地址尚未配置成功。优先复用正在运行的隔离虚拟机，不能重复启动同一磁盘。**

## 当前总目标与验收标准

在独立 QEMU 虚拟机中继续爱快 3.7.14 的真实固件测试，先打通隔离 LAN 管理页与 WAN，再进行同一 WAN 多账号 L2TP 拨号、只断 B 重拨、跨 peer 切换和逐线原 TCP 连接验证，按可核对的双端记录判定旧 SA 删除与新 peer 验证的时序。

## 已完成改动清单

- 本轮仓库内只更新 `HANDOFF.md`。上一项任务已在 d1a28ac 提交共享控制隧道双账号服务端补测。上一份交接可用 `git show d1a28ac:HANDOFF.md` 查看。原固件报告为 `doc/ikuai-3.7.14.md` 和 `doc/ikuai-3.7.14-repeat.md`。此前的隔离服务端测试为 `doc/l2tp-shared-carrier.md`，不能算成这次固件实测。
- 上次 QEMU 镜像和虚拟磁盘已不存在。新建宿主临时目录 `/var/tmp/ikuai-reboot.YwF2MJ0Z`（记作 w，权限 0700）。从前次报告中的官方 HTTPS 地址重新下载 `router.img.gz`，与原报告 SHA-256 一致。新 `router.img` 是 4 GiB 独立稀疏虚拟磁盘，爱快已完成首次自动分区并重启进入控制台主菜单。此盘未配置此前的账号、分流或密码。
- 临时目录中的 `qemu/` 是本地解包的 QEMU 10.2.1、SeaBIOS 和依赖。`start.sh` 通过 TCG 模拟 x86_64、2 vCPU、4 GiB 内存和两块 e1000。`unshare --net -- bash start.sh` 创建隔离交换网络，两个子命名空间分别持有 LAN、WAN，通过 veth、网桥及 TAP 接入虚拟机。不经过宿主路由和物理接口。
- 上次核对主进程 PID 为 350916，runner 为 350864，LAN 为 350871，WAN 为 350889，旧工具运行会话号 48417。PID 文件位于 w，必须复核进程身份再使用。用户要求继续启动测试，交接时保持运行。跨会话是否保留进程未知。两个网络命名空间的保持进程为 12 小时 sleep。磁盘和工具均留在 w，没有加入仓库。
- `check.sh` 查看虚拟机和接口、从 LAN 请求管理页并保存屏幕。`screen.py` 通过本地 Unix monitor 截屏，可选参数按 QEMU 键名逐个发键。`console.sh` 对当前 screen.png 做中英文 OCR。`input.py` 无参数只截图识别，有参数时每个参数为一行文本，自动按回车，支持空格、点和斜杠。`ready.sh` 等待管理页。工具可直接在 w 内执行。不要用这些命令把凭据或原始配置输出到共享日志。

## 已运行验证与真实结果

- 固件 SHA-256 为 `237d937965823a768f228e949b07a62d05ff9fe61fe284da00d0223273ac5822`。`gzip -t`、原 ARM64 校验包 `sha256sum -c` 通过。最初 apt 包名误写导致 `Unable to locate package`，改为 `qemu-system-x86` 和 `seabios` 后解包成功。不要重跑初次的 download.sh，它会重新写入虚拟磁盘。
- `unshare --net`、TAP 和两个网桥正常。控制台显示 3.7.14 x64，OCR 将构建号前几个数字识别成了字母，后续用管理页核实 Build202408011011。控制台看到 eth0、eth1，eth0 已绑定 lan1，重复执行 `set lan1 eth0` 提示该网卡已绑定。虚拟机端 eth1 尚未配置。LAN 测试端为 `192.168.1.2/24`，WAN 测试端为 `192.0.2.1/24`。
- 主菜单 WEB 地址为空。到 22:49:56 UTC，`bash check.sh` 返回 `curl: (28) Connection timed out after 2001 milliseconds` 和 `LAN HTTP 000 bytes 0`，LAN 对 `192.168.1.1` 的 ping 为 4 发 0 收。该地址只是本轮拟给来宾 lan1 设置的管理地址。控制台仍在菜单 1 的网卡绑定提示符。未验证管理登录、WAN、拨号、回显或 SA 删除。本轮未改动生产代码，未重跑 Go 测试。

## 未完成事项与下一步第一条指令

1. 先核对进程和控制台。执行 `w=/var/tmp/ikuai-reboot.YwF2MJ0Z; cd "$w" && ps -p "$(cat qemu.pid)" -o pid,etime,comm && test "$(readlink /proc/$(cat qemu.pid)/cwd)" = "$w" && OMP_THREAD_LIMIT=1 python3 input.py`。随后阅读 w 中的 `start.sh`、`check.sh`、`screen.py`、`input.py`，核对 PID、工作目录和网卡。若 QEMU 已不存在，先确认没有进程使用此虚拟磁盘，再从 w 用 `unshare --net -- bash start.sh >vm-restart.log 2>&1` 在长时工具会话恢复，保留现有磁盘。无需再次下载或重新分区。
2. 从网卡绑定子菜单返回主菜单，再选 2 设置 LAN 地址。按实际控制台提示把 lan1 设为 `192.168.1.1/24`。上一次输入空行、q、exit 未确认返回，最后的 0 与之前未提交的按键连在一起，不能据此判断独立的 0 是否有效。先看最新屏幕再操作，必要时用正常来宾重启回到主菜单。`bash ready.sh` 核对 HTTP 和 ICMP。只从 `nsenter -t "$(cat lan.pid)" -n` 内访问管理页。将 eth1 配成隔离 WAN 到 192.0.2.1，按管理页正常流程初始化，使用独立测试凭据。
3. 在 WAN 命名空间内运行 `bin/accept-a1cb5b0f/l2tp-server-linux-arm64.tar.gz` 的原包，按 `doc/usage/l2tp.md` 和先前固件报告复测。优先寻找客户端管理日志能否按 SPI 关联删除事件。条件具备时完成两种 SA 删除时序，记录逐线 TCP 连接、回包和真实限制。未取到客户端事件时不能把服务器观察当成双端证据。

## 关键约束与已排雷结论

- 绝不在宿主网络直接拨号，不改宿主路由、防火墙或物理磁盘，不开放公网管理界面。在已验证身份的隔离命名空间内使用 nsenter。不要把临时凭据、配置、未脱敏日志、镜像、磁盘或编译产物提交到仓库。未推送、未触发 Actions、未创建 Release。
- 这里的 view_image 不可用，改用 w 中独立解包的 Tesseract，中英文 OCR 可能混淆 0/o、1/t。不要使用网卡解绑、恢复出厂或清除配置操作来代替设置管理地址。需保留逐账号所有权验证，`accounts=0` 不能计作已认证接管。
