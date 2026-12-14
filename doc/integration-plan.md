# s-ui 接入 L2TP/IPsec：实施与升级维护计划

> 2026-12-14 更新。s-ui v1.6.11 工作树已完成 L2TP/IPsec 接入和本机自动化回归。**下次原版升级从第 10.4 节开始**，按第 10.5～10.7 节核对接入点，第 10.8 节导出和回放补丁，第 12 节提供全部 194 个路径。实机与部署验收范围见第 11.2 节。
>
> 目标为 s-ui 工作树，协议来源为其兄弟目录 `../l2tp-server`。除明确标注参考项目的路径外，面板路径从 s-ui 根目录起算。本文维护在 `l2tp-server/doc/integration-plan.md`，若同步到面板仓库，记录对应修订，避免两份计划独立演进。

## 使用顺序

| 任务 | 阅读和执行顺序 |
| --- | --- |
| 首次接入 | 第 1、2 节确认范围与快照，按第 3、4 节移植服务端。第 5 节验证多拨，第 6、7 节完成面板与订阅，第 8、9 节构建验收 |
| 原版更新 | 先按 10.4～10.8 保存上次已接入版，再按 10.1 比对新旧原版。按第 2.4、9.1 节核对来源与依赖，按第 12 节清点改动，执行 9.2 和 11.2 复测 |
| 验收与排障 | 第 4.4 节查运行状态，4.6 查保存与恢复，4.7 查撤销和交接，4.8 查路由计量，4.9 查看门狗。第 11 节只记录本次已核实的范围 |

## 1. 目标、范围与不可变约束

### 1.1 交付目标

在原版 s-ui 面板中新增 `l2tp` 入站，由同一个 s-ui 进程承载 L2TP/IPsec 服务，并支持：

- 面板配置监听 IPv4、IKE 端口、公网 IPv4、PSK、IPv4 地址池。
- 通过现有客户端系统分配 PPP 用户名和密码、绑定入站。
- 每个认证 PPP 会话独立分配 IP、网络栈和路由身份。
- TCP/UDP/DNS 经现有 sing-box 路由；ICMP 按出站能力和策略转发。
- 用户新增、停用、删除、改密、改名、流量耗尽、到期及手动断开。
- 同一爱快设备/公网 IP 的多个账号同时拨号，以及 SA 更新、删除、重拨。
- 面板启停、入站异常健康检查、资源回收和日志。
- 不支持的平台或构建方式明确报错，而不是假装监听成功。

### 1.2 架构与安全约束

协议链保留为：

`IKEv1/PSK → UDP/4500 上的 ESP → L2TP → PPP/MS-CHAPv2 → 每会话 gVisor → s-ui 路由与统计`

不得改成以下方案：

- 启动独立 l2tp-server 子进程绕过面板用户、路由和统计。
- 为服务端建立系统 TUN、主机 NAT，或自动修改防火墙。
- 按设备、公网 IP、NAT 端口将多个账号合并成一个用户。
- 仅因共享 PSK、IKE ID 或 Tunnel ID 相同，就允许继承已有 PPP 身份。
- 将 L2TP 伪装为 sing-box/Clash 标准出站，输出不能使用的订阅配置。
- 为兼容参考代码而降级目标项目 sing-box、sing-tun 等依赖。

第一阶段以 Linux + `with_gvisor` 为实际服务端支持范围，不承载 IPv6。默认 NAT-T 端口固定为 4500，裸 UDP/1701 不对公网监听。

## 2. 接入前基线与已知差异

| 项目 | s-ui v1.6.11 | 参考 l2tp-server |
| --- | --- | --- |
| Go 模块 | `github.com/alireza0/s-ui` | `example.com/l2tp-server` |
| go.mod 的 Go 版本 | 1.27.5 | 1.27.3 |
| sing-box | 1.14.9 | 1.14.4 |
| sing / sing-tun | 2026-12-06 / 2026-12-10 对应伪版本 | 2026-10-23 对应伪版本 |
| gvisor | `v0.0.0-20260727.0-sing-box-mod.1` | `v0.0.0-20260727.0-sing-box-mod.1` |
| x/crypto / x/net / x/sys | v0.61.0 / v0.65.0 / v0.51.0 | v0.58.0 / v0.62.0 / v0.49.0 |
| 运行对象 | 面板 + 数据库 + sing-box（原版未含 L2TP） | 独立配置文件 + 协议服务 |
| 用户变化 | 支持协议级 UpdateUsers / `usersession.Closer` | 参考 `l2tp/inbound.go` 仅含静态用户与基础踢人，缺热更新 |

以上是当前文件的记录，不是未来版本的固定要求。每次升级都重新核对实际 go.mod 和依赖 API。

### 2.1 参考实现可复用的部分

- IKE、ESP、L2TP、PPP、MS-CHAPv2、密码学与 UDP 数据面（含 `27336ec` 落地的单调 ESP nonce、认证后分配 IP、事件驱动 SA 维护、UDP 缓冲与包路径优化）。
- 入站 Options、协议日志桥接、异步内存设备、每会话网络栈、ICMP 接入。
- 准入控制、队列上限、关闭隔离期、入站与流级资源预算（`l2tp/limits.go`、`l2tp/flows.go`）和地址池。
- 爱快兼容补丁、SA 交接与认证加固（`internal/l2tp/{auth,carrier,server_control}.go`）及对应回归测试。

### 2.2 不应直接搬入的部分

- `cmd/l2tp` 独立入口和配置文件/SIGHUP 循环。
- `l2tp/opts.go` 的客户端选项注册、`l2tp/session.go` 客户端拨号实现，以及 `l2tp/server.go` / `l2tp/session.go` 中的 `init()` 及其对 `internal/client` 的注册依赖（`client.Register` / `RegisterServer` / `RegisterServerOpts`）。
- `internal/runtime`、`internal/manager`、`internal/client`：目标 s-ui 已有自己的 Core、Box、manager 和生命周期。
- 独立程序的构建/发布脚本、二进制文件及本地配置。
- 未被服务端依赖的客户端路由、DNS 修改、kill-switch、系统 TUN 功能。

### 2.3 参考代码仍需复核的事项

参考目录不是可不加审查地整体发布的 SDK：

- `l2tp/limits.go` 与 `l2tp/flows.go` 已实现会话/连接/每用户/UDP NAT/内存预算及 teardown 强制回收（含回归测试）；移植到 s-ui 时需保留并复核在用户改密、停用和入站重建路径上的完整释放。
- 参考 `l2tp/inbound.go` 尚未实现 `UpdateUsers([]User)`，且 `CloseUserSessions` 仅遍历初始 `i.options.Users`、无用户时直接报错；接入时必须补齐用户热更新、并发快照、空用户启停及已有 SA/PPP 协商竞态处理。
- 历史统计 tag 清理不能假定已完成。
- `internal/l2tp/auth.go` 负责认证限速，承载交接还依赖 `carrier.go`、`server_control.go` 和 PPP 证明，移植后仍需结合爱快实机固件验收多拨与 SA 交接场景。
- 本地协议回归和实际爱快固件验收是两件事，前者通过不等于后者通过。

### 2.4 本次审查的可复现基线

2026-12-14 读取两个工作树。s-ui 的 HEAD 为 `a103c8b322b27a9d1490d62a369bb78272ad70de`（前端已转为跟踪目录），l2tp-server 的 HEAD 为 `27336ecc6019d481bf0bdcf375a8f2c4005d43bc`。后者有未提交改动，尤其是 `l2tp/config_validate.go` 和对应测试尚未跟踪，`options.go`、`limits.go`、`server.go`、`internal/ikev1`、`internal/l2tp/server.go` 等也有工作树差异。只检出该提交或只保存 `git diff` 均会遗漏本次审查内容。

在 s-ui 根目录用 Bash 记录来源，后文同样假设两个项目为兄弟目录。下列摘要覆盖协议 Go 源码、测试及依赖清单，排除会随计划修订的文档、CLI 和二进制。本次结果为 `4aaff26add83f5e91449ce7d86cb96d33985fbd169c67f15c78056eb61773651`。

```bash
set -euo pipefail
SUI=$(pwd -P)
REF=$(cd ../l2tp-server && pwd -P)
OUT=$(mktemp -d)
for repo in "$SUI" "$REF"; do
  git -C "$repo" rev-parse HEAD
  git -C "$repo" status --short --untracked-files=all
done
(
  cd "$REF"
  find l2tp internal dataplane -type f -name '*.go' -print0 | LC_ALL=C sort -z | xargs -0 sha256sum
  sha256sum go.mod go.sum LICENSE
) > "$OUT/reference.sha256"
sha256sum "$OUT/reference.sha256"
printf '清单位置 %s\n' "$OUT"
```

首次接入前把清单对应的源文件、许可证与清单本身一起归档。记录选入文件与目标路径、删除的客户端部分、改写的导入、测试去向和补丁提交。每次升级重新生成并对比清单。清单只能验证内容，恢复源码需保留快照。另记两边的工作流、构建标签、Go 版本和前端锁文件变化。

### 2.5 接入前识别的差异与验收要求

| 接入前代码行为 | 不处理的影响 | 完成条件 |
| --- | --- | --- |
| 参考 `Options.validate → normalizeServerConfig`、`Inbound.Start` 都要求用户 | 新建空入站或删最后一人可能导致整个 Box 启动失败 | 拆分静态校验与实际监听校验，按 4.4 测试 |
| `UpdateInboundsUsers` 的保留名单仅按姓名，参考引擎只查静态 map | 同名改密可能继续使用旧 PPP | 引擎按账号版本撤销，覆盖认证中和交接中的 call |
| `ConfigService.Save` 和 `InboundService.Save` 在提交前操作 Core | 保存失败后运行态可能偏离数据库 | 第 4.6 节的提交、恢复、失败注入通过 |
| `SessionTracker.RoutedFlow` 返回 nil，参考 UDP 判定统一返回 `ActionAccept` | ICMP、DNS 的统计和实际解析路径容易误判 | 第 4.8 节逐条验证 |
| `createClient` 在合并历史配置前生成全套随机值 | 原本缺密码的老账号可能绕过复用规则 | 先检查原始持久化值，前后端用同一组样例 |
| `GetSingboxConfig` 与核心启动共用 `GetConfig`，变更记录保存请求数据 | 运行配置、审计副本、面板展示和订阅边界不同 | 第 7 节用独立测试值核对每个出口 |


## 3. 实际目录结构与升级边界

```text
core/protocol/l2tp/
  options.go                 面板可序列化配置
  inbound.go                 sing-box Adapter 和生命周期
  stub.go / stub_test.go     不支持平台或构建标签时的明确错误和测试
  config_validate.go         服务端静态参数归一化和校验
  device.go / icmp.go         每会话设备及转发
  limits.go / flows.go        入站级与流级资源预算及回收
  log.go                      协议日志桥接
  server.go                   协议服务构造与接口（去除 client 注册 init）
  dataplane/                 仅服务端依赖的数据面
  internal/
    ikev1/ esp/ l2tp/ ppp/
    cryptoutil/ mschap/ payload/ transform/ vlog/
    l2tp/users.go             认证版本、更新与撤销
    l2tp/panel_test.go        双用户面板端到端测试
  *_test.go
```

协议主体集中在一个目录。来源摘要放在 `server.go` 和本文第 2.4 节。实际补丁以第 10.4～10.8 节和第 12 节为准。不要在 sing-box 模块缓存中打补丁。

移植时将参考包导入改为目标模块下的真实路径，保留合法的 Go `internal` 可见性。先确定服务端依赖闭包，再删除不需要的客户端面；不能只改包名而漏掉隐含的 init 注册或依赖。

记录源码文件清单、校验和/提交号、相关测试和许可头；后续以差异对比更新协议目录，不覆盖整个 core。

### 3.1 逐层移植顺序

1. 从 `l2tp/options.go`、`config_validate.go`、`limits.go` 提取跨平台类型、常量和无副作用校验。`ServerConfig` 被校验器引用，若实际服务文件加了构建标签，公共配置类型仍须可编译。`defaultPort=500`、`nattPort=4500` 目前定义在要剔除的 `l2tp/session.go`，`defaultPool` 在 `server.go`。先移出这些常量。
2. `go list -deps` 显示当前 `./l2tp` 依赖 `dataplane` 及 `internal/{client,cryptoutil,esp,ikev1,l2tp,mschap,payload,ppp,transform,userdb,vlog}`。这是未裁剪的包级结果。去掉 `opts.go` 的 `RegisterClientOpts`、`session.go`、`server.go` 的 CLI 注册、`parseServerOptions`、`client.AbandonableServer` 断言和文件用户解析，复查 `client`、`userdb` 已退出生产依赖。
3. 保留 `internal/l2tp` 的服务端、控制隧道、call、SA、队列、超时和报文解析。`internal/l2tp/client.go` 还定义了引擎引用的 `tunIO`，需拆出共享声明，或同步移除服务端系统 TUN 分支。部分引擎测试用内部客户端模拟对端，按引用拆成测试辅助文件或保留在独立集成测试工程。`l2tp/l2tp_test.go` 同时包含拨号与服务端测试，按测试函数拆分。
4. 从 `dataplane` 保留地址池、准入、UDP PacketConn/批处理、平台相关收发、MTU/ICMP 和实际引用的整形等依赖。用编译和测试逐步裁剪。保留 IPv4 通配监听的 `udp4`、目的地址信息及原套接字回包，检查 `TestServerWildcardUsesIPv4AndRepliesOnObservedSocket`。面板构造路径强制提供 `PacketDeviceFactory`，缺失即返回错误，去掉 `OpenTUN` 回退。第二个 socket 失败时释放第一个。
5. 移入 `inbound.go`、`device.go`、`flows.go`、`icmp.go`、`log.go` 及对应测试。参考 `stub.go` 使用 `!linux || !with_gvisor`。真实 Inbound 与引用其字段的方法、测试保持相同构建条件。公共的 `core/inbound_users.go` 可按 `interface{ UpdateUsers([]l2tp.User) error }` 断言，避免非 Linux 直接引用不存在的具体类型。`usersession.Closer` 的编译期断言放真实实现侧。
6. 在目标根目录执行以下检查。`go list` 只证明导入关系，构建还需第 9 节的测试。对比 `go.mod/go.sum`，将直接使用的 gVisor 等依赖按实际导入归类，检查没有指向兄弟项目的本地 `replace` 或 `go.work` 依赖。

