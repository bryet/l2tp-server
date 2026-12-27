# l2tp-server

工作原理仍是 **IKEv1 / PSK → NAT-T ESP → L2TP → PPP / MS-CHAPv2 → 每会话 gVisor → sing-box 路由**。继续使用原来的地址池、源地址校验、用户路由标识、TCP/UDP/DNS 和有条件的 ICMP 转发；没有改用系统 TUN 或主机 NAT。

## 编译与使用

### 使用发布包

解压对应架构的 `l2tp-server-linux-<架构>.tar.gz`，进入解压出的目录。下例使用 Linux amd64。

```sh
tar -xzf l2tp-server-linux-amd64.tar.gz
cd l2tp-server-linux-amd64
./l2tp-server version
```

### 从源码构建

在 Linux 上使用 Go 1.27.5 或更新版本。在项目根目录执行以下命令。

```sh
tags='with_quic,with_grpc,with_utls,with_acme,with_gvisor,with_tailscale,with_openconnect,with_openvpn,badlinkname,tfogo_checklinkname0'
GOWORK=off go build -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -o bin/l2tp ./cmd/l2tp
./bin/l2tp -h
```

`with_gvisor` 启用实际的 L2TP 入站；`-checklinkname=0` 与上面的 `badlinkname`、`tfogo_checklinkname0` 配套。

### 配置与启动

将[示例配置](doc/usage/config.example.json)复制为当前目录下权限为 `0600` 的 `config.json`。在副本中替换服务器地址，填写留空的 PSK、用户名和密码，再按安装方式启动。

| 运行目录 | 启动命令 |
| --- | --- |
| 发布包解压出的目录 | `./l2tp-server -config config.json` |
| 源码根目录 | `./bin/l2tp -config config.json` |

[配置与运行说明](doc/usage/l2tp.md) · [凭据及权限](doc/security.md) · [来源与兼容补丁](doc/compatibility.md)

## 代码位置

| 目录 | 内容 |
| --- | --- |
| `cmd/l2tp/` | 服务入口、配置文件和进程信号 |
| `l2tp/` | VPN 服务接口、sing-box 入站、每会话内存设备、IPv4/ICMP 接入 |
| `dataplane/` | UDP 收发、地址池及协议库共用设备接口 |
| `internal/ikev1/`、`internal/esp/` | IKEv1 协商和 ESP；保留 s-ui-MG 的爱快兼容补丁 |
| `internal/l2tp/`、`internal/ppp/` | L2TP 控制、会话管理、PPP 认证与 IPCP |
| `internal/runtime/`、`internal/manager/` | sing-box 启停、DNS 和路由策略切换；不启动面板或 Web 服务 |
| `doc/` | 运行、配置和来源说明 |

## 测试

在源码根目录沿用上面的 `tags` 执行检查和测试。竞态检测需要启用 CGO 并安装 C 编译器。

```sh
skip='^(TestL2TPFullPipeline|TestSessionStackICMPRealPingPort|TestCloseUnblocksARealTUNRead)$'
GOWORK=off go vet -mod=readonly -tags "$tags" ./...
GOWORK=off go test -mod=readonly -tags "$tags" -ldflags '-checklinkname=0' -skip "$skip" ./...
GOWORK=off go test -mod=readonly -race -tags "$tags" -ldflags '-checklinkname=0' -skip "$skip" ./...
```

这些命令不需要真实 TUN。[完整拨号和 ICMP 测试](doc/testing.md)在一次性 Linux 网络命名空间中运行。实机兼容性仍需用目标系统或路由器验收。

[许可证](LICENSE) · [第三方声明](THIRD_PARTY_NOTICES)
