# 爱快复测中的回环首包与离线浏览页验证

2026-12-27 UTC。[A87 固件抓包复核](ikuai-3.7.14-l2tp-interface.md)附带的普通 Go 回环测试曾有 3/20 次超时。本次在独立网络命名空间重现，**临时观测版 30 次中有 4 次超时。4 次首包都到达了服务端，当时设备仍在初始化，服务端按既有规则丢弃了尚未就绪时的包。** 本次仅调整测试代码。生产版本在设备就绪前的收包行为保持不变。

## 怎样判定原因

1. 客户端 `internal/l2tp/client.go` 的 `clientPPP.NetworkUp` 启动 TUN 读循环，并通知 `Handshake` 返回。服务端 `internal/l2tp/server_call.go` 的 `serverCallPPP.NetworkUp` 另起 goroutine 执行 `createDevice`。即使测试使用共享模拟 TUN，服务端也要等这个 goroutine 设置 `ready`。
2. 原测试在客户端握手返回后立即注入一个 IPv4 包，仅发送一次。临时观测版基于提交 `5cebfe9`，通过 Go 的 `-overlay` 在 `serverCall.dataFrame` 的原有锁内读取设备初始化、关闭和排空状态。原有 `ready` 判断和返回逻辑不变。没有人为延迟。
3. 第 12、16、19、21 次均在 `ready=false`、`creatingDevice=true`、`closed=false`、`draining=false` 时收到 20 字节 IPv4 首包，源地址与已分配地址一致。随后原测试分别报 `engine_test.go:124: client->server: timed out waiting for packet`。另 26 次正常通过，没有记录到该丢弃条件。此记录直接解释本轮 4 次超时。更早的 3 次没有同样的状态观测，无法逐次追认。
4. 受控固件 A87 发生在 86 次正常回显之后，回显端已经读到请求，响应也已到达虚拟 WAN。上述本地回环的建连初期上行现象不能解释这一固件下行异常。

## 测试改动与复验

- `internal/l2tp/engine_test.go` 新增 `waitForServerCallReady`，在客户端原有 5 秒建连期限内，按已分配地址找到会话并在锁内核对就绪状态。遇到关闭、排空或超过期限直接失败。就绪后仍只注入一个包，保留 3 秒收包期限、字节比较和六次续期的双向检查。退出时关闭两个模拟 TUN 的输入通道。
- `internal/l2tp/concurrent_engine_test.go` 在设备工厂报告账号和地址后，继续等待对应会话完成初始化再收发。
- `internal/l2tp/packet_device_test.go` 新增 `TestPacketAdmissionDuringDeviceSetup`，使用通道控制工厂完成时点。分别提交两个不同的包，核对初始化中未接收首包、就绪后收到新包。此测试不依赖调度速度来重现时间窗口。

使用 README 的构建标签，Linux ARM64、Go 1.27.5，普通模式关闭 cgo，竞态模式开启 cgo。先编译，再使用 `unshare --net` 分别在仅启用 lo 的新命名空间执行。

| 验证项目 | 普通模式 | 竞态模式 |
| --- | ---: | ---: |
| `go vet ./internal/l2tp` | 通过 | 通过 |
| `internal/l2tp` 整包测试 | 63 项及 2 个 fuzz 入口的种子通过 | 63 项及 2 个 fuzz 入口的种子通过 |
| `TestClientServerLoopback` | 50/50 | 50/50 |
| `TestClientServerLoopbackShaped` | 50/50 | 50/50 |
| `TestPacketAdmissionDuringDeviceSetup` | 50/50 | 50/50 |

本轮修正后无失败、跳过或竞态报告。整包和定向重复分开统计。未运行全仓测试或持续模糊测试。结果覆盖上述测试和调度样本，不能保证所有调度下永远成功。

## 离线浏览器验证

在无头 Chromium 中打开已交付的 `ikuai-3.7.14-l2tp-interface.html`，关闭浏览器网络访问。分别以 1440 × 960 和 390 × 844 视口核对五轮切换、A1/B1、跳转、末项按钮、A86 成功对照、A87 超时、9 份固件请求和超时后行数。两种宽度下页面整体无横向溢出，未收到页面脚本错误，也未发出外部网络请求。宽表可在自身区域横向滚动。两张截图均取自真实浏览器渲染，未做逐像素视觉验收。

## 证据包

本地 `bin/ikuai-3.7.14-loopback-review.zip` 含本说明、460 条脱敏顶层测试记录、临时观测生成脚本、复核脚本、浏览器检查程序和两张截图。解压后在包内运行以下命令。

~~~sh
sha256sum -c SHA256SUMS.txt
python3 -I verify.py
~~~

`trials.tsv` 的 `diag` 为原测试观测轮，`pending_at_drop` 仅在这一组采集，其他组的零表示未记录该观测。复核通过意味着记录符合各组实测结果，包括 4 次失败。在提交 `5cebfe9` 的独立副本根目录运行包中 `observe.py`，会在脚本旁生成临时文件和 `diag.json`，可供 `go test -overlay` 编译。复现比例受调度影响。浏览器检查使用 Playwright 1.66.1，已安装相应运行环境时可运行 `node browser.cjs /path/to/ikuai-3.7.14-l2tp-interface.html`，截图写到当前目录。原 A87 下载文件保持不变。