```bash
. ./build-tags.sh
tags=$(tags_for test)
GOWORK=off go list -mod=readonly -tags "$tags" -deps -f '{{.ImportPath}}' ./core/protocol/l2tp
GOWORK=off go list -mod=readonly -deps ./core/protocol/l2tp >/dev/null
rg -n 'example\.com/l2tp-server|RegisterClientOpts|RegisterServerOpts|OpenTUN' core/protocol/l2tp -g '*.go' || true
git diff -- go.mod go.sum
```

本次对照模块缓存，目标 sing-tun 的 `StackOptions` 增加了 `MemoryPressure` 回调。使用命名字段初始化并测默认行为，独立保留入站预算。目标 sing-box 的 `adapter/router.go` 与参考版本该文件无差异。以后按实际模块目录重新核对，尤其检查接口实现与调用顺序，不能只比较版本号。


## 4. 后端接入点

下表同时包括修改点和复用入口。第 10.6 节标明实际变更。未来升级按符号和职责搜索，行号可能变化。

| 文件/符号 | 接入工作 |
| --- | --- |
| `core/register.go: InboundRegistry` | 调用自定义 L2TP 注册方法 |
| `core/register_test.go: TestInboundRegistry` | 断言 l2tp Options 类型已注册 |
| `core/inbound_users.go: UpdateInboundUsers` | 识别 `*l2tp.Options` 并调用 UpdateUsers |
| `core/usersession/registry.go: Closer` | L2TP 实现协议级用户断开接口 |
| `core/main.go: UnhealthyInbounds` | 监听异常单独上报，配合 `service/server.go` 的状态展示 |
| `service/config.go: StartCore` | 核对与健康判断配合，异常不重复启动遗留监听 |
| `cronjob/checkCoreJob.go` | 验证现有看门狗能处理 L2TP 监听退出 |
| `service/inbounds.go: hasUser/fetchUsers/addUsers/initUsers` | 从 clients.config.l2tp 提取启用账号并注入入站 |
| `service/inbounds.go: UpdateInboundsUsers` | 用户变化尽量原地更新，不重启无关拨号 |
| `service/client.go: setConfigIdentity` | PPP 路由身份严格跟随 clients.name |
| `database/model/inbounds.go` | 复用 Options JSON，users 仍由账号系统生成 |
| `core/tracker_session.go` | 验证 TCP/UDP metadata.User 统计和连接断开 |
| `cronjob/depleteJob.go` | 验证到期/耗尽后断开 PPP，不能只关闭业务连接 |
| `util/outJson.go`、`sub/jsonService.go` 等 | 显式排除无效标准出站/订阅 |

### 4.1 注册、Options 与入站启停

以下为发给 sing-box 的运行配置示例，不是数据库中保存的原始入站 JSON：

```json
{
  "type": "l2tp",
  "tag": "l2tp-ipsec",
  "listen": "0.0.0.0",
  "listen_port": 500,
  "public_ip": "192.0.2.10",
  "psk": "<随机高熵PSK>",
  "pool": "10.20.0.0/24",
  "users": [{"name": "<clients.name>", "password": "<PPP用户密码>"}]
}
```

- 面板存储基础配置与客户端凭据；运行配置的 users 由启用且绑定的客户端生成。
- 后端校验具体 IPv4、公网身份地址、规范私有地址池（参考 /16～/29）、非空 PSK、用户名非空且唯一、密码非空。
- IKE 端口不能与 4500 冲突。启动前检查本网络命名空间内所有协议在 UDP/500 和 UDP/4500 的实际绑定，地址相同或任一为通配地址且端口相同即冲突；不同 L2TP 入站也不得冲突。不能用 SO_REUSEPORT 掩盖调度问题。
- 明确拒绝不支持的 TLS、transport、multiplex、detour 等字段，不能静默忽略。
- 无用户时可保持入站对象但不监听；首次增加用户应启动监听，最后一个用户删除应关闭协议会话和监听。恢复用户后可重新监听。
- Close 幂等，确保 UDP reader、定时器、队列、设备、栈和连接可回收。热编辑 PSK/监听/池属于入站重建，不伪装成原地更新。

### 4.2 用户热更新的正确语义

`UpdateUsers([]User)` 必须满足：

1. 先校验完整新用户表，再一次性发布，不产生半更新状态。
2. 协议 Auth 查询使用受保护的不可变快照或锁，禁止外部直接修改 map。
3. 删除、停用、改密、改名的用户必须断开旧 PPP 会话及业务连接；未变化的用户保留。
4. 清理 SA 交接中的凭据快照/证明，防止被删除用户通过旧挑战重新绑定。
5. 处理用户变更与 CHAP 成功之间的竞态；认证成功/NetworkUp 发布前再次核对账号版本，旧凭据不能在更新后创建可用会话。
6. 不持有面板/入站全局锁调用可能阻塞的设备 Close 或协议回调。
7. 添加用户不会重复 bind；禁用入站后用户刷新不能将其重新启用。
8. 单用户断开不移除共享 IPsec SA 或其他账号的 call。

现有 clients 不一定有 config.l2tp：实现显式的、可重复执行的凭据补齐流程。按后续确认的产品规则，L2TP 新建密码与 mixed/socks/http 等普通密码协议一致，默认是 10 位字母数字；已有客户端缺失 L2TP 密码时，优先复用已保存的普通协议密码，无可用密码才生成并持久化。不要在每次导出配置时临时生成，也不要覆盖、截断已有自定义 L2TP 密码。后端 API 与前端新增/批量新增/导入都应覆盖；具体优先顺序和重置边界见第 6.3 节。

这只统一凭据生成/补齐行为，不合并不同协议的认证状态、不同用户的会话或 IPsec SA。单协议编辑、单协议重置仍可形成独立密码，不能擅自同步修改其他协议。

### 4.3 流量、配额与健康

- 所有业务路由携带 Inbound、InboundType、User、Source、Destination，User 必须为数据库统一用户名。
- TCP/UDP 不通过包级 bypass 跳过现有 tracker。DNS/ICMP 的统计边界应明确，不虚称所有控制或 IPsec 字节都计入用户流量。
- 每会话验证源 IPv4 等于分配地址；地址复用不能继承前用户网络连接。
- 到期/流量耗尽须撤销账号并关闭 PPP；只关闭 TCP/UDP 后，客户端不能继续新建业务。
- HealthError 报告监听 worker 的意外退出。核心看门狗应先完整关闭失败实例再重建，避免端口与设备泄漏。
- 控制协议日志不记录 PSK/PPP 密码；拒绝和错误日志聚合限速。

### 4.4 配置、状态与监听所有权

**三种数据形态必须分开测试。** 以入站 ID 7、账号 alice 为例，4.1 是运行配置，数据库和 API 按下表转换。首期沿用原表，不增加独立用户库。

| 位置 | 字段和来源 | 校验与写回 |
| --- | --- | --- |
| `inbounds` | 固定列 `id/type/tag/enable`，`options` 存 `listen/listen_port/public_ip/psk/pool` 和可选 `limits` | `tls_id=0`，不写运行态 users、原生连接文本、派生出站。清除旧 `addrs/out_json`，往返保持有效 JSON |
| `clients` | `name=alice`、`inbounds=[7]`、`config.l2tp={"name":"alice","password":"<已保存值>"}` | 不复制 PSK。一个客户端绑定多个 L2TP 入站时共用该 PPP 身份，各入站 PSK 各自管理 |
| 列表与详情 | `GetAll` 的 `users` 为绑定用户名列表，`getById → MarshalFull` 返回指定入站详情 | 空绑定也返回 `users: []`，否则 `Clients.vue` 的绑定选项会消失。列表不加密钥，详情不回传其他账号密码 |
| Box | `GetConfig → GetAllConfig → MarshalJSON → addUsers` | 仅启用入站，按 ID 关联启用账号。生成 `[]User`，空数组可用，不能产生 `[null]`、空对象或重复用户名 |

- `Inbound.UnmarshalJSON` 先剥离 `tls/users`，其余未知键会进入 Options。保存时先核对原始请求，拒绝不支持的非空协议字段和正数 `tls_id`，杜绝手填用户绕开绑定。处理旧行时再次验证 Options 不含覆盖固定列的字段。对禁用、维护模式和核心停止时的保存使用相同静态校验。
- 参考 `normalizeServerConfig` 允许部分 IPv6 listen、具体地址时推导 public_ip、端口零回填 500。面板限定 IPv4，建议明确填写 `public_ip`，它是客户端访问地址和 IKE 身份，不能从 HTTP 主机名推导。拒绝通配公网身份、组播、映射地址和非法端口；缺省使用 500，表单显式填写 0 要报错。内网测试地址可以使用，生产核实公网映射。运行示例的 `192.0.2.10` 仅作占位。
- 地址池按参考要求为掩码对齐的私有 IPv4 /16 至 /29。`dataplane/pool.go` 保留网络号、首个主机网关、广播地址。默认网关 `10.20.0.1`，首个租约 `10.20.0.2`，/24 最多 253 个租约，/29 最多 5 个。检查与现网路由、其他池重叠的影响。
- 预检同一网络命名空间内启用入站的两个 UDP 绑定，编辑排除自身。地址相同或任一为 `0.0.0.0` 且端口相同即冲突。改 IKE 端口仍共享 4500。校验其他协议时区分 TCP/UDP 和双栈，最终以真实 bind 为准。无用户不长期占端口，首次加人仍可能失败。

| 状态或事件 | 操作 | 成功后断言 |
| --- | --- | --- |
| 禁用 | 保存配置和绑定，运行配置排除 | 无实例，用户更新也不重启 |
| 初始化 | 注册 `scope.Add(i.Close)`，保存 scope 上下文 | 未监听。`StartStatePostStart` 才允许启动 |
| 启用且空 | 通过静态配置与 limits 校验，跳过 `NewServer` | 实例存在、零 socket、健康。保留实际 `NewServer` 必须有用户的约束 |
| 空到非空 | 构建用户快照，创建服务，双绑定成功后开 worker | 只启动一次，失败清理部分资源并向调用者报错 |
| 非空到非空 | 比较账号版本、原地发布差异 | 保持 socket 和无变化的 call |
| 非空到空 | 撤销所有账号，标记本轮为主动停止，关闭该轮服务并等待退出 | 回到空闲，不能将整个 Inbound 标记为永久 closed |
| 基础字段、tag 或协议改变 | 旧实例按旧 tag 退出，新配置走 manager.Create | 旧地址可再绑定，旧会话及 tracker 已清理，失败按 4.6 恢复 |
| 移除或 Box 关闭 | 取消当前代、关闭 socket/栈和队列，等待任务退出 | 多次 Close 安全，之后 Start/Update 不可复活 |

热增删实际走 `core/endpoint.go → core/manager/inbound.go`，`Create` 在 Box 运行时调用 `scopes.startHot` 补走启动阶段，`Remove` 关闭组件 scope。用独立的生命周期串行机制处理 Start、Update、Close。每轮 worker 记录实例引用或递增代号、停止原因和完成通知。`runServer` 仅在当前代意外退出时写 `serveErr`，旧 worker 的延迟返回不得污染新一轮。等待 worker 时释放它退出需要的锁。新增测试替换移植后的 `TestEmptyInboundReportsStartupFailure` 预期，保留 `TestScopeCloseClosesInbound`。

### 4.5 持久化与账号补齐顺序

1. 新增 `service/l2tp.go`，把纯函数“从原始配置选取密码并写入统一姓名”与“在事务内持久化”分开。先读已保存的 L2TP 自定义值，再按 6.3 选取，后端随机回退用 `crypto/rand`。旧 API 未带 l2tp 时保留库中已有值。区分缺失、空、错误类型和损坏 JSON，后两类返回带客户端 ID 的错误，避免随机覆盖。不要整行覆盖流量、扩展协议字段或时间戳。
2. 首次升级在数据库迁移之后、首次生成运行配置之前执行幂等补齐，优先处理已有 L2TP 绑定的账号。其余老账号在首次绑定或正常保存时补齐。备份恢复、导入也进入该流程。按批记录扫描、更新、失败条数。重复执行应零变更，失败回滚该批。只读列表、导出、看门狗重试不得生成新值。
3. `ClientService.Save` 的 `new/edit/addbulk` 在姓名校验后规范化，再 `setConfigIdentity`，后者只改已经存在的 name/username。`editbulk` 的 `findInboundsChanges(..., true)` 会回填旧 Config/Links，必须先回填再补齐，再比较最终值。用旧、新绑定并集覆盖改名、启停和凭据变化，纯绑定变动使用差集。删除在写库前保留原入站 ID 集合。
4. 新入站初始选人经 `initUsers`，此时还没有新入站 ID。用同一份解析、去重的数字 ID 参数查询和补齐，包含暂时禁用的绑定账号。持久化后 `UpdateClientsOnInboundAdd` 写关联。若按 4.6 延后应用，提交后直接按新 ID 从库中重建用户表。编辑、导入、重启、批量关联均走同一读取规则。
5. `hasUser` 添加 l2tp，`fetchUsers` 为其读取真实 `clients.name` 与已保存密码，构造强类型数组并稳定排序。当前通用路径仅提取 `json_extract(config, "$.协议名")`，缺项不能当作合法用户。`enabledClientNames` 及运行快照使用一致的启用条件。校验 `GetAll`、`initUsers`、`addUsers` 和 `UpdateInboundsUsers` 得到预期身份。
6. 共享测试向量至少包括已有自定义密码、多候选冲突、只有 hysteria、全部为空、姓名缺失或不一致、仅批量改组、旧 API 省略协议、禁用后再启用。比较保存后读回、重启和重复导出的值。随机回退时只生成一次，前后端比较已保存结果。

### 4.6 事务与运行态一致性

