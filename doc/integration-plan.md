# s-ui 接入 L2TP/IPsec：实施与升级维护计划

> 状态：待按本计划接入 `s-ui-v1.6.11`（原版未修改）；前端最终交互规范已固定见第 6 节，爱快实机验收待接入后执行。
>
> 修订日期：2026-12-13（基于 `s-ui-v1.6.11` 与 `l2tp-server` 代码审查更新）。
>
> 当前目标：`/root/projects/s-ui/s-ui-v1.6.11`。
>
> 协议参考：`/root/projects/s-ui/l2tp-server`；前端最终交互与布局规范见第 6 节。参考目录会继续变化，升级时须固定源码快照，不能把路径本身当作版本。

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

## 2. 当前基线与已知差异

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
- 爱快兼容补丁、SA 交接与认证/carrier 所有权加固（`internal/l2tp/auth.go`）及对应回归测试。

### 2.2 不应直接搬入的部分

- `cmd/l2tp` 独立入口和配置文件/SIGHUP 循环。
- `l2tp/session.go` 客户端拨号实现，以及 `l2tp/server.go` / `l2tp/session.go` 中的 `init()` 及其对 `internal/client` 的注册依赖（`client.Register` / `RegisterServer` / `RegisterServerOpts`）。
- `internal/runtime`、`internal/manager`、`internal/client`：目标 s-ui 已有自己的 Core、Box、manager 和生命周期。
- 独立程序的构建/发布脚本、二进制文件及本地配置。
- 未被服务端依赖的客户端路由、DNS 修改、kill-switch、系统 TUN 功能。

### 2.3 参考代码仍需复核的事项

参考目录不是可不加审查地整体发布的 SDK：

- `l2tp/limits.go` 与 `l2tp/flows.go` 已实现会话/连接/每用户/UDP NAT/内存预算及 teardown 强制回收（含回归测试）；移植到 s-ui 时需保留并复核在用户改密、停用和入站重建路径上的完整释放。
- 参考 `l2tp/inbound.go` 尚未实现 `UpdateUsers([]User)`，且 `CloseUserSessions` 仅遍历初始 `i.options.Users`、无用户时直接报错；接入时必须补齐用户热更新、并发快照、空用户启停及已有 SA/PPP 协商竞态处理。
- 历史统计 tag 清理不能假定已完成。
- `internal/l2tp/auth.go` 已加固认证与 carrier 所有权，移植后仍需结合爱快实机固件验收多拨与 SA 交接场景。
- 本地协议回归和实际爱快固件验收是两件事，前者通过不等于后者通过。

## 3. 推荐目录结构与升级边界

```text
core/protocol/l2tp/
  options.go                 面板可序列化配置
  inbound.go                 sing-box Adapter 和生命周期
  inbound_stub.go            不支持平台/标签的明确错误
  users.go                   UpdateUsers、CloseUserSessions、KickUserSessions
  device.go / icmp.go         每会话设备及转发
  limits.go / flows.go        入站级与流级资源预算及回收
  log.go                      协议日志桥接
  server.go                   协议服务构造与接口（去除 client 注册 init）
  dataplane/                 仅服务端依赖的数据面
  internal/
    ikev1/ esp/ l2tp/ ppp/
    cryptoutil/ mschap/ payload/ transform/ vlog/
    ...                      只保留经依赖闭包确认需要的包
  *_test.go
  UPSTREAM.md                来源、快照、许可与本地补丁说明

doc/l2tp/
  integration-plan.md         本计划
  usage.md                   面板/客户端配置及端口权限说明
  upgrade-checklist.md        发布前核对清单
```

原则：协议主体集中在一个目录，原版 s-ui 的改动集中为少量适配点。不要在 sing-box 模块缓存中打补丁。

移植时将参考包导入改为目标模块下的真实路径，保留合法的 Go `internal` 可见性。先确定服务端依赖闭包，再删除不需要的客户端面；不能只改包名而漏掉隐含的 init 注册或依赖。

记录源码文件清单、校验和/提交号、相关测试和许可头；后续以差异对比更新协议目录，不覆盖整个 core。

## 4. 后端接入点

