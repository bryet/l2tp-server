# 运行与配置

## 服务端

按 [README](../../README.md#编译与使用) 解压发布包或从源码构建。以 [config.example.json](config.example.json) 为模板，在运行目录创建权限为 `0600` 的 `config.json`。替换示例地址和凭据后，按安装方式启动。

- 在发布包解压出的目录运行 `./l2tp-server -config config.json`。
- 在源码根目录运行 `./bin/l2tp -config config.json`。

配置使用 sing-box 的运行 JSON，不读取 SQLite 或面板导出中的账号绑定。仅注册 `l2tp` 入站。出站、DNS、路由和 HTTP 客户端由 sing-box 处理。

| 入站字段 | 说明 |
| --- | --- |
| `type`、`tag` | `type` 固定为 `l2tp`；`tag` 用于区分入站和匹配路由规则。 |
| `listen`、`listen_port` | IPv4 绑定地址及 IKE UDP 端口；默认 `0.0.0.0:500`。固定的 NAT-T UDP/4500 不能用作 IKE 端口。 |
| `public_ip` | 客户端到达服务端时使用的具体 IPv4，参与 IKE 身份和流量选择。它不一定是本机绑定地址。 |
| `psk` | IKEv1 预共享密钥，不能为空。 |
| `pool` | 规范的私有 IPv4 `/16` 到 `/29` 地址池，默认 `10.20.0.0/24`。第一个可用地址作为网关和交给客户端的 DNS 地址。 |
| `users` | 至少配置一个 PPP 账号，否则启动失败。每项的 `name` 须唯一，按 UTF-8 编码占 1 到 256 字节。`password` 不能为空。 |

放行实际配置的 IKE UDP/500 端口及 UDP/4500；UDP/1701 仅在隧道内。不需安装 strongSwan、xl2tpd、pppd，不需给服务端配置系统 TUN、IP 转发或 NAT。

## 流量与 DNS

已通过 PPP 认证的会话使用独立 gVisor 栈；路由规则可以用 `auth_user` 匹配 PPP 用户名。示例将目的端口 53 的 TCP/UDP DNS 交给 sing-box DNS，其余流量从 `direct` 出站。更换出站时沿用 sing-box 的配置。如果启用 ICMP，实际匹配的出站也必须支持它，不会为到不了的目标伪造回包。不承载 IPv6。若路由器替 LAN 设备转发，进入隧道的源 IPv4 仍须是该 PPP 会话分配的地址。

## 爱快多拨与 SA 切换

同一设备或公网 IPv4 可以同时使用多个 PPP 账号；每条线保留独立的用户名、地址和网络栈。爱快可能先在旧 IPsec SA 上建立第二个 L2TP 隧道，再协商新 SA 并删除旧 SA。

服务端在旧 carrier 消失后保留最多 25 秒交接期。已认证的隧道必须在新 SA 上完成随机 MS-CHAPv2 重挑战（共享控制隧道中的所有已认证账号均需通过），才会切换并恢复业务；未认证会话重新完成 LCP/CHAP，不继承其他用户权限。客户端需要支持 PPP 网络阶段的 CHAP 重挑战。只知道共享 PSK、同一公网 IP 或 Tunnel ID 不足以接管会话。

交接日志为 `validating replacement carrier` 和 `replacement carrier verified`。验证失败、客户端不响应或超时则关闭该隧道，不会把业务发送给未经证明的 peer。此路径已有本地协议回归测试，目标爱快固件仍需实机验收。

## 重载和退出

- `SIGHUP` 重新读取同一配置文件。允许的 DNS、路由、出站和 HTTP 客户端策略变更不重建 IKE/L2TP/PPP 监听及其会话。现有业务连接是否保留取决于变更：仅 DNS 变更保留普通连接，路由变更会关闭现有业务连接，出站变更会关闭使用受影响出站的连接。
- 监听、地址池、PSK、账号或其他启动参数变更需重启；不支持的热更新会拒绝并保留旧策略。端点、证书提供器、NTP、持久缓存等限制沿用 s-ui-MG 的策略实现。
- `SIGINT` / `SIGTERM` 关闭监听及会话。监听异常退出时进程报告错误并退出；没有面板看门狗。如需重启策略，由自己的服务管理器配置。