接入前 `ConfigService.Save` 在 defer 中提交，提交错误只记录日志。clients 分支在提交前调用 `UpdateInboundsUsers`，inbounds 分支可能先删旧监听再建新监听，之后才 `tx.Save`、更新链接、写 `model.Changes`。任一步失败都可能造成库与运行态分离。单独修 `UpdateUsers` 无法保证一致性。

建议以**已提交数据库为准**，涉及 L2TP 的保存按以下顺序改造，并在 API 结果中区分保存失败与应用失败。

1. 事务内读取旧记录，校验静态配置、名称、绑定和冲突，完成补齐、关联、链接、脱敏变更记录。收集受影响 ID、旧 tag 和操作类型，不在事务内等待网络或生命周期锁。对于混合绑定记录区分已经由原路径处理的协议，避免执行两遍。
2. 显式检查 Commit 结果，失败向调用者返回错误并保持旧运行态。提交后推进 `LastUpdate`。在与 `lifecycleMu` 协调的串行区内按 ID 重读最新已提交状态，核对 Box 实例、旧 tag 与目标版本，处理并发改名和删除。锁顺序遵守 `service.lifecycleMu → Core.mu`，避免重复调用会自锁的公开启停函数。
3. 核心已停止或处于维护模式时仅持久化，下次启动从库读取。运行中只改用户走原地更新，基础配置变更才 Remove/Add。`UpdateInboundUsers` 识别 L2TP 后返回 `true, err`，空表也算已处理。实例丢失时重建并核实，禁止无声回退导致无关会话重拨。
4. 已提交但应用失败时明确返回“已保存，应用失败”、入站 tag 和脱敏原因。优先立即停用受影响的旧服务，特别是改密、停用、删除和到期。旧权限不能继续服务。记录待重试状态，按当前 DB 重试并在成功后清除。若入站根本没创建，遍历现有实例无法发现，需单独检查期望集合。维护状态阻止重试启动。
5. 若保留原版其他协议的提交前热更新，事务失败时按已提交数据恢复已触碰的实例。覆盖客户端同时绑定 L2TP 和原协议的失败情形。操作员撤回错误配置需重新提交上一次有效配置并确认端口和健康，禁止自动恢复已撤销账号。

故障注入至少覆盖第二个 UDP 绑定失败、写入 changes 失败、Commit 失败、更新多个入站中途失败、维护模式与保存并发、连续编辑同一入站。每次同时断言 API 结果、库中记录、实际 socket、旧会话和重试后的状态。

### 4.7 认证、改密与断开的实现边界

当前链路为 `internal/l2tp/server_call.go: CallUp` 注入 `Auth: s.auth` 和 `AssignIP: call.assignIP`，`internal/ppp/server.go: handleCHAP` 查密码、验证、分配地址、发送成功并排队回调 `Authenticated`。IPCP 完成后 `NetworkUp` 异步创建设备，`createDevice` 再发布 ready。`internal/l2tp/server.go: auth` 直接读 `cfg.Users`，`KickUserSessions` 遍历 `byIP`。这个索引覆盖已分配地址的 call，未分配地址的认证过程还需要单独的版本检查。

建议分以下步骤实现，先在引擎测试中验证，再接面板。

1. 对每个账号保存不可变的凭据记录和单调版本。未变化账号沿用记录，改名、改密、删除再添加即使恢复相同密码也分配新版本。每次发布全量快照前检查重复姓名、空字段和格式，复制输入，不把明文密码或版本关联信息写入日志。更新失败不得发布半张表。
2. 在引擎增加替换快照和枚举实际 call 的方法，由外层 Server 转发给 Inbound。让 CHAP 查询结果带本次认证引用，可通过每个 call 的认证回调或显式 token 传递。`assignIP` 在同一同步边界内核对引用与当前记录、分配租约并登记关联。若版本过期立即失败，不允许在 `Authenticated` 之后才首次检查。
3. 把快照切换和旧 call 失效放在同一临界区内。旧 call 先禁止收发、使在建的 `deviceGen` 过期，锁外再关闭设备和 PPP。保留已有锁顺序 `Server.mu → serverControl.mu → serverCall.mu`，不要持锁调用会重新加锁的 `drain` 或 PPP 回调。`NetworkUp`、异步工厂返回和交接提交再次核对当前引用，失效的设备立即 Close。新授权的同名 call 不得被延迟的旧清理误断。
4. `CloseUserSessions(keep)` 对当前活跃 call 做差集，空 keep 表示全撤销，不依赖已替换的 options 列表。`KickUserSessions(user)` 仅断开该用户当前会话，允许重新拨号。`StatsService.CloseUserSessions` 已先调 `CloseByUser` 再跨入站 Kick。单个入站取消绑定不应调用全局 `CloseByUser`。同名改密不会被 `CloseByInboundUsers(keep)` 捕获，必须由旧设备的流清理覆盖。
5. `drain` 当前对已分配地址保留 31 秒定时清理，`removeCall` 负责解绑、移除证明和释放地址。区分“立刻不可用”和“资源最终归还”，禁止按旧 IP 或姓名清理新租约。用测试屏障分别暂停在查密后、分配前、创建设备中和 carrier 提交前，触发改密、删除再添加和全量清空。放行屏障后断言旧版本不能 ready、同隧道另一用户持续传输、计数最终归位。

### 4.8 路由、统计和资源预算

| 路径 | 当前参考行为和目标 | 需要实际观察 |
| --- | --- | --- |
| 源地址 | `serverCall.dataFrame` 与 `sessionHandler.JudgeFlow` 双重核对分配地址。路由器后挂设备需在客户端侧转换为所分配的 PPP 源地址 | 不匹配的源地址不进路由。爱快测试同时检查路由器自身和 LAN 设备 |
| TCP/UDP | `NewConnectionEx/NewPacketConnectionEx → RouteConnectionEx/RoutePacketConnectionEx → SessionTracker.RoutedConnection/RoutedPacketConnection` | 两用户访问同一目标，规则按 User 选出站。查会话、上下行、入站和用户计数，关闭后无遗留 |
| DNS | 参考 IPCP 下发池网关。目标 sing-tun `stack_gvisor_udp.go` 只在 `ActionHijackDNS` 时调用 `NewDNSPacket`，当前参考 `JudgeFlow` 对 UDP 一律 Accept | 不能因有 `NewDNSPacket` 就认定可解析。优先沿用参考 `doc/usage/config.example.json` 的 sniff 与 hijack-dns 思路，在面板明确配置匹配该入站网关的 TCP/UDP DNS 路由并传入身份，避免静默改写全局策略。验证 TCP 回退、外部 DNS 按面板规则处理、会话结束取消请求。未配置路由时不得把网关请求无意发往内网 |
| ICMP | `judgeICMP → PreMatch`，仅适配可用的 IPv4 `tun.Port`，保留会话级 Return 包装及失败处理 | 实际可达才收到回复，拒绝、无能力出站和 AttachReturn 失败不伪造成功。当前 `RoutedFlow` 返回 nil，不能用 ping 证明面板流量计费 |
| 配额 | `cronjob/cronJob.go` 当前每 10 秒保存统计，每分钟运行 DepleteJob。`SaveStats` 按 name 更新上下行与在线时间。`DepleteClients` 先 Reset，再按正限额且 `up+down > volume` 或正到期值且 `expiry < now` 停用 | 使用原版严格比较，测相等与越界、延迟开始、周期重置、手动重置、重新启用。计量有周期延迟，PPP 已拨通也不代表有业务流量。验证 DB 已停用而刷新失败能重试 |

计量口径只承诺经过 tracker 的业务流量。单独记录 DNS 劫持、ICMP、IKE/ESP、PPP 控制包和加密开销。改名、删后同名重建时检查 `GetStats` 的待落库增量、`pendingStats` 和历史 tag，避免旧计数落到新用户。建议在身份替换前协调旧会话收尾与统计落库，失败保留原身份归属，不直接清空全局计数。

`l2tp/limits.go` 目前将零解释为使用默认值。建议保留可选 `limits` 的后端契约，首期五字段表单不新增调优控件，编辑时保留已有合法 limits。

| 字段 | 默认值 | 非零范围 |
| --- | ---: | --- |
| `sessions` | 128 | 1–4096，每入站 |
| `connections` | 4096 | 1–1048576，每入站 |
| `connections_per_user` | min(256, connections) | 1 至 connections，同用户跨会话累计 |
| `udp_nat_per_session` | 256 | 1–16384，传入 `StackOptions.UDPNATMax` 并在 reserveFlow 限制 |
| `memory_bytes` | 268435456 | 1048576–17179869184 |

每栈预留 1 MiB，每条流 256 KiB。默认预算下 128 栈同时占用后只剩 512 条流的预留空间，还会受每人上限、租约、隔离期影响。保留引擎自身的 `maxServerTunnels/maxServerCalls/maxCryptoPeers/maxSAsPerPeer` 和准入、握手队列限制。`buildSessionDevice` 失败、stack.Start 失败、路由回调、主动 Close、出站不回调、设备被撤销都应测试。`flowLease` 仅归还一次，`packetDevice` 的 Read 可被关闭唤醒，检查 PacketBuffer 引用、定时器、goroutine、FD 和地址池回落。

### 4.9 异常自恢复

- `CheckCoreJob.Run` 每 5 秒调 `StartCore`。当前 `IsRunning` 只看布尔量，`running` 另查实例非空。引入可选 `HealthError() error`，获取同一个 Box 的入站快照后在 Core 锁外检查，仅当前实例结果有效。区分空闲、维护、启动中、健康和监听异常。
- `startCoreLocked` 在维护检查后识别已存在但异常的实例。优先按受影响入站恢复，需重启 Box 时先 `stopCoreLocked`，等旧组件退出再 `GetConfig → Core.Start`。保留 TryLock、冷却及人工操作语义，避免递归获取 lifecycleMu。不能只改 IsRunning 为 false 就覆盖 `c.instance`。考虑 `running()` 拒绝异常 Box 时恢复操作仍有关闭入口。
- 用注入故障模拟 IKE/NAT-T reader 异常返回及 worker 无错误提前退出。观察错误只报告一次、旧端口释放、恢复后单实例、维护时不自动恢复。正常删最后一人、热删除、停机不报警。持续端口占用时检查退避、脱敏报错和人工修复后重试。


## 5. 爱快多拨专项设计与验收

必须覆盖三个不同模型，不能只用多个独立测试客户端代替：

1. 多个独立 IKE peer/SA，各自拥有独立 L2TP 隧道。
2. 一个 SA 承载多个 L2TP 隧道或一个控制隧道中的多个 PPP call。
3. 爱快先使用旧 SA 新建拨号，再建立新 SA，切换已有流量并删除旧 SA。

实现要求：

- 新 SA 建立不自动将所有同 IP 用户流量导向它。
- 已认证隧道切换前，在目标 SA 上完成新随机挑战，确认原 PPP 账号；共享控制隧道应覆盖所有当前认证 call。
- 未认证 call 重新协商，不继承用户身份。验证与账号快照发布必须防止竞态。
- 已验证授权只覆盖其证明的隧道、账号集合、目标 SA/受控续期代际；新增用户、改密或无关联新 SA 要重新证明。
- 删除旧 SA 只撤销相应密码状态；在有界交接期内允许已证明的新 carrier 维持原 IP、设备和用户名。
- 交接失败有明确超时与关闭；不会无限保留丢失 carrier 的隧道。
- 限制候选数、挑战速率、保留包数/字节和等待时间。未验证候选只收到挑战，不收到已有业务数据。
- 不因晚到旧包把首选 carrier 切回旧 SA。

实机验收：两账号、至少三账号；同设备同公网 IP；先后拨号/同时拨号；每条独立收发；单线断开、重拨、改密、到期；Quick Mode/Main Mode 更新；旧 SA 删除；持续经过多个续期周期。记录固件版本、配置、脱敏日志和结果，不存真实密码。

如目标固件不支持网络阶段 CHAP 重挑战，不允许直接放松所有权验证来换取“多拨成功”；另行设计可验证的完整 PPP 重认证流程并验收。

### 5.1 移植时保留的检查点

- `internal/l2tp/auth.go` 管理认证失败限速。承载切换主要在 `server_control.go`、`carrier.go` 和 `internal/ppp/carrier.go`。结合 `authRevision`、`authorizedPeers`、`provedPeers` 和 `pendingCarrier` 核对整个路径。改密或撤销时同步废弃旧证明、待交接缓存及其定时任务，提交候选时重新核对 call 实例和账号版本。
- 当前候选证明有效期 20 秒，`carrierGrace` 为 25 秒，候选最多为每个 call 暂存一份首包。核对超时前后、旧 SA 先删和新 SA 先到两种顺序。用可控时钟或同步点测试，禁止仅靠等待固定秒数判定。
- 保留 `internal/l2tp/{shared_call,carrier,concurrent_engine,remediation}_test.go` 和 `internal/ppp/carrier_test.go`。在 `TestIKuaiTwoLinesProveReplacementBeforeOldSADelete`、`TestIKuaiReplacementRejectsWrongAccountAndSurvivesEarlyDelete`、`TestCarrierProofCannotAuthorizeFutureCall` 基础上增加面板更新与交接同时发生的测试。

### 5.2 实机记录表

每轮建立 A/B 两条持续传输的线路，使用能区分账号的路由规则和测试目标，再加 C 测试新增。逐条记录固件、上游 NAT、拨号顺序、时间、匿名账号、租约、命中出站、上下行增量、断线时长和清理结果。

| 操作 | 核验点 |
| --- | --- |
| 先 A 后 B，交换次序，再同时拨 | 每条线路独立地址与出站，账号统计不串线，记录实际共享层级 |
| A 断开、重拨、改密、撤销绑定 | B 连续传输，旧 A 不再可用，重拨仅按当前授权 |
| 同一隧道新增 C，交接正在进行 | 旧证明不能覆盖 C，所有已认证账号各自验证 |
| 续期并删除旧 SA，重复多个周期 | 已验证线路保留身份，失败后有界退出，迟到包不逆转归属 |
| 全部停止再启动 | 无孤立设备、旧监听或残留活跃流，租约和资源最终恢复 |


## 6. 前端接入点与后续调整记录