下表是当前版本的定位点。未来升级按符号和职责搜索，不按行号套补丁。

| 文件/符号 | 接入工作 |
| --- | --- |
| `core/register.go: InboundRegistry` | 调用自定义 L2TP 注册方法 |
| `core/register_test.go: TestInboundRegistry` | 断言 l2tp Options 类型已注册 |
| `core/inbound_users.go: UpdateInboundUsers` | 识别 `*l2tp.Options` 并调用 UpdateUsers |
| `core/usersession/registry.go: Closer` | L2TP 实现协议级用户断开接口 |
| `core/main.go: IsRunning/running/Start` | 纳入监听异常健康检查，不误报核心正常 |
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

推荐配置契约：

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
- 后端校验具体 IPv4、公网身份地址、规范私有地址池（参考 /16～/29）、非空 PSK、非空/唯一用户名与密码。
- IKE 端口不能与 4500 冲突。不同 L2TP 入站的实际 UDP 绑定必须不冲突，不能用 SO_REUSEPORT 掩盖调度问题。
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

## 6. 前端接入点与后续调整记录

本节记录实施后的最终页面规范。未来升级应按这里的最终行为重新接入，不恢复实施中曾添加、后来明确移除的控件。

### 6.1 文件与职责

| 当前文件 | 最终接入/维护工作 |
| --- | --- |
| `frontend/src/layouts/default/AppBar.vue` | 移除右上角“支持这个项目”/捐赠按钮；保留语言、主题、维护状态和更新入口 |
| `frontend/src/types/inbounds.ts` | InTypes.L2TP、Options 类型、默认 IPv4/500/池；仅在 PSK 缺失时生成 32 位 PSK，保留已有值 |
| `frontend/src/components/protocols/L2tp.vue` | 参考截图的三列布局；PSK 输入框内右侧刷新图标，无显隐图标和独立文字重置按钮 |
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
| `frontend/src/locales/*.ts` | 所有语言字段完整；移除已删除控件的无用提示，中文字段参考截图 |
| `frontend/src/components/DocLink.vue`、`frontend/src/plugins/docs.ts` | 不生成不存在的官方 L2TP 链接；无有效 URL 时不显示该链接 |
| 前端 factories/model-contract/connection 测试和 `service/l2tp_test.go` | 检查生成长度、共享密码、单协议重置、保留已有值、模型写回、绑定过滤及持久化 |

### 6.2 最终页面风格与交互

参考 `/root/projects/s-ui/s-ui-MG` 页面截图，仅迁入相应交互，不覆盖目标项目整个前端：

- **顶栏**：没有“支持这个项目”按钮，不删除语言/主题等无关入口。
- **用户操作栏**：编辑、删除、二维码、统计等原有图标；没有另加的“配置”快捷入口。配置仍通过编辑弹窗的“配置”标签访问。
- **用户配置标签**：协议名显示 `l2tp`，与 mixed/socks/http 等保持普通 Password 编辑行；不增加只读用户名行、原生连接信息卡片、显示凭据总开关或额外复制按钮。
- **二维码“链接”标签**：L2TP 入站标签（如 `l2tp-XXX (L2TP/IPsec)`）和二维码；不显示“二维码包含 VPN 密码和 PSK……”警告，不显示“复制 L2TP/IPsec 连接信息”文字按钮。仍可点击二维码、Enter/Space 激活来复制内容。
- **添加 L2TP 入站**：标题/说明和专用三列字段；第一行监听 IPv4、IKE 端口、服务器公网 IPv4，第二行 PSK、地址池。响应式布局沿用 `cols="12" / sm="6" / md="4"`。
- **PSK 控件**：默认隐藏文本，输入框内右侧使用 `mdi-refresh` 图标按钮替代眼睛图标。点击生成新的 **32 位字母数字 PSK**；没有“重置 PSK”可见文字和独立按钮行，保留重置 tooltip/aria-label。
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
- `loadInbounds([])` 的含义是“全部入站”，因此无绑定时不要发该请求，避免读取无关 PSK。
- QR 弹窗保留加载代际控制；关闭或切换用户后丢弃过期响应、清除上一用户数据。
- 用户编辑弹窗保留必要的加载隔离，不为了显示已移除的连接卡片继续请求全部入站。
- 去掉警告文字不代表二维码不敏感。内容仍只能在受认证面板读取，不放进日志、公共页面或浏览器持久化存储。

