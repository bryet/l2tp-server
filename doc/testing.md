# 隔离网络集成测试

以下命令覆盖完整拨号和真实 ICMP，需要 Linux、`unshare`、`ip`、创建网络命名空间的权限及客户端测试用的 `/dev/net/tun`。服务端仍使用内存设备。先在项目根目录使用 [README 构建命令](../README.md#编译与使用)中的 `tags` 赋值，再在同一个 shell 中执行：

```sh
(
  set -eu
  : "${tags:?请先设置 README 中的构建标签}"
  tmp=$(mktemp -d)
  trap 'rm -f -- "$tmp/runtime.test" "$tmp/l2tp.test"; rmdir -- "$tmp"' EXIT

  GOWORK=off go test -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -c -o "$tmp/runtime.test" ./internal/runtime
  GOWORK=off go test -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -c -o "$tmp/l2tp.test" ./l2tp

  unshare --net -- sh -ec '
    ip link set lo up
    ip link add l2tp-test0 type dummy
    ip addr add 192.0.2.10/24 dev l2tp-test0
    ip link set l2tp-test0 up
    ip route add default dev l2tp-test0
    SUI_L2TP_INTEGRATION=1 "$1/runtime.test" -test.v -test.count=1 -test.run "^TestL2TPFullPipeline$"
    SUI_L2TP_ICMP_INTEGRATION=1 "$1/l2tp.test" -test.v -test.count=1 -test.run "^TestSessionStackICMPRealPingPort$"
  ' sh "$tmp"
)
```

先编译测试二进制，再进入网络命名空间。若 `unshare` 失败，不要在宿主网络中直接启用完整拨号测试。

## 共享控制隧道切换

[同一控制隧道的双账号跨 peer 切换](l2tp-shared-carrier.md) 记录了两个 PPP 账号的重挑战、旧 SA 删除时序和逐线 TCP 回显。该测试使用临时副本与回环网络。固件实测范围见 [爱快 3.7.14 多拨验收](ikuai-3.7.14.md)。

[爱快 3.7.14 QEMU 持续复测](ikuai-3.7.14-qemu-retest.md)记录三线多拨、B 单独重拨和 4 次双端关联的 SA 删除。B 的旧 SA 删除后仍有备用承载，约 13 秒后另一 peer 通过原账号重挑战。该轮未失去全部承载。原始脱敏表见 `bin/ikuai-3.7.14-qemu-retest.zip`，删除时序及复核脚本见 `bin/ikuai-3.7.14-qemu-delete-audit.zip`。

[爱快 3.7.14 失去全部可用承载后的恢复](ikuai-3.7.14-sole-carrier.md)记录两次原 TCP 连接恢复。临时服务端主动撤下唯一 SA 后，新 peer 验证成功。爱快发出 Delete 后，同一 peer 先更新 SA，原连接在下一次跨 peer 验证前已恢复。

[爱快 3.7.14 主动删除唯一 SA 后由新 peer 接管](ikuai-3.7.14-delete-recovery.md)记录一次受控恢复和两次超时。临时服务端将主动续期推迟 15 秒后，A 的原 TCP 在新 peer 验证通过后恢复。另两轮中回显端在探测超时后才读到请求。脱敏表和复核脚本见 `bin/ikuai-3.7.14-delete-recovery.zip`。

[爱快 3.7.14 取消主动续期等待后的 TCP 超时](ikuai-3.7.14-renewal-control.md)与上轮 `delay25` 对照，保留对新 peer 首包的 25 秒等待。原 peer 在删除后约 714 毫秒登记新 SA，回显端在探测超时前 19.172 秒已读到请求，但探测端仍未收到对应回包。

[爱快 3.7.14 原 TCP 连接的回包路径](ikuai-3.7.14-tcp-path.md)记录两轮逐包复测。保留 P2 首包 25 秒等待时，A1 第 58 个请求的响应到达虚拟 WAN，虚拟 LAN 未见对应响应或 TCP 确认。取消人为等待后，旧 SA 删除时仍有备用承载，原连接继续回显。脱敏证据、离线浏览页和复核脚本见本地 `bin/ikuai-3.7.14-tcp-path.zip`。

[爱快 3.7.14 的 L2TP 虚拟接口与 TCP 回包](ikuai-3.7.14-l2tp-interface.md)记录 A87 受控轮和四轮无等待对照。超时前虚拟 WAN 看到 8 份响应和 3 份纯 ACK，固件 L2TP 接口未见对应下行，尚无法区分 ESP 解封与 L2TP 分派。四轮对照未采到 A 失去全部承载，五轮 17 次 PPP 上线各用独立控制隧道。脱敏表、离线浏览页和复核脚本见本地 `bin/ikuai-3.7.14-l2tp-interface.zip`。

[回环首包与离线浏览页复核](ikuai-3.7.14-loopback-review.md)记录了客户端握手结束与服务端设备就绪之间的时间差。调整测试同步后，普通与竞态模式各通过 150 次定向复测。A87 浏览页另经两种视口的 Chromium 离线检查。记录与截图见 `bin/ikuai-3.7.14-loopback-review.zip`。

[爱快 3.7.14 三线同批启用后的原 TCP 连接](ikuai-3.7.14-abc.md)记录了 A1 收到 4 次回显后批停 B、C 的无等待对照。原连接共完成 374 次正确回显。A187 的 5 份上行均早于新承载通过账号验证，回显端在验证后读到一次请求。探测期间未见实际 SA 删除，三次 PPP 上线各用独立隧道。逐请求浏览页与脱敏表见本地 `bin/ikuai-3.7.14-abc.zip`。

[爱快 3.7.14 复用 IPsec 承载时的原 TCP 连接恢复](ikuai-3.7.14-policy.md)记录了 A 复用 B 已建立的 IPsec 时，无人为等待下失去全部可用承载、经另一 peer 的既有 SA 验证后继续回显的时序。另一次同批启用 A、C 时，三线在唯一 SA 上各自建隧道。附旧 A87 超时期间同一出站 SA 上的控制消息复核。离线浏览页、脱敏表和复核脚本见本地 `bin/ikuai-3.7.14-policy.zip`。