本节保留既定的最终页面规范。第 10.7 节记录本次实际改动和沿用的原版入口。未来升级应按这里的最终行为重新接入，不恢复实施中曾添加、后来明确移除的控件。

### 6.1 文件与职责

| 当前文件 | 最终接入/维护工作 |
| --- | --- |
| `frontend/src/layouts/default/AppBar.vue` | 移除右上角“支持这个项目”/捐赠按钮；移除顶栏新版本提示，保留语言、主题和维护状态 |
| `frontend/src/types/inbounds.ts` | InTypes.L2TP、Options 类型、默认 IPv4/500/池；仅在 PSK 缺失时生成 32 位 PSK，保留已有值 |
| `frontend/src/components/protocols/L2tp.vue` | 第 6.2 节的三列布局；PSK 输入框内右侧刷新图标，无显隐图标和独立文字重置按钮 |
| `frontend/src/layouts/modals/Inbound.vue` | 类型菜单显示“L2TP/IPsec”；注册专用表单、用户绑定、切换默认值、保存校验和不重复的新增标签 |
| `frontend/src/types/clients.ts` | 普通协议共享密码的新建/全部重置、旧客户端缺失凭据补齐；单协议重置只改选定协议 |
| `service/l2tp.go` | 后端补齐与前端复用密码优先顺序一致，保存生成结果，保留自定义密码 |
| `frontend/src/layouts/modals/Client.vue` | 用户配置保持普通 `l2tp` / Password 行及原有重置交互；不显示额外原生连接卡片 |
| `frontend/src/views/Clients.vue` | 操作栏保留编辑、删除、二维码、按条件显示的统计；不添加“配置”快捷图标或 initialTab 参数 |
| `frontend/src/plugins/l2tpConnection.ts` | 只从当前用户的已保存凭据和绑定入站生成原生连接说明，不生成密码或伪订阅 URI |
| `frontend/src/layouts/modals/QrCode.vue` | 在“链接”标签保留 L2TP 入站标题和二维码；点击/键盘激活二维码复制，不增加警告块或文字复制按钮 |
| `frontend/src/locales/index.ts` | 未保存语言选择时默认 `zhHans`，已有 localStorage 选择优先 |
| `frontend/src/plugins/vuetify.ts` | Vuetify locale 默认同为 `zhHans`，与应用语言一致 |
| `frontend/index.html` | 初始 `lang="zh-Hans"`；运行后按用户实际语言更新文档语言 |
| `frontend/src/locales/*.ts` | 所有语言字段完整；移除已删除控件的无用提示，中文字段按第 6.2 节 |
| `frontend/src/components/DocLink.vue`、`frontend/src/plugins/docs.ts` | 不生成不存在的官方 L2TP 链接；无有效 URL 时不显示该链接 |
| 前端 factories/model-contract/connection 测试和 `service/l2tp_test.go` | 检查生成长度、共享密码、单协议重置、保留已有值、模型写回、绑定过滤及持久化 |

### 6.2 最终页面风格与交互

以下文字完整描述既定交互，无需依赖历史截图或其他项目目录。

- **顶栏**：没有“支持这个项目”按钮，没有“新版本”按钮，不删除语言/主题等无关入口。
- **用户操作栏**：编辑、删除、二维码、统计等原有图标；没有另加的“配置”快捷入口。配置仍通过编辑弹窗的“配置”标签访问。
- **用户配置标签**：协议名显示 `l2tp`，与 mixed/socks/http 等保持普通 Password 编辑行；不增加只读用户名行、原生连接信息卡片、显示凭据总开关或额外复制按钮。
- **二维码“链接”标签**：L2TP 入站标签（如 `l2tp-XXX (L2TP/IPsec)`）和二维码；不显示“二维码包含 VPN 密码和 PSK……”警告，不显示“复制 L2TP/IPsec 连接信息”文字按钮。仍可点击二维码、Enter/Space 激活来复制内容。
- **添加 L2TP 入站**：标题/说明和专用三列字段；第一行监听 IPv4、IKE 端口、服务器公网 IPv4，第二行 PSK、地址池。响应式布局沿用 `cols="12" / sm="6" / md="4"`。
- **PSK 控件**：默认显示文本，输入框内右侧使用 `mdi-refresh` 图标按钮替代眼睛图标。点击生成新的 **32 位字母数字 PSK**；没有“重置 PSK”可见文字和独立按钮行，保留重置 tooltip/aria-label。
- **语言**：默认简体中文，但不强制覆盖用户以前选定的英语或其他语言；应用 i18n、Vuetify 和 HTML 初始 lang 要一起核对。

入站表单继续使用 defineModel 写回父对象。类型切换恢复 `0.0.0.0:500` 和规范地址池，不继承通用 Listen 的 IPv6/TCP 字段、TLS、transport 等设置。编辑已有入站不重新随机化 PSK；只有缺失值初始化或明确点刷新才生成。新增标签使用非固定名称避免重复，但固定 UDP/4500 的实际绑定冲突仍由后端拒绝。

### 6.3 密码与 PSK 最终规则

**PSK：** 新建/缺失初始化和图标重置均生成 32 位字母数字，后端保留原有非空合法配置校验，不强制把已有 PSK 截断或改写。实施中曾改为 20 位，后来已明确恢复 32 位，升级时不得带回 20 位规则。

**PPP 密码：** 默认生成 10 位字母数字。按最终要求，L2TP 与使用普通密码的协议保持一致，而不是额外生成独立默认值：

1. 新客户端的 `randomConfigs()` 生成一次 `mixedPassword`，L2TP、mixed、socks、http、AnyTLS、Trojan、Naive、TUIC、Hysteria2 的 password 使用同一值；Hysteria 的 auth_str 也使用该值。
2. “重置 - 全部”的 `shuffleConfigs()` 生成一次共享普通密码并应用于上述字段。UUID、Snell userkey、Shadowsocks 及其不同长度密钥仍按各自算法生成，不能为了“一致”使用不符合协议要求的同一字符串。
3. 单协议重置只改选定协议；手动改密也不自动覆盖其他协议。已有自定义 L2TP 密码保留，不因打开弹窗、保存其他字段或导出配置而重置。
4. 旧客户端缺失/空 L2TP 密码时，前后端依次检查 mixed、socks、http、anytls、trojan、naive、hysteria2、tuic 的已保存非空字符串 password，再检查 hysteria.auth_str；无可用值才生成 10 位密码。
5. 前端补齐后须正常保存；后端补齐流程持久化同一值，不能在每次运行配置导出时产生新密码。`name` 最终跟随 clients.name，不改变其他协议已保存密码。

“与其他入站密码一致”是以上生成/补齐/全部重置的产品规则，不是强制回写全部历史密码，也不是所有协议认证材料都应相同。

### 6.4 原生二维码内容与数据隔离

`l2tpConnectionLinks()` 生成多行文本，包含协议说明、服务器公网 IPv4、实际 IKE 端口（默认500）、NAT-T 4500、仅在 IPsec 内的 L2TP 1701、PSK、统一用户名和当前已保存的 PPP 密码。没有 `l2tp://` 伪 URI，不注入标准代理订阅。

- 只显示该用户已绑定的 L2TP 入站；普通协议二维码保持不变。
- 无保存凭据、无公网地址/PSK时不生成原生二维码，不临时随机补密码。
- `loadInbounds([])` 的含义是“全部入站”，因此无绑定时不要发该请求，避免无意义的全量摘要查询。
- QR 弹窗保留加载代际控制；关闭或切换用户后丢弃过期响应、清除上一用户数据。
- 用户编辑弹窗保留必要的加载隔离，不为了显示已移除的连接卡片继续请求全部入站。
- 去掉警告文字不代表二维码不敏感。内容仍只能在受认证面板读取，不放进日志、公共页面或浏览器持久化存储。

### 6.5 后续修改过程与回归要求

以下为原计划保留的 2026-12-12 交互决策历史，供升级时核对。

1. 参照已审阅的界面补齐原生二维码/配置展示并移除顶栏支持按钮；期间曾新增配置快捷入口、连接信息卡片、警告和复制按钮。
2. 用户提供截图后，移除新增的配置快捷入口、额外配置卡片、QR 警告及文字复制按钮；恢复普通密码行及参考三列表单，默认语言改为简体中文，默认 PPP 密码改为10位。
3. PSK 曾改为20位并恢复独立重置按钮；随后恢复32位。
4. 最终改成 PSK 输入框右侧仅有刷新图标，删除显隐图标和独立“重置 PSK”文字按钮。
5. 最终统一 L2TP 与普通协议的新建/全部重置密码，并使前后端补齐规则一致，保留单协议重置和已有自定义值。

以后接入应以第 6.2～6.4 节为准，不把步骤1或步骤3的中间界面恢复回来。重点测试：

- 新建/重置 PSK 均为32位，打开已有配置不覆盖；刷新图标只改 PSK。
- 新建及全部重置普通密码一致，单协议重置不改其他协议，特殊算法协议保持正确格式。
- 旧客户端缺失凭据补齐前后端一致、持久化稳定，自定义密码不覆盖。
- 默认简体中文，已有语言选择仍有效；语言切换不改变凭据。
- 没有支持按钮/配置快捷图标/QR警告/文字复制按钮，二维码和原有订阅仍可用。
- 只读取绑定入站，弹窗关闭/用户切换不会显示过期凭据。

### 6.6 对照 v1.6.11 的具体修改顺序

1. `types/inbounds.ts` 同时维护 `InTypes`、接口、`InterfaceMap` 和联合类型、`defaultValues` 和 `generateSecrets`。将新建默认值放到工厂调用内，避免多个实例共享 PSK。当前 `InboundBasics` 继承完整 Listen，序列化 L2TP 时显式选择允许字段。
2. `Inbound.vue` 当前用 `Object.keys(inTypes)` 生成标题，单独映射 L2TP/IPsec 显示名。加入 `inboundWithUsers`，保留新建时的用户、组、全部选择。编辑沿用客户端侧绑定。隐藏通用 Listen，避免 `changeType` 继承 `::` 和随机端口。避免加入 `HasInData`、TLS 和复用选项。切换协议保留 id、编辑 tag 和 enable，清掉上一类型特有字段，验证保存后的实际请求。
3. `types/clients.ts` 当前 `createClient` 先铺开 `randomConfigs` 再覆盖已存配置。必须在合并前从原始数据选密码，否则缺 mixed 但有 socks 时会错误选中新生成的 mixed。`shuffleConfigs` 当前逐项生成，改成每次全部重置只生成一个普通密码。`Client.vue` 新建分支还单独创建 `clientConfig`，统一展示和提交的数据源。`ClientEditBulk.vue` 与批量新增分别验证既有值保持、每个新用户独立生成。
4. `store/modules/data.ts` 里 `loadInbounds([])` 省略 id，当前服务端会返回全部摘要。仅请求已绑定 ID 的详情，可先用摘要筛出 L2TP。`QrCode.vue` 当前只取 `loadClients(id)` 与 `client.links`。新增独立只读数组，逐项复核返回 ID、类型及用户归属，切换 id、隐藏、请求失败都清空；每个 await 后及 finally 都校验请求代号。禁止复用会补随机字段的 `createClient` 构造二维码。
5. `AppBar.vue` 的 `donate-btn` 和 `v-if="update"` 提示分开处理。按 6.2 去掉两处顶栏入口，保留维护状态和其他页面的更新功能。`locales/index.ts` 已映射 lang，只改未选择时的默认值，保留 fallbackLocale 和六种语言。
6. 扩展 `types/{clients,factories}.test.ts`、`components/model-contract.test.ts`。新增二维码生成和弹窗异步测试，模拟先打开 A 再打开 B 且 A 最后返回、空绑定、加载失败、双击刷新、已有自定义值、手机与桌面宽度。检查未绑定时调用次数为零，切换用户不残留文本、二维码或复制内容。


## 7. 订阅与连接信息边界

第一阶段明确不新增伪造的 `l2tp://` URI，也不声称 sing-box 或 Clash 支持对应出站。

- `util.FillOutJson` 对 L2TP 不生成标准 out_json；旧残留 out_json 应清理。
- JSON/Clash/链接订阅生成器显式过滤 L2TP，不能仅依赖 out_json 的长度判断。
- 客户端仍能正常获得其他已绑定协议的订阅。
- L2TP 原生客户端连接信息通过受认证面板的二维码“链接”标签展示，按账号生成；不恢复已经移除的额外用户配置卡片或文字复制按钮。如以后需要专用导出，先确定真实客户端格式与凭据访问控制，再单独实施。

### 7.1 从生成到导出的逐层核对

| 入口 | 落实方式 |
| --- | --- |
| `util/outJson.go` | 在通用解析前处理 l2tp，清空残留派生字段。`UpdateOutJsons` 和协议切换也应写回清空结果 |
| `util.InboundTypeWithLink`、`LinkGenerator` | 不加入白名单，生成器对 l2tp 返回空集合。`UpdateClientsOnInboundAdd` 和 `UpdateLinksByInboundChange` 会直接调用生成器，不能只修改白名单 |
| `clients.links` | 保留绑定 ID，删除与旧、新 tag 对应的本地派生链接，保留 external/sub 及无关本地项。检查入站改名、删除、TLS 修改和订阅前缀变化后的重建 |
| `sub/jsonService.go`、`sub/clashService.go` | 在共享读取与 `getOutbounds` 转换前按入站 Type 排除，测试有非空历史 out_json 的行。核对选择组、默认节点、标签列表无悬空引用 |
| `sub/subService.go` | `dropDisabledLinks` 同时查询禁用 tag 和所有 L2TP tag，过滤对应的旧 local 项，覆盖纯 L2TP、混合、外部订阅和 Happ 等包装格式 |
| `api/apiService.go` | `GetSingboxConfig` 导出的是含运行凭据的完整核心配置。保留受控管理导出，标明依赖定制内核，禁止复用到用户订阅。审查入站详情、客户端详情和数据库备份的权限 |
| `service/config.go` | `Save` 将脱敏副本写入 `model.Changes.Obj`，`GetChanges` 再过滤历史展示，覆盖单条与批量。历史数据库原文没有被批量改写。共享密码可能出现在其他协议字段，勿修改用于实际保存的数据。