### 6.5 后续修改过程与回归要求

后续修改均发生于 2026-12-12，按用户要求顺序记录：

1. 参考 s-ui-MG 补齐原生二维码/配置展示并移除顶栏支持按钮；期间曾新增配置快捷入口、连接信息卡片、警告和复制按钮。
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

## 7. 订阅与连接信息边界

第一阶段明确不新增伪造的 `l2tp://` URI，也不声称 sing-box 或 Clash 支持对应出站。

- `util.FillOutJson` 对 L2TP 不生成标准 out_json；旧残留 out_json 应清理。
- JSON/Clash/链接订阅生成器显式过滤 L2TP，不能仅依赖 out_json 的长度判断。
- 客户端仍能正常获得其他已绑定协议的订阅。
- L2TP 原生客户端连接信息通过受认证面板的二维码“链接”标签展示，按账号生成；不恢复已经移除的额外用户配置卡片或文字复制按钮。如以后需要专用导出，先确定真实客户端格式与凭据访问控制，再单独实施。

## 8. 构建、部署与许可

- 原版 s-ui 的 `build-tags.sh` 统一维护了 `test`、`dev`、`release`、`windows`、`docker` 五种 profile，`BASE_TAGS` 已包含 `with_gvisor`；保持标签与 `ldflags_for`（含 `-checklinkname=0`）成对。
- 不支持平台使用 stub，类型仍可解析，但启动给出明确错误。前端与 API 应避免承诺该平台可运行。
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

## 10. 每次原版 s-ui 升级的重接入流程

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

### 最小重接入清单

- [ ] 协议来源固定，许可和补丁清单完整。
- [ ] Options/type/stub 注册一致。
- [ ] 用户生成、绑定、更新、停用、改密和踢人有效。
- [ ] 监听健康异常能被面板发现并完整恢复。
- [ ] TCP/UDP 路由和统计携带正确统一用户名。
- [ ] DNS/ICMP 统计与能力边界说明准确。
- [ ] 不生成伪标准 L2TP 订阅，QR弹窗只保留标题/二维码并正确过滤绑定。
- [ ] 顶栏无支持按钮、用户操作栏无新增配置快捷入口、无额外连接卡片/QR警告/文字复制按钮。
- [ ] L2TP表单三列布局，PSK初始化/刷新均32位，刷新图标替代显隐图标。
- [ ] 普通协议新建/全部重置共用10位密码，单协议重置和既有自定义值不受影响，前后端补齐一致。
- [ ] 默认简体中文，应用/Vuetify/HTML语言一致并保留用户已保存选择。
- [ ] 双账号/共享 SA/换 SA/删旧 SA/重拨/续期通过。
- [ ] 未验证 peer 不能继承已有用户流量。
- [ ] 有界资源限制实际生效，关闭后可回收。
- [ ] 前端产物已嵌入，目标架构/精简参数已核验。
- [ ] 无关原版功能未回归，实机结果和回滚备份齐全。

## 11. 本文完成时的实际状态

- 当前工作区中的 `s-ui-v1.6.11` 为干净的原版代码，尚未接入 L2TP/IPsec。
- 后端适配点（`core/register.go`、`core/inbound_users.go`、`core/main.go`、`core/usersession`、`service/inbounds.go`、`service/client.go`、`service/config.go`、`util/outJson.go`、`sub/*`）与前端适配点（`AppBar.vue`、`Inbound.vue`、`Client.vue`、`Clients.vue`、`QrCode.vue`、`DocLink.vue`、`types/inbounds.ts`、`types/clients.ts`、`plugins/vuetify.ts`、`plugins/docs.ts`）均已在 `s-ui-v1.6.11` 中核对确认存在。
- 后续向 `s-ui-v1.6.11` 接入及未来原版升级重接入时，直接按第 6 节最终前端规范、第 9 节分阶段门槛与第 10 节重接入清单执行；完成后需运行完整 Go/前端测试、嵌入 `web/html` 产物并进行爱快实机验收。