验收时为入站使用唯一测试 PSK，给 L2TP 设置有别于其他协议的独立测试密码。检查原生 QR 正确，订阅解码结果、审计、日志、错误消息均不带这两个值。另测共享密码情形，其他协议自身合法的密码字段仍应正常工作。


## 8. 构建、部署与许可

- 原版 s-ui 的 `build-tags.sh` 统一维护了 `test`、`dev`、`release`、`windows`、`docker` 五种 profile，`BASE_TAGS` 已包含 `with_gvisor`；保持标签与 `ldflags_for`（含 `-checklinkname=0`）成对。
- 不支持平台使用 stub，类型仍可解析，创建实例时给出明确错误。前端与 API 应避免承诺该平台可运行。
- 不复制参考 go.mod 覆盖目标文件；只添加实际缺失的直接依赖并审查版本变化。
- 目标完整构建含 SQLite、可选 Cronet/Naive 等，不能照搬独立 l2tp-server 的 `CGO_ENABLED=0` 命令。
- 精简发布保持 `-s -w -trimpath`；具体 CGO、交叉编译器及链接参数跟随目标原版流水线。
- 前端编译产物必须进入 `web/html` 等实际 embed 位置；只更新 Vue 源码不等于面板发布已更新。
- 目标仓库已包含 `.github/workflows/test.yml`、`release.yml`、`docker.yml`，接入与升级时需逐一核对发布、Docker、Windows、开发与测试配置。
- 运行仅授权需要的权限。UDP/500 通常涉及低端口绑定权限；ICMP 权限另行确认。不要默认增加 CAP_NET_ADMIN。
- 核对 Docker/服务文件的 UDP/500、UDP/4500 暴露、非 root 绑定和优雅退出。不要开放公网 UDP/1701。
- 保留参考与第三方文件许可头、来源及修改记录，按适用许可证履行分发义务。

## 9. 分阶段实施顺序与验收门槛

### 阶段 A：固定来源和最小协议接入

- 固定参考源码快照/清单/校验和，记录原版 s-ui 基线。
- 建立隔离协议目录，迁移服务端依赖闭包和关键回归测试。
- 适配目标 sing-box/sing-tun API；注册 Options、平台 stub、日志和启停。
- 门槛：注册/解析测试、默认参数、非法配置、启动失败回收、关闭幂等。

### 阶段 B：面板用户与生命周期

- 接入 clients.config.l2tp、存储补齐、启用用户注入、用户热更新及协议级踢人。
- 纳入健康检查和看门狗；接入源地址校验、路由 metadata 和现有统计。
- 门槛：两用户独立地址/身份；单用户变化不伤及另一用户；改密/停用竞态不放行旧凭据。

### 阶段 C：前端与订阅边界

- 完成专用表单、用户绑定、密码生成/编辑、多语言和原生连接信息。
- 显式过滤不支持的订阅格式。
- 门槛：创建/编辑/切换协议/批量客户端/旧客户端补齐；不丢 PSK、不遗留 TLS，不生成无效出站。

### 阶段 D：资源与多拨验收

- 接入真实的栈、连接、每用户、UDP NAT 和内存预留预算；释放覆盖失败、超时、改密、关闭。
- 验证有界握手队列、控制队列、地址池和 SA 交接。
- 门槛：协议回归、-race、关闭/续期循环；实际爱快多拨与原生客户端兼容。
- 说明：预留预算不是 RSS 硬上限，生产另用 cgroup/容器内存限制，不能声称彻底杜绝 OOM。

### 阶段 E：发布

- 使用目标版本完整标签运行 Go 检查/测试及前端类型检查、测试、构建。
- 项目规定的真实网络/TUN 测试若跳过，逐项记录，不能写“所有测试通过”。
- 构建所需平台产物，核验架构、符号裁剪、校验和和嵌入前端版本。
- 门槛：普通代理功能未回归；实机日志与结果存档；备份和回滚路径可用。

### 9.1 可重复执行的验证命令

以下命令从 s-ui 根目录执行，使用与目标 CI 一致的 Go、CGO 工具链和 Node 环境。先在未接入版本留一份基线报告。第一组适合升级时提前验证依赖兼容性，只在临时目录替换 module 名，保留参考导入，未裁剪客户端。参考模块名和目录若已改变，先更新命令。真实网络测试单独执行。

```bash
set -euo pipefail
export GOWORK=off
. ./build-tags.sh
tags=$(tags_for test)
flags=$(ldflags_for test)
trial=$(mktemp -d)
sed '1s#github.com/alireza0/s-ui#example.com/l2tp-server#' go.mod > "$trial/go.mod"
cp go.sum "$trial/"
cp -R ../l2tp-server/{internal,l2tp,dataplane} "$trial/"
(
  cd "$trial"
  go test -mod=readonly -count=1 -tags "$tags" -ldflags "$flags" \
    -skip '^(TestL2TPFullPipeline|TestSessionStackICMPRealPingPort|TestCloseUnblocksARealTUNRead)$' \
    ./l2tp ./internal/l2tp ./internal/ppp ./internal/ikev1 ./internal/esp
)
```

第二组在当前源码工作树临时准备嵌入资源，并把最终二进制输出放在临时目录。`web/web.go` 使用 `//go:embed *`，运行时读取 `html/index.html` 与 `html/assets`。当前源码树没有现成的 `web/html`，需先准备产物。已有该目录时使用新的构建目录，避免旧资源混入。此处使用 test profile 验证，不代替正式发行流水线。

```bash
set -euo pipefail
export GOWORK=off
. ./build-tags.sh
tags=$(tags_for test)
flags=$(ldflags_for test)
out=$(mktemp -d)
go version
go env GOOS GOARCH CGO_ENABLED
node --version
npm --version
( cd frontend && npm ci && npm run lint && npm test && npm run build )
test ! -e web/html
mkdir web/html
cp -R frontend/dist/. web/html/
trap 'rm -rf web/html' EXIT
test -s web/html/index.html
test -d web/html/assets
git diff --check
go vet ./...
go vet -tags "$tags" ./...
go test -mod=readonly -count=1 ./core/protocol/l2tp
go test -mod=readonly -count=1 -tags "$tags" -ldflags "$flags" ./...
go test -mod=readonly -race -short -count=1 -tags "$tags" -ldflags "$flags" ./...
go build -mod=readonly -trimpath -tags "$tags" -ldflags "$flags" -o "$out/sui" main.go
go version -m "$out/sui"
sha256sum "$out/sui"
```

- 检查 `gofmt -l`、测试日志中的 SKIP 和无匹配测试。增加 Linux 无标签与非 Linux stub 测试，验证能解析、尝试创建时报明确错误。若有跨编译，按目标 CI 构建，在对应平台执行测试。不要将只编译计作运行通过。
- 在参考项目按 `doc/testing.md` 和 `.github/workflows/network-integration.yml` 执行隔离网络测试。`TestL2TPFullPipeline` 在 `internal/runtime`，不会自动进入 s-ui。面板已有独立的 `TestPanelL2TPFullPipeline`，使用临时 SQLite、真实 Core 和内存客户端完成拨号，见第 11.2 节。参考工程使用系统 TUN 的隔离测试仍单独执行。隔离条件不具备时记录跳过原因。
- `docker-compose.yml` 默认只映射 2095/2096，已保留两条 UDP 注释示例。桥接部署按实际 IKE 端口补 UDP 映射，例如 `500:500/udp`、`4500:4500/udp`。验证宿主无端口冲突、容器内本地绑定地址正确、外部映射与 public_ip 一致。分别验证服务重启、停止、容器重建和数据持久化。

### 9.2 接入后的测试清单

| 编号 | 起点与动作 | 通过标准 |
| --- | --- | --- |
| A1 | `core/register_test.go`、`inbound_defaults_test.go` 增加面板最小 JSON、带 limits、未知字段、重复用户名 | 注册表有 l2tp，按 Core 上下文解出正确类型。无效配置不占 socket |
| A2 | `core/hotreload_test.go` 覆盖冷启、热增、空表加人、清空再加、Remove 后 Stop | 无重复绑定，scope 与 worker 都退出，故障恢复后可重新监听 |
| B1 | `service/inbounds_enable_test.go` 与新增 `service/l2tp_test.go` 跑新旧两种数据库、混合绑定与批量操作 | users 来源唯一、禁用有效、补齐幂等、PSK 不变，普通协议仍能使用 |
| B2 | `service/config_lifecycle_test.go` 和维护模式测试叠加保存失败、并发刷新、监听意外退出 | 无死锁，事务与实际权限一致，维护模式保持停机 |
| B3 | 双用户 TCP、UDP、DNS、ICMP，按 `auth_user` 分流，查 tracker、统计和到期任务 | 逐项满足 4.7、4.8，旧会话不能继续开流，另一用户保持连接 |
| C1 | 工厂、表单、QR 测试，浏览器打开最终二进制中的页面 | 逐条满足 6.2 至 6.6，刷新后绑定与凭据保持 |
| C2 | `sub/disabled_inbound_test.go` 及 JSON/Clash/链接测试增加残留数据和混合绑定 | 符合 7.1，其他节点和外部链接数量正确 |
| D1 | 小池、小预算、慢工厂、并发改密与交接、重复关闭，分别跑普通测试与 race | 无竞态、卡死、串号或持续增长，耗尽后可回收再拨 |
| D2 | 隔离全链路、爱快实机、至少一类原生客户端 | 保存第 5 节记录，明确未覆盖的固件与平台 |
| E1 | 干净安装、带旧库升级、回退演练 | 版本、嵌入资源、统计、权限和普通协议均核对通过 |

每次发布记录目标提交、协议摘要、Go/Node 版本、构建 profile、系统和架构、测试编号、通过/失败/跳过、证据路径、例外及处理人。报告中不包含真实凭据、完整配置或用户数据库。


## 10. 每次原版 s-ui 升级的重接入流程

第一次复用本版时，先保护第 10.4 节中的未提交内容并执行第 10.8 节。下面步骤中的旧接入版可用该快照定位。

1. **备份与基线**：备份数据库、配置、旧产物和源码；记录新原版版本与协议快照。不要覆盖正在运行的文件后再测试。
2. **检查原生支持**：新版本若已有 L2TP/IPsec，先评估是否替代自定义实现；避免重复注册同一 type。
3. **按职责定位适配点**：搜索 InboundRegistry、UpdateInboundUsers、hasUser、addUsers、setConfigIdentity、IsRunning、用户断开接口及订阅过滤，不依赖本计划行号。
4. **重新检查依赖 API**：重点 adapter.Scope/StartStage、Router.Route*Ex、PreMatch、metadata.User、sing-tun StackOptions/Handler/Port/Return、gVisor PacketBuffer 引用及 endpoint 行为。
5. **合并隔离协议目录**：比较参考与已维护补丁，只带入需要的差异；不替换原版整个 core/runtime/manager。
6. **合并用户适配**：校验新增/禁用/改密、账号补齐、旧用户不会重新获得会话、并发快照生效。
7. **合并前端与订阅规则**：按第6节最终规范核对三列表单、32位PSK刷新图标、普通协议共享10位密码和单协议重置、中文默认、二维码绑定过滤及已移除控件；保留旧配置和自定义密码，过滤无效标准订阅。
8. **核对构建部署**：平台 stub、完整标签、CGO、端口、权限、前端 embed、许可、服务退出。
9. **回归与实机**：运行阶段 A～D 验收；再次验证爱快多拨，特别是固件与 sing-tun/gVisor 同时升级时。
10. **发布或回滚**：记录通过/失败/跳过项目。未通过门槛不替换生产；回滚时同时考虑数据库是否发生了不可逆变化。


### 10.1 用差异定位原版变更

保留三个版本点，分别为上次原版、上次已接入版、本次新原版。若同库可引用这些提交，在新分支先比较前两者找出本地功能补丁，再比较两次原版，最后检查新旧接入版行为。不同目录且无共同提交时，用 `git diff --no-index` 按目录比较，退出码 1 代表存在差异。单独记录上次与本次协议快照的变化，避免把升级原版和更新协议混成一次无法定位的改动。

```bash
# 先把三个变量指向本地可解析的提交或标签
: "${OLD_BASE:?}" "${OLD_INTEGRATED:?}" "${NEW_BASE:?}"
git diff --stat "$OLD_BASE" "$OLD_INTEGRATED"
git diff --name-status "$OLD_BASE" "$NEW_BASE" -- go.mod go.sum core service api database cronjob util sub frontend web .github build-tags.sh Dockerfile docker-compose.yml
git log --oneline "$OLD_BASE..$OLD_INTEGRATED" -- core/protocol/l2tp
rg -n 'InboundRegistry|AddInbound|RemoveInbound|startHot|UpdateInboundUsers|CloseInboundUserSessions|KickUserSessions|RoutedFlow' core
rg -n 'setConfigIdentity|findInboundsChanges|initUsers|fetchUsers|UpdateInboundsUsers|DepleteClients|startCoreLocked|GetSingboxConfig' service cronjob api
rg -n 'FillOutJson|InboundTypeWithLink|LinkGenerator|getOutbounds|dropDisabledLinks' util sub service
rg -n 'generateSecrets|inboundWithUsers|randomConfigs|shuffleConfigs|loadInbounds|loadClients|updateVisible|donate-btn' frontend/src
git ls-files --stage frontend | sed -n '1,5p'
```

检查前端是否又变回 gitlink（模式 160000）。若是，按该版本的前端仓库及锁定提交单独移植并更新引用。若搜索不到旧符号，从 API 调用者追到数据库、manager 和 UI 使用处，记录替代位置。升级检查表至少保留“旧位置、目标位置、行为差异、对应补丁、回归编号”五列。

建议拆分可独立检查的提交，按 `协议来源与裁剪 → 注册与生命周期 → 账号与撤销 → 统计及订阅 → 前端 → 构建与测试` 移植。每组附对应测试。先用上次已验收协议快照适配新原版，再单独更新协议来源。若上游已原生支持同名类型，先比较配置、热更新、会话归属和迁移格式，选择唯一实现，避免双注册。

### 10.2 上线与回滚演练

1. 备份变更前的二进制或镜像摘要、部署文件、数据库、配置、证书和构建记录。SQLite 用一致性备份或停止写入后备份并核对 WAL，恢复到隔离目录验证可读。记录原客户端数、启用数、绑定、流量和原有监听。
2. 在副本先跑原版迁移再做账号补齐。比较迁移前后名称、绑定及已有凭据是否保持，记录预期新增键。用测试端口或隔离网络启动，确认普通代理正常后只启用一个测试 L2TP 入站，逐步加人。观察至少一次统计与到期任务，以及第 5 节要求的续期。
3. 出现身份串用、撤销失效、持续监听失败、原协议回归或数据库异常时停止放量。若只影响 L2TP，先禁用相关入站并验证实际退出。若需整版回退，停止新进程，保存故障版本的数据库副本和脱敏日志，恢复已验证的旧产物与匹配的库、配置和部署文件。
4. 原版可能无法解析启用的自定义入站，不能直接让旧二进制接管未核对的新库。确认回退期间新增、停用、改密及配额变化已核对并重放，防止旧备份恢复已撤销授权。验证旧端口、用户绑定、普通代理及订阅，再恢复服务。记录回退耗时、数据差异和重试条件。

### 10.3 最小重接入清单

- [ ] 协议来源固定，许可和补丁清单完整。
- [ ] 静态配置、空用户启停、双端口冲突、事务失败和应用重试均有回归测试。
- [ ] 审计脱敏、旧 out_json 与本地链接清理、管理导出权限均已核对。
- [ ] Options/type/stub 注册一致。
- [ ] 用户生成、绑定、更新、停用、改密和踢人有效。
- [ ] 监听健康异常能被面板发现并完整恢复。
- [ ] TCP/UDP 路由和统计携带正确统一用户名。
- [ ] DNS/ICMP 统计与能力边界说明准确。
- [ ] 不生成伪标准 L2TP 订阅，QR弹窗只保留标题/二维码并正确过滤绑定。
- [ ] 顶栏无支持按钮和新版本提示、用户操作栏无新增配置快捷入口、无额外连接卡片/QR警告/文字复制按钮。
- [ ] L2TP表单三列布局，PSK初始化/刷新均32位，刷新图标替代显隐图标。
- [ ] 普通协议新建/全部重置共用10位密码，单协议重置和既有自定义值不受影响，前后端补齐一致。
- [ ] 默认简体中文，应用/Vuetify/HTML语言一致并保留用户已保存选择。
- [ ] 双账号/共享 SA/换 SA/删旧 SA/重拨/续期通过。
- [ ] 未验证 peer 不能继承已有用户流量。
- [ ] 有界资源限制实际生效，关闭后可回收。
- [ ] 前端产物已嵌入，目标架构/精简参数已核验。
- [ ] 无关原版功能未回归，实机结果和回滚备份齐全。

### 10.4 v1.6.11 实际改动总表

**升级先看这里。** 以第 2.4 节的面板基线 `a103c8b` 为起点，2026-12-14 接入并完成自动化复测后的工作树共涉及 **194 个路径，新增 155 个，修改 39 个，删除 0 个**。其中 80 个是 `_test.go` 或 `.test.ts`。第 10.5～10.7 节按职责说明每组文件，第 12 节列出可供脚本读取的全部路径。第 4、6、7、9 节同时列有设计要求和验收目标，不能据此推断列到的每个文件都改过或每个场景都已验证。

| 从 s-ui 根目录计 | 新增 A | 修改 M | 迁移方式 |
| --- | ---: | ---: | --- |
| `core/protocol/l2tp/` | 148 | 0 | 优先使用已接入版的完整目录，保留测试和平台文件。按第 10.5 节适配新版依赖 |
| `go.mod`、`app/`、`core/` 其余部分、`docker-compose.yml` | 0 | 7 | 按注册、启动、健康与部署职责合并 |
| `service/` | 4 | 5 | 账号、事务、监听恢复一起迁移 |
| `util/`、`sub/` | 0 | 5 | 同时处理派生字段、旧链接及标准订阅 |
| `frontend/` | 3 | 22 | 先模型和保存逻辑，再弹窗与列表，最后合并语言和顶栏定制 |
| 合计 | **155** | **39** | 协议目录外还有 **46** 个文件，漏掉它们会缺少面板集成 |

这里的 A 表示相对面板基线新增，包含从参考项目移入的代码。记录时这 155 个文件在面板仓库中仍为 `??`。**`a103c8b` 仅标识接入前版本。请保留完整工作树、包含新增文件的补丁或接入后的提交。** 只保存 `git diff HEAD`、只检出两个 HEAD 或只保存本文都不能还原接入后的源码。第 10.8 节给出从本次文件清单导出补丁的办法。

### 10.5 协议目录的来源与本地改造

本节路径相对 `core/protocol/l2tp/`。该目录共 76 个实现文件和 72 个 Go 测试文件。参考项目的 `l2tp/*.go` 映射到本目录根，`dataplane/`、`internal/` 保持各自相对路径。内部导入从 `example.com/l2tp-server/...` 改为 `github.com/alireza0/s-ui/core/protocol/l2tp/...`。新面板若更换模块名，按新 `go.mod` 改导入，包括测试中的面板包引用。

| 位置与文件数 | 保留内容与升级检查 |
| --- | --- |
| 根目录 18 | 注册、配置、入站、内存网络栈、限额、日志和对应测试，逐项见下表 |
| `dataplane/` 14 | 地址池、准入、MTU、ICMP、整形、批量收发和平台差异。保留 `pktconn_linux.go`、`pktconn_other.go` 与 race 构建条件 |
| `internal/l2tp/` 33 | 隧道、call、载体交接、用户撤销、队列及客户端模拟。这里有面板独有补丁 |
| `internal/ikev1/` 34、`internal/esp/` 6 | 密钥协商、NAT-T、重协商、加解密与重放保护 |
| `internal/ppp/` 15、`internal/mschap/` 3 | PPP 协商、认证及 IP 地址分配 |
| `internal/cryptoutil/` 12、`internal/payload/` 8、`internal/transform/` 2、`internal/vlog/` 3 | 加密辅助、报文、算法协商、日志。保留对应测试 |

**重新同步参考项目时的检查顺序**

1. 先将上次接入版与上次参考快照比较，统一导入前缀后识别本地差异。然后比较新旧参考快照，逐个合并冲突。仅升级 s-ui 时固定协议快照，暂不引入其他参考变动。
2. 对本次 148 个文件执行同路径、同文件名比较，替换导入前缀后有 128 个内容相同、15 个仍有差异、5 个在参考映射位置没有同名文件。差异含排版与导入顺序，不能把每个字节差异都当成业务补丁。
3. 不带入独立服务的 `cmd/`、`internal/runtime/`、`internal/client/`、`internal/userdb/`、系统 TUN 初始化、CLI 注册、独立配置文件和用户文件解析。参考 `l2tp/opts.go`、`session.go`、`l2tp_test.go`、`config_validate_test.go` 未以同名文件移入。参考专用测试需在参考工程保留。面板生产依赖不能指向兄弟目录。

| 相对路径 | 在已接入版中需要保留的行为 |
| --- | --- |
| `options.go`、`config_validate.go` | `Type`、`User`、`Options.Validate`、`RegisterInbound` 和 `normalizeServerConfig`。静态配置允许用户为空，校验 IPv4、公网地址字段、IKE 端口、私网池、用户重复和可选资源预算 |
| `server.go` | 记录来源摘要，定义常量、`ServerConfig`、`PacketDeviceFactory`。`NewServer` 真正监听时要求非空用户和设备工厂。先绑 IKE 再绑 4500，第二步失败释放第一步。保留 IPv4 通配回复测试 `server_udp_linux_test.go` |
| `inbound.go`、`stub.go`、`stub_test.go` | Linux 且 `with_gvisor` 时由 `StartStateInitialize` 登记关闭，`StartStatePostStart` 调 `apply`。最后一人退出释放监听，重新加人可再启动。`UpdateUsers`、`KickUserSessions`、`CloseUserSessions`、`HealthError` 都在 `inbound.go`。其他构建可解析配置，创建实例时给出明确错误 |
| `device.go`、`flows.go`、`icmp.go`、`limits.go`、`log.go` | 每个 PPP 会话独立内存设备，传递认证用户名，网关 DNS 在 Box 内处理。保留流量预算、关闭回收、ICMP 路由与面板日志。对应 `device_test.go`、`flows_test.go`、`icmp_test.go`、`limits_test.go`、`log_test.go` 及 `lifecycle_test.go` 验证身份、预算、关闭和迟到的退出事件 |
| `internal/l2tp/server.go`、`server_call.go`、`users.go` | 克隆用户表、等待两个 reader 退出、按账号保存版本。`lookupPassword` 记录认证时的版本，检查认证与分配阶段是否仍有效。`UpdateUsers` 对删除和改密的账号撤销旧 call，并清理交接证明，在锁外完成断开。保留 `users_test.go` 的同隧道其他会话验证 |
| `internal/l2tp/client_helper_test.go`、`panel_test.go` | 参考 `internal/l2tp/client.go` 的测试对端移到 `_test.go`，共享 `tunIO` 声明留在引擎 `server.go`。`panel_test.go` 使用外部测试包 `l2tp_test`，可调用引擎的测试客户端并导入真实面板，避免生产依赖环。不要给辅助客户端去掉测试后缀 |
| 其余需比对的文件 | `dataplane/admission.go`、`dataplane/pool.go`、`dataplane/shape_test.go`、`internal/l2tp/ike_queue.go`、`internal/l2tp/mtu.go`、`internal/l2tp/tunnel.go`。先排除排版和导入差异，再审查上游逻辑变化 |

### 10.6 面板后端、订阅与部署逐文件合并表

以下路径均从 s-ui 根目录起算。先合并注册，再合并服务层和订阅。M 行应保留原版新增的协议、参数和错误处理。A 行遇到同名实现需比较职责，避免同一入口执行两遍。

| 状态及文件 | 定位符号与合并内容 | 验收 |
| --- | --- | --- |
| M `go.mod` | `github.com/sagernet/gvisor`、`golang.org/x/sys` 从间接改为直接依赖，版本沿用面板。此次 `go.sum` 无变化 | A1、D1 |
| M `core/register.go` | `InboundRegistry` 中注册一次 `suiL2TP.RegisterInbound(registry)`，仅入站 | A1 |
| M `core/register_test.go` | 在 `TestInboundRegistry` 的 `OptionTypes()` 期望列表中加 `l2tp`。若新版改用类型表或生成器，检查运行时注册和测试两处 | A1 |
| M `core/inbound_users.go` | `UpdateInboundUsers` 识别 `*suiL2TP.Options`，通过接口调 `UpdateUsers([]suiL2TP.User) error`，传空表也返回已处理标记和实际错误 | A2、B1 |
| M `core/main.go` | 新增 `Core.UnhealthyInbounds`，先获取 Box，再遍历入站的可选 `HealthError` 并收集 tag。保留原有进程运行判断 | B2 |
| M `app/app.go` | `APP.Start` 在定时任务启动前调用 `service.BackfillL2TP`，覆盖数据库恢复后只走 Start 的情况。失败记录错误，保留面板修复入口 | B1、E1 |
| A `service/l2tp.go` | `selectPassword/ensureL2TPClient` 按 6.3 补齐，编辑漏传时找旧配置。`BackfillL2TP/backfillBound` 每批 200 行处理已绑定账号，包含禁用账号。`l2tpUsers` 只读启用账号，按 ID 排序，用 `clients.name` 覆盖身份。`validateL2TP/checkUDPBindings` 校验选项和双端口。`auditData` 递归去除 clients/inbounds 的敏感字段 | A1、B1、C2 |
| M `service/client.go` | `Save` 的 new、edit、addbulk 在规范身份前补齐，editbulk 在 `findInboundsChanges` 回填旧配置后补齐。`UpdateClientsOnInboundAdd` 和 `UpdateClientsOnInboundDelete` 只替换目标 tag 的 local 链接，保留同名外部项 | B1、C2 |
| M `service/inbounds.go` | `Save/save` 核对 ID、初始用户去重和存在性、UDP 冲突。新增绑定后同事务补齐。配置从或向 L2TP 切换、改名、删除均收集旧 tag 和 ID。`UpdateOutJsons` 清派生值。`GetAllConfig/hasUser/fetchUsers` 接入校验与用户生成。`UpdateInboundsUsers/refreshUsersLocked/updateUsersLocked` 处理原地刷新、断开和回退 | A2、B1、B2 |
| A `service/inbound_apply.go` | `inboundChange`、`pendingInbounds`、`applyFailed`、`nextInboundRetry` 与 `removeLive/applyChange/installInbound/recoverInbounds`。待重试表只存 ID 和 tag，恢复时重读已提交数据库。旧实例移除失败时停止 Core | B2 |
| M `service/config.go` | `ConfigService.Save` 在 clients/inbounds 保存前取得生命周期锁，检查提交结果，再刷新用户或应用 L2TP 变更。审计写入与 `GetChanges` 读取均脱敏。`startCoreLocked` 对运行中实例执行恢复，`restartCoreWithConfig()` 取得锁后重读配置，启动成功清重试状态 | B1、B2 |
| M `service/server.go` | `GetSingboxInfo` 联合 Box、`applyFailed` 与 `UnhealthyInbounds` 判断展示状态，防止监听已失效仍显示正常 | B2 |
| M `service/config_maintenance_test.go` | 跟随 `restartCoreWithConfig()` 无参数签名，继续验证维护期间拒绝重启 | B2 |
| A `service/l2tp_test.go` | 旧账号补齐幂等、禁用过滤、自定义密码、NAT-T 冲突、审计脱敏、事务回滚和维护保存 | B1、B2 |
| A `service/l2tp_integration_test.go` | `TestL2TPPanelListenerRecovery` 用临时 SQLite、真实 Core 和 `127.0.0.2` 验证端口占用时已保存但应用失败、释放、重试、禁用再启用、冷启和删除 | A2、B2 |
| M `util/outJson.go` | `FillOutJson` 对 L2TP 清空 `OutJson/Addrs` 并提前返回 | C2 |
| M `util/genLink.go` | `LinkGenerator` 对 L2TP 返回 nil，同时维持原链接白名单 | C2 |
| M `sub/jsonService.go` | `getData` 查询排除 L2TP，`getOutbounds` 再按类型过滤历史残留。该读取和转换路径也供 Clash 使用 | C2 |
| M `sub/subService.go` | `dropDisabledLinks` 同时过滤禁用入站和启用 L2TP 遗留的 local 链接，external 同名项仍返回 | C2 |
| M `sub/disabled_inbound_test.go` | `TestSubsSkipDisabledInbounds` 添加陈旧 out_json、同名 local 与 external 数据，核对混合订阅 | C2 |
| M `docker-compose.yml` | 只增加两条注释形式的 UDP 映射示例。部署时按实际 IKE 和 NAT-T 端口配置，默认未开放新宿主端口 | D2、E1 |

**三条需要跨文件核对的调用链**

- 冷启与恢复数据库按 `APP.Start → BackfillL2TP → StartCore → GetConfig → GetAllConfig → addUsers → fetchUsers → l2tpUsers` 排查。前两步在启动阶段，后续由核心启动流程触发。缺失凭据在写库阶段补齐，导出运行配置时不生成随机值。
- 添加、禁用、改密和到期按 `ConfigService.Save → ClientService.Save → Commit → refreshUsersLocked → UpdateInboundUsers → Inbound.UpdateUsers → Server.UpdateUsers` 检查。到期任务另从 `DepleteJob.Run → UpdateInboundsUsers` 进入。已持锁路径调用内部方法，防止重复获取 `lifecycleMu`。入站变更的延后应用由 `ConfigService.Save` 传入 `inboundChange` 触发，新增直接调用 `InboundService.Save` 的入口要单独审查。
- 故障按 `HealthError → UnhealthyInbounds → StartCore → recoverInbounds → installInbound` 排查。保存后应用失败也会进入待恢复表。若 API 返回 `saved, but failed to apply`，先查持久化结果与端口，再等待重试。重复提交 new 可能产生重复记录。维护期间不应自动启动。

### 10.7 前端逐文件合并表

本表全部路径相对 `frontend/`。本次前端由主仓库直接跟踪。新版若使用子模块，先在对应前端仓库完成这 25 个路径的映射、合并和测试，再更新主仓库引用。可选外观定制与账号或订阅规则分开合并，复现本次成品时两组都保留。

| 状态及文件 | 按新版组件或符号恢复的行为 |
| --- | --- |
| M `src/types/inbounds.ts` | 同时更新 `InTypes`、`L2TP` 接口、`InterfaceMap`、`defaultValues`、`generateSecrets`。默认 `0.0.0.0`、500、空 `public_ip`、`10.20.0.0/24`、`tls_id=0`，缺 PSK 时生成 32 位，保留已有 `limits` |
| A `src/components/protocols/L2tp.vue` | 五个专用字段、响应式三列、PSK 右侧刷新图标、`v-model:data` 双向编辑。组件文件大小写为 `L2tp.vue` |
| A `src/plugins/l2tpConnection.ts` | `validIPv4/validPrivatePool/validIKEPort` 供表单和保存共用，排除 4500 作为 IKE 端口。`l2tpConnectionLinks` 仅用现有凭据和实际绑定生成纯文本连接资料 |
| M `src/layouts/modals/Inbound.vue` | 选择器显示 L2TP/IPsec，注册专用表单，同时更新 `inboundWithUsers`、`NoListen`、`validate`、详情回填、类型切换和保存入口。防止重复显示通用监听字段、异步回填覆盖其他入站及丢失 enable |
| M `src/views/Inbounds.vue` | `clone` 对 L2TP 默认禁用并换新 PSK，保留 IKE 端口。随机改 IKE 端口仍可能冲突于固定 NAT-T 端口 |
| M `src/types/clients.ts` | `randomConfigs/shuffleConfigs/createClient` 一起合并。新增及全部重置时，每个账号的普通协议共用其自己的 10 位密码。旧数据先查已保存值，再补默认项，优先级与 `service/l2tp.go` 一致。保留特殊协议密钥和 UUID 生成规则 |
| M `src/layouts/modals/Client.vue` | 新增使用 `createClient` 的同一份 config。监听用户 ID 和可见性变化，用请求序号丢弃过期详情，加载中禁止提交 |
| M `src/layouts/modals/ClientAddBulk.vue` | 批量新增逐人使用 `createClient`，去掉重复传入 `randomConfigs` 的路径 |
| M `src/layouts/modals/QrCode.vue` | `load` 和 `nativeLinks` 按当前用户的绑定 ID 取入站详情，验证响应归属。切换或关闭清除旧内容，临时合并展示，点击或键盘复制。不得把原生资料回存到 `client.links` |
| M `src/store/modules/data.ts` | `api/save` 对 clients、inbounds、config 失败均重置 `lastLoad`，使下次轮询从数据库刷新，覆盖已提交但应用失败的情形 |
| M `src/plugins/docs.ts`、`src/components/DocLink.vue` | `inboundDoc` 对 l2tp 返回空，链接组件无 URL 时隐藏 |
| M `src/locales/en.ts`、`fa.ts`、`ru.ts`、`vi.ts`、`zhcn.ts`、`zhtw.ts` | 同一目录六套语言补 `l2tp` 字段。新版有更多语言时同步检查键名 |
| A `src/plugins/l2tpConnection.test.ts` | 验证共享密码和重置、已保存密码及 PSK 优先级、绑定过滤和链接不被修改 |
| M `src/components/model-contract.test.ts` | 将 `protocols/L2tp` 纳入模型绑定契约，验证表单修改能回传 |
| M `src/locales/index.ts`、`src/plugins/vuetify.ts`、`index.html` | 外观定制。无用户选择时默认 `zhHans`，初始 HTML 使用 `zh-Hans`，保留已保存语言 |
| M `src/plugins/utils.test.ts` | 默认简中输出单独断言，原有英文时间格式用例显式选择英语并还原。若新版更改默认语言，同步调整断言 |
| M `src/layouts/default/AppBar.vue` | 外观定制。移除捐赠按钮、更新提示和对应计算值。未删除后端更新服务 |

**本次没有改动但新版需要复核的入口**

- `core/usersession/registry.go`、`core/tracker_session.go`、`cronjob/checkCoreJob.go`、`cronjob/depleteJob.go` 继续承担用户断开、统计、监听巡检和到期处理。若新版调度或接口变了，追踪实际调用方，确认断开 PPP 和关闭业务连接都有效。
- `database/model/inbounds.go`、`database/model/model.go` 继续使用原有 JSON 列，无新增数据库表。`api/apiService.go` 继续使用原有管理接口。检查导出权限、详情中的凭据及 `users` 剥离顺序。`sub/clashService.go` 复用 JSON 订阅逻辑，若新版改为独立读取，应在独立路径复测过滤。
- `frontend/src/views/Clients.vue` 保留已有入口。未新增“配置”快捷按钮。`frontend/package.json`、`frontend/package-lock.json`、`build-tags.sh`、Dockerfile、CI 工作流以及 `go.sum` 都未修改。`frontend/dist`、`frontend/node_modules`、`web/html` 和二进制均为生成物，升级时重新构建。

### 10.8 从本次工作树导出可复核的补丁

以下命令只用于**复现 v1.6.11 的这份快照**。在仍保留本次接入内容且能解析基线提交的 s-ui 根目录执行。脚本从第 12 节提取路径，核对内容后分开导出已修改文件和新增文件，兼容新增文件仍未跟踪的情况。输出在临时目录，不操作主仓库暂存区。需 Bash、Git 和 GNU coreutils，路径均为本次清单中的普通文件。

```bash
set -euo pipefail
export LC_ALL=C
plan=../l2tp-server/doc/integration-plan.md
base=a103c8b322b27a9d1490d62a369bb78272ad70de
out=$(mktemp -d)
git rev-parse --verify "$base^{commit}" >/dev/null
sed -n '/^<!-- SUI-L2TP-1.6.11-BEGIN -->$/,/^<!-- SUI-L2TP-1.6.11-END -->$/p' "$plan" |
  awk '/^[AM] / {print $1, $2}' > "$out/status"
awk '$1=="A" {print $2}' "$out/status" > "$out/add"
awk '$1=="M" {print $2}' "$out/status" > "$out/edit"
sort -u "$out/add" "$out/edit" > "$out/paths"
test "$(wc -l < "$out/add")" -eq 155
test "$(wc -l < "$out/edit")" -eq 39
test "$(wc -l < "$out/paths")" -eq 194
xargs sha256sum < "$out/paths" > "$out/files.sha256"
echo "be5249121cc684289218d35c9f8998d8bf6847056b1b62c85b0f7b938aef22b3  $out/files.sha256" | sha256sum -c -
grep '^core/protocol/l2tp/' "$out/paths" | xargs sha256sum | sha256sum
mapfile -t edits < "$out/edit"
git diff --no-ext-diff --no-textconv --binary --full-index --src-prefix=a/ --dst-prefix=b/ "$base" -- "${edits[@]}" > "$out/edit.patch"
while IFS= read -r path; do
  git diff --no-index --no-ext-diff --no-textconv --binary --full-index --src-prefix=a/ --dst-prefix=b/ -- /dev/null "$path" || test "$?" -eq 1
done < "$out/add" > "$out/add.patch"
cat "$out/add.patch" "$out/edit.patch" > "$out/l2tp.patch"
test "$(git apply --numstat "$out/l2tp.patch" | wc -l)" -eq 194
mkdir "$out/replay"
git archive "$base" -- "${edits[@]}" | tar -xf - -C "$out/replay"
(
  cd "$out/replay"
  git apply --check "$out/l2tp.patch"
  git apply "$out/l2tp.patch"
  sha256sum -c "$out/files.sha256" > "$out/replay.log"
)
printf '补丁、清单及回放结果在 %s\n' "$out"
```

已在临时目录从 `a103c8b` 提取 39 个原文件，应用本节生成的补丁后，194 个文件均通过 SHA-256 核对。此结果只验证旧基线可重建，新原版仍需按下文检查冲突和行为。

协议目录摘要预期为 `e5815592ca9671c31be695242c4e69f61f95ca5a1a015c2ec6277626ddaf46d5`。摘要覆盖按字节序排列的相对路径及每个文件的 SHA-256，换行或路径改变都会改变结果。若不符，保留差异并查明是否有后续提交、遗漏文件或换行转换。确认形成新快照后单独记录其基线、清单和摘要。请把补丁、对应基线和清单归档到持久位置，临时目录随时可能清理。

**在新原版中的使用顺序**

1. 保留干净的新原版分支与原版测试结果。先按 10.1 核对三份代码及前端仓库结构。若旧接入版已提交，可用 `git diff --binary "$OLD_BASE" "$OLD_INTEGRATED"` 对照复核，排除非本功能改动。
2. 在新原版根目录以 `git apply --stat /实际路径/l2tp.patch` 查看影响面，再用 `git apply --check /实际路径/l2tp.patch` 试合并。该检查不写源码。若新版已有同名协议、路径改名或前端为子模块，先完成映射。不要直接覆盖整份新版文件。
3. 无冲突且功能仍适配时在独立升级分支应用补丁。有冲突时对照第 10.5～10.7 节及 `add.patch/edit.patch` 逐组移植。优先保证配置可解析和核心能启停，再接入热更新、订阅和 UI。重点复核新版增加的用户批量入口、恢复入口、路由统计与订阅出口。
4. 每个旧路径记录“新路径、入口符号、已合并或由上游替代、验证用例”。清单中的 194 是历史快照数，新版文件可以拆分或合并。执行 9.1、11.2 的复测，按 9.2 补实机项目。最后保存新原版和新接入版的提交号、协议来源、补丁及验收记录，以便下次三方比较。

## 11. 审查和测试结果

### 11.1 接入前的预检查记录

2026-12-14 在 Linux arm64、Go 1.27.5 下执行。本小节仅描述第 2.4 节接入前状态，接入后结果见 11.2。

| 核验对象 | 实际结果 |
| --- | --- |
| 目标 s-ui | `core`、`service` 的 6 个定向测试通过，见下方复跑命令。覆盖注册、启用标记、禁用过滤、往返和看门狗忙碌及冷却行为 |
| 参考项目原依赖 | `go list -deps` 核对 `./l2tp` 依赖，`go test` 对该包筛选 limits、config、budget、health、serve-exit 和 listen 相关测试通过 |
| 参考代码加目标依赖 | 第 9.1 节第一组临时副本验证中，沙箱内 UDP socket 创建被拒，获准重跑后五包均通过。保留原参考模块路径和未裁剪代码，未把协议注册到实际面板 |
| 当时未覆盖 | 接入后的完整回归、联调、部署及实机测试。实际进度见 11.2 |

```bash
. ./build-tags.sh
GOWORK=off go test -mod=readonly -count=1 -tags "$(tags_for test)" -ldflags "$(ldflags_for test)" \
  -run '^(TestInboundRegistry|TestSaveNewInboundKeepsEnableFlag|TestDisabledInboundIsLeftOutOfConfig|TestInboundEnableRoundTrip|TestStartCoreSkipsWhenBusy|TestCooldownHoldsOffTheWatchdog)$' \
  ./core ./service
```

### 11.2 v1.6.11 接入后自动化验收

2026-12-14，Linux arm64，Go 1.27.5，CGO 开启，`build-tags.sh` 的 test 配置，Node 26.15、npm 11.21。以下为第 10.4 节工作树上次执行的最终结果，测试数含子测试。新版需以新测试报告为准。

| 检查 | 最终结果和边界 |
| --- | --- |
| Go 普通测试 | 25 个有测试的包，1,158 项通过，0 项跳过。按协议包路径或测试名含 l2tp 统计，相关用例 407 项，已计入总数 |
| Go `-race -short` | 1,140 项通过，18 项跳过，未报告竞态。跳过项在普通模式通过，含 4 项协议分配量测试 |
| 兼容与静态检查 | 无标签 `./core/protocol/l2tp` 6 项通过，含 `TestUnsupportedBuildRejectsL2TPAtCreation`。默认和 test 标签 `go vet ./...`、格式及差异检查通过 |
| 前端 | ESLint 无警告或错误，Vitest 8 个文件 158 项通过，`vue-tsc` 与 Vite 构建通过。默认中文变化曾使 6 个英文断言失败，保留显式语言和还原逻辑 |
| 测试构建 | `-trimpath` 的 Linux arm64 测试二进制构建成功，12 个前端文件逐个核对嵌入内容。该次二进制 SHA-256 为 `5067578367d5776e7beafdc28a41c09fa84536f6a12ddffdaed954d4f1ce1a16`，不作为其他版本产物的期望值 |
| 双用户端到端 | `TestPanelL2TPFullPipeline` 通过。临时 SQLite、真实 Core、回环 IKE/IPsec、两个隔离的客户端网络栈。核对独立分配地址、按 auth_user 分流、TCP/UDP 回显及双向字节、网关 DNS 预设应答、改密撤销与新密码重拨、到期任务及另一用户连接连续性 |
| 监听与 ICMP | `TestL2TPPanelListenerRecovery` 和 `TestSessionStackICMPRealPingPort` 通过。后者经测试路由把实际 ping 限定在本机，单独验证 ICMP，并未通过上述双用户隧道测公网 ping |

定向复测三项连续通过三轮。一次全量普通测试曾在收到 UDP 回包的瞬间读到上传计数为零。新版保留 `panel_test.go` 中最长 2 秒轮询和精确字节数断言，超时仍须排查计量路径。禁止以仅收到了回包代替流量归属校验。

在第 9.1 节准备好前端嵌入文件和构建参数后，Linux 环境有本地 ICMP 权限时可执行以下定向复测。需要 `127.0.0.1` 和 `127.0.0.2` 的 UDP 4500 可用。检查输出中三项均有 PASS，端口占用导致的 SKIP 应记录原因。要复现上表全量数字，在第 9.1 节带标签的普通及竞态测试命令前同样设置 `SUI_L2TP_ICMP_INTEGRATION=1`。

```bash
. ./build-tags.sh
GOWORK=off SUI_L2TP_ICMP_INTEGRATION=1 go test -mod=readonly -count=1 -v -timeout 90s \
  -tags "$(tags_for test)" -ldflags "$(ldflags_for test)" \
  -run '^Test(PanelL2TPFullPipeline|L2TPPanelListenerRecovery|SessionStackICMPRealPingPort)$' \
  ./core/protocol/l2tp ./core/protocol/l2tp/internal/l2tp ./service
```

**待独立验收**。本次无 `/dev/net/tun`，测试客户端使用内存网络栈。第 5 节爱快固件多拨、原生客户端、跨主机公网 NAT、容器部署、真实浏览器交互、非 Linux 平台、生产升级和回滚演练均未据此确认。第 9.2 节为验收目标清单，自动化结果不代表全部发布条件已满足。

## 12. v1.6.11 接入文件清单

以下为从 s-ui 根目录起算的 194 个路径。首列 A 表示新增，M 表示修改。标记之间的文本供第 10.8 节使用，保留本版记录，后续版本另列差异。先列修改文件，再列新增文件，各组按路径排序。

<!-- SUI-L2TP-1.6.11-BEGIN -->
```text
M app/app.go
M core/inbound_users.go
M core/main.go
M core/register.go
M core/register_test.go
M docker-compose.yml
M frontend/index.html
M frontend/src/components/DocLink.vue
M frontend/src/components/model-contract.test.ts
M frontend/src/layouts/default/AppBar.vue
M frontend/src/layouts/modals/Client.vue
M frontend/src/layouts/modals/ClientAddBulk.vue
M frontend/src/layouts/modals/Inbound.vue
M frontend/src/layouts/modals/QrCode.vue
M frontend/src/locales/en.ts
M frontend/src/locales/fa.ts
M frontend/src/locales/index.ts
M frontend/src/locales/ru.ts
M frontend/src/locales/vi.ts
M frontend/src/locales/zhcn.ts
M frontend/src/locales/zhtw.ts
M frontend/src/plugins/docs.ts
M frontend/src/plugins/utils.test.ts
M frontend/src/plugins/vuetify.ts
M frontend/src/store/modules/data.ts
M frontend/src/types/clients.ts
M frontend/src/types/inbounds.ts
M frontend/src/views/Inbounds.vue
M go.mod
M service/client.go
M service/config.go
M service/config_maintenance_test.go
M service/inbounds.go
M service/server.go
M sub/disabled_inbound_test.go
M sub/jsonService.go
M sub/subService.go
M util/genLink.go
M util/outJson.go
A core/protocol/l2tp/config_validate.go
A core/protocol/l2tp/dataplane/admission.go
A core/protocol/l2tp/dataplane/admission_test.go
A core/protocol/l2tp/dataplane/icmp.go
A core/protocol/l2tp/dataplane/icmp6.go
A core/protocol/l2tp/dataplane/mtu.go
A core/protocol/l2tp/dataplane/pktconn_linux.go
A core/protocol/l2tp/dataplane/pktconn_other.go
A core/protocol/l2tp/dataplane/pktconn_test.go
A core/protocol/l2tp/dataplane/pool.go
A core/protocol/l2tp/dataplane/pool_test.go
A core/protocol/l2tp/dataplane/race_off_test.go
A core/protocol/l2tp/dataplane/race_on_test.go
A core/protocol/l2tp/dataplane/shape.go
A core/protocol/l2tp/dataplane/shape_test.go
A core/protocol/l2tp/device.go
A core/protocol/l2tp/device_test.go
A core/protocol/l2tp/flows.go
A core/protocol/l2tp/flows_test.go
A core/protocol/l2tp/icmp.go
A core/protocol/l2tp/icmp_test.go
A core/protocol/l2tp/inbound.go
A core/protocol/l2tp/internal/cryptoutil/aead.go
A core/protocol/l2tp/internal/cryptoutil/aead_test.go
A core/protocol/l2tp/internal/cryptoutil/bench_test.go
A core/protocol/l2tp/internal/cryptoutil/cipher.go
A core/protocol/l2tp/internal/cryptoutil/cryptoutil_test.go
A core/protocol/l2tp/internal/cryptoutil/dh.go
A core/protocol/l2tp/internal/cryptoutil/espcrypt.go
A core/protocol/l2tp/internal/cryptoutil/espcrypt_test.go
A core/protocol/l2tp/internal/cryptoutil/modp.go
A core/protocol/l2tp/internal/cryptoutil/modp3072_test.go
A core/protocol/l2tp/internal/cryptoutil/prf.go
A core/protocol/l2tp/internal/cryptoutil/secret.go
A core/protocol/l2tp/internal/esp/bench_test.go
A core/protocol/l2tp/internal/esp/esp.go
A core/protocol/l2tp/internal/esp/esp_test.go
A core/protocol/l2tp/internal/esp/lifecycle_test.go
A core/protocol/l2tp/internal/esp/race_off_test.go
A core/protocol/l2tp/internal/esp/race_on_test.go
A core/protocol/l2tp/internal/ikev1/aggressive.go
A core/protocol/l2tp/internal/ikev1/aggressive_test.go
A core/protocol/l2tp/internal/ikev1/bench_test.go
A core/protocol/l2tp/internal/ikev1/const.go
A core/protocol/l2tp/internal/ikev1/crypto.go
A core/protocol/l2tp/internal/ikev1/diagnostics.go
A core/protocol/l2tp/internal/ikev1/diagnostics_test.go
A core/protocol/l2tp/internal/ikev1/dpd.go
A core/protocol/l2tp/internal/ikev1/dpd_test.go
A core/protocol/l2tp/internal/ikev1/exchange.go
A core/protocol/l2tp/internal/ikev1/fuzz_test.go
A core/protocol/l2tp/internal/ikev1/helpers.go
A core/protocol/l2tp/internal/ikev1/id.go
A core/protocol/l2tp/internal/ikev1/ikuai.go
A core/protocol/l2tp/internal/ikev1/ikuai_test.go
A core/protocol/l2tp/internal/ikev1/keymat.go
A core/protocol/l2tp/internal/ikev1/lifecycle.go
A core/protocol/l2tp/internal/ikev1/lifecycle_test.go
A core/protocol/l2tp/internal/ikev1/long_lived_test.go
A core/protocol/l2tp/internal/ikev1/natt.go
A core/protocol/l2tp/internal/ikev1/notify.go
A core/protocol/l2tp/internal/ikev1/payload.go
A core/protocol/l2tp/internal/ikev1/proposal_chain_test.go
A core/protocol/l2tp/internal/ikev1/proposal_policy_test.go
A core/protocol/l2tp/internal/ikev1/remediation_test.go
A core/protocol/l2tp/internal/ikev1/renewal.go
A core/protocol/l2tp/internal/ikev1/sa.go
A core/protocol/l2tp/internal/ikev1/selectors.go
A core/protocol/l2tp/internal/ikev1/session.go
A core/protocol/l2tp/internal/ikev1/session_test.go
A core/protocol/l2tp/internal/ikev1/standards_test.go
A core/protocol/l2tp/internal/ikev1/transaction.go
A core/protocol/l2tp/internal/ikev1/transaction_test.go
A core/protocol/l2tp/internal/ikev1/tunnelforge_test.go
A core/protocol/l2tp/internal/l2tp/auth.go
A core/protocol/l2tp/internal/l2tp/call_expiry.go
A core/protocol/l2tp/internal/l2tp/call_lifecycle_test.go
A core/protocol/l2tp/internal/l2tp/calls.go
A core/protocol/l2tp/internal/l2tp/carrier.go
A core/protocol/l2tp/internal/l2tp/carrier_test.go
A core/protocol/l2tp/internal/l2tp/client_helper_test.go
A core/protocol/l2tp/internal/l2tp/concurrent_engine_test.go
A core/protocol/l2tp/internal/l2tp/concurrent_test.go
A core/protocol/l2tp/internal/l2tp/datapath_test.go
A core/protocol/l2tp/internal/l2tp/engine_test.go
A core/protocol/l2tp/internal/l2tp/fuzz_test.go
A core/protocol/l2tp/internal/l2tp/ike_queue.go
A core/protocol/l2tp/internal/l2tp/ipsec.go
A core/protocol/l2tp/internal/l2tp/lifecycle_test.go
A core/protocol/l2tp/internal/l2tp/message.go
A core/protocol/l2tp/internal/l2tp/message_test.go
A core/protocol/l2tp/internal/l2tp/mtu.go
A core/protocol/l2tp/internal/l2tp/natt_reply_test.go
A core/protocol/l2tp/internal/l2tp/packet_device_test.go
A core/protocol/l2tp/internal/l2tp/panel_test.go
A core/protocol/l2tp/internal/l2tp/remediation_test.go
A core/protocol/l2tp/internal/l2tp/retransmit_test.go
A core/protocol/l2tp/internal/l2tp/server.go
A core/protocol/l2tp/internal/l2tp/server_call.go
A core/protocol/l2tp/internal/l2tp/server_control.go
A core/protocol/l2tp/internal/l2tp/shared_call_test.go
A core/protocol/l2tp/internal/l2tp/standards_test.go
A core/protocol/l2tp/internal/l2tp/tunnel.go
A core/protocol/l2tp/internal/l2tp/tunnel_test.go
A core/protocol/l2tp/internal/l2tp/users.go
A core/protocol/l2tp/internal/l2tp/users_test.go
A core/protocol/l2tp/internal/l2tp/validation.go
A core/protocol/l2tp/internal/mschap/mppe.go
A core/protocol/l2tp/internal/mschap/mschap.go
A core/protocol/l2tp/internal/mschap/mschap_test.go
A core/protocol/l2tp/internal/payload/bench_test.go
A core/protocol/l2tp/internal/payload/bodies.go
A core/protocol/l2tp/internal/payload/cert_test.go
A core/protocol/l2tp/internal/payload/const.go
A core/protocol/l2tp/internal/payload/fuzz_test.go
A core/protocol/l2tp/internal/payload/message.go
A core/protocol/l2tp/internal/payload/message_test.go
A core/protocol/l2tp/internal/payload/sa.go
A core/protocol/l2tp/internal/ppp/carrier.go
A core/protocol/l2tp/internal/ppp/carrier_test.go
A core/protocol/l2tp/internal/ppp/chap.go
A core/protocol/l2tp/internal/ppp/cp.go
A core/protocol/l2tp/internal/ppp/frame.go
A core/protocol/l2tp/internal/ppp/fuzz_test.go
A core/protocol/l2tp/internal/ppp/negotiation.go
A core/protocol/l2tp/internal/ppp/noauth_test.go
A core/protocol/l2tp/internal/ppp/remediation_test.go
A core/protocol/l2tp/internal/ppp/restart.go
A core/protocol/l2tp/internal/ppp/server.go
A core/protocol/l2tp/internal/ppp/server_test.go
A core/protocol/l2tp/internal/ppp/session.go
A core/protocol/l2tp/internal/ppp/session_test.go
A core/protocol/l2tp/internal/ppp/standards_test.go
A core/protocol/l2tp/internal/transform/transform.go
A core/protocol/l2tp/internal/transform/transform_test.go
A core/protocol/l2tp/internal/vlog/texthandler.go
A core/protocol/l2tp/internal/vlog/vlog.go
A core/protocol/l2tp/internal/vlog/vlog_test.go
A core/protocol/l2tp/lifecycle_test.go
A core/protocol/l2tp/limits.go
A core/protocol/l2tp/limits_test.go
A core/protocol/l2tp/log.go
A core/protocol/l2tp/log_test.go
A core/protocol/l2tp/options.go
A core/protocol/l2tp/server.go
A core/protocol/l2tp/server_udp_linux_test.go
A core/protocol/l2tp/stub.go
A core/protocol/l2tp/stub_test.go
A frontend/src/components/protocols/L2tp.vue
A frontend/src/plugins/l2tpConnection.test.ts
A frontend/src/plugins/l2tpConnection.ts
A service/inbound_apply.go
A service/l2tp.go
A service/l2tp_integration_test.go
A service/l2tp_test.go
```
<!-- SUI-L2TP-1.6.11-END -->
