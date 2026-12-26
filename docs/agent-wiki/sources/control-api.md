# Control API 与配置应用

本页维护本地与可选局域网 API 的认证、存储、配置事务、进度与诊断接口。原生 relay 的凭据边界见 [桌面宿主](decisions/desktop-host.md)，展示与交互规则见 [GUI 控制面](decisions/gui-control-plane.md)。

## 服务与权限

- `cmd/opensurge-control` 是默认监听 `127.0.0.1` 的 Go Control API，并嵌入
  `web/` 构建出的 React 应用；
- `apps/desktop/` 是 Wails + 系统 WebView 宿主，主窗口与菜单栏面板都复用
  React/TypeScript；认证、窗口与固定原生能力见 [Desktop host](decisions/desktop-host.md)；
- `cmd/opensurge-helper` 是窄权限 Unix-socket helper，只接受 start/stop、网络
  固定地址/恢复 DHCP 和主动 DHCP OFFER 探测等固定动作，不提供任意 shell 命令；
  生产配置、runtime 和可执行文件必须位于允许目录、由 root 拥有且不能被普通用户修改。

Control API 默认监听 `127.0.0.1:61767`。用户 store 为 `~/Library/Application Support/OpenSurge/`，系统 applied 配置与 runtime 属于 root；普通控制服务经 Helper 的固定动作修改系统状态。

## 浏览器会话

控制服务会输出一个 30 秒有效、一次性的 bootstrap URL，浏览器用它换取 HttpOnly
session。Wails 通过 native relay 执行同样的交换，token 和 cookie 保留在原生内存，不进入
JavaScript。正式安装位置的 App 启动时唤醒已有用户 Control Service；显式重新连接同样
不使用 `kickstart -k`，不会强制重启后台或启动网关。Preview 启动不操作服务。

Control API 的 bootstrap `expires_at` 来自 Go `time.Time`，可能包含 RFC3339 小数秒；
菜单栏客户端必须同时接受带小数秒和不带小数秒的时间格式，不能把该解码失败误判为浏览器
打开失败。

Web GUI 从一次性 bootstrap 链接换取的 HttpOnly 会话使用 12 小时闲置期限；每次有效的
浏览器会话请求都会滑动续期，因此持续打开的控制面不能在固定时间点突然失效。会话仍只
保存在 Control Service 内存中，不跨服务重启持久化。浏览器收到 401 后必须停止 API 轮询
与 SSE，并明确引导用户点击 macOS 菜单栏中的 OpenSurge 图标，再选择“在浏览器中打开”；
不能继续提供必然再次返回 401 的普通“重试”按钮。

菜单栏的 Control API bearer token 只从用户应用支持目录内权限为 `0600` 的
`control-token` 读取，不复制到 Keychain，也不回退到可能过期的旧 Keychain 副本。文件
缺失与 endpoint 尚未生成都表示用户级 Control Service 尚未准备好：先轻量 kickstart 并
重试，仍失败才显示友好错误和“重新连接”。v0.3 的启动与显式重新连接都不使用
`kickstart -k`，只唤醒已有服务，不强制重启 Control Service 或操作网关数据面。
Preview 默认不管理已安装服务；旧 Swift 的重启实现只供历史版本维护。

## 可选局域网管理

局域网入口由同一个 Control Service 管理，复用业务 handler、operation 和 Helper；
默认关闭。本机设置通过 `GET/PUT /api/v1/lan-access` 开启、关闭或重新确认绑定，
`POST /api/v1/lan-access/password` 重设密码；写入要求当前 revision 的 `If-Match`。
这些接口仅在本地认证入口提供。局域网浏览器不能修改开放范围或绕过旧密码重设。

第一版只使用 HTTP、一个管理密码和 IPv4。选择当前启用接口上的 RFC1918 地址及实际
前缀，默认端口 `61768`，可改为 `1024–65535`。排除 loopback、点对点接口、IPv6 和
链路本地地址；绑定精确 `IPv4:port`，不监听通配地址。客户端必须来自保存的真实子网，
判断使用 TCP peer，不相信转发头。Host 必须是该 IP 和端口，所有非 GET/HEAD 请求
必须携带同源 Origin；不开放 CORS。不能把端口转发或 VPN 可达性等同于局域网授权。

首次开启必须同时设定 12–128 字符密码。`lan-access.json` 在用户 Control Store
下以 `0600` 原子保存设置与 Argon2id 哈希（随机 16 字节盐，19 MiB、2 次迭代、1 路），
不保存明文。公开响应只有 `password_set`；二维码只编码已成功监听的 HTTP 地址。
HTTP 不保护传输中的密码或会话，所以用户界面明确提示仅在受信任的 LAN 开启。
此版不实现 HTTPS、设备绑定、多用户或公网入口。

局域网 `GET /api/v1/auth/session` 返回认证模式与状态；`POST auth/login` 用密码建立
独立的 `opensurge_lan_session`，`POST auth/logout` 撤销当前会话，`POST auth/password`
要求旧密码并撤销全部局域网会话。cookie 为 host-only、HttpOnly、SameSite=Strict，
HTTP 下不设置 Secure。闲置期限 12 小时、有效请求滑动续期，最多 64 个内存会话，
不跨服务重启。登录和改密共享每 peer 每分钟 5 次、全局每分钟 60 次的检查限制，
同时最多 2 个密码计算；超限返回 429。密码和会话不进入 URL、localStorage 或日志。
401 时卸载受保护界面、停止其观察并显示密码页；重新登录保留路由，不重放网络写操作。
本机浏览器仍使用前述 bootstrap 恢复提示；两个入口不互相接受凭据。
session 和 login 响应的 `local_client` 根据实际 TCP peer 与当前本机 LAN 地址比较，
不读取转发头；仅用于在网关 Mac 隐藏快捷设置中的改密、退出操作，不改变认证或权限。
桌面 App 和本机认证入口也不显示这两项，远程浏览器在侧栏底部快捷设置中提供。

监听与网关启停独立。退出桌面 App 不停止独立运行的 Control Service；关闭局域网开关
或停止 Control Service 则释放端口。端口占用和配置损坏只使局域网入口不可用，不影响
本机控制面。每次局域网请求都须实时确认接口、IPv4 与前缀。正常时只读取一次，
读取失败或未匹配时立即复读一次。设置页用同一次采样生成候选地址与监听状态。
后台每两秒检查绑定。复读后仍无法读取目标网卡时，后台关闭监听、撤销会话，
设置页提示正在重新检测；后续检查确认原绑定可用时自动恢复。成功读取并确认原绑定消失时，
后台关闭监听、撤销会话并持久化暂停，地址恢复后仍需在本机重新选择并保存。
存储暂时不可写时保持当前进程关闭并重试保存。控制服务日志记录后台检测持续失败、
自动恢复及确认地址丢失的状态变化。

局域网入口提供同一套网关、来源、策略、设备与诊断业务权限，但不提供 bootstrap、
`/desktop*`、本机来源路径复制/Finder/导出副本接口。远程网络页提示地址修改、恢复 DHCP
等操作可能断开管理连接；结果继续遵守 operation 的“未确认、只查询、不自动重试写入”契约。
HTTP 环境的 operation ID 使用 `crypto.getRandomValues` 作为 `randomUUID` 不可用时的后备。

快捷入口 `http://open.surge/` 在局域网管理成功监听后自动申请 Helper lease：仅在已选
IPv4 的 TCP 80 接收同子网客户端，只接受 `open.surge` / `open.surge:80` 的 GET/HEAD
根路径，302 到当前 `http://IPv4:port/`，不转发路径、查询参数或凭据，不建立会话。
原 IP 入口、Host/Origin 校验和二维码保持原有语义。80 或 DNS 端口占用、旧 Helper 等
仅使快捷入口不可用，由 `shortcut_error` 单独报告；重新保存设置可重试。

Helper 同一 lease 在 loopback `127.0.0.1:61769` 提供 UDP/TCP 非递归 DNS，只回答
`open.surge` 的 A（当前管理 IPv4，TTL 0），AAAA/HTTPS 等返回 NODATA，其他名称拒绝。
dnsmasq 将该名称的查询转给这个端点，因此不会把 gateway LANIP 误当成另一个接口的
管理地址。DNS 记录来自活跃 lease，不读取用户密码存储，不需要因管理端口/地址更新而
重载网关。升级后须正常应用/重启网关一次以生成新的 dnsmasq 转发配置。
第一版自动解析只覆盖使用网关 dnsmasq 的客户端；独立 DoH、直连 Mihomo DNS 和停止
网关后的解析不在支持范围。路由器也可显式将该名称解析到已选管理地址。

关闭管理、绑定变化或 IP 管理监听退出会释放 lease；Control Service 断连/崩溃、Helper
退出也释放 HTTP/DNS sockets。Helper 自己逐请求检查绑定并每两秒检查地址丢失，不能
静默跟随新地址。关闭 lease 等待 Helper 断连确认后再重绑，避免保存设置时竞争旧端口。
HTTP/DNS 入口属于管理生命周期，不调用 PF、TUN 或 DHCP 启停；停网关保留 IP 管理入口。

真实 LAN 和远程生命周期证据要求见 [局域网管理门槛](validation/test-gates.md#局域网管理)。

## 来源、凭据与应用

Web GUI 包含总览、网络设置、来源、设备、策略、连通性和诊断。来源支持本地 YAML 与 HTTPS
URL，先保存 SHA-256 标识的只读快照，再检查 profile inventory 和保留命名空间；应用
时使用真实 mihomo `-t` 验证 overlay。URL 获取拒绝 loopback、私网、链路本地地址、
非 HTTPS 重定向、超过三次重定向和超过 10 MiB 的响应。

同一 source 的刷新保留旧版本 metadata、digest、inventory 和 applied 标记，新内容保持
为未应用草稿，并展示 proxies/groups/providers 与规则数 diff。来源状态由 desired config
中的 profile 内容 digest 与 runtime state 的 applied profile digest 推导，不能只凭“写过
config”就标记为运行版本。网关运行时，显式应用会先验证完整候选，再执行完整 reload；
只有 reload 成功并重写 `runtime/mihomo.yaml` 后才替换运行版本。网关停止时只保存为“下次
启动版本”。reload 失败会原子恢复旧 config；若新启动已经清掉旧 state，还会尝试用旧配置
恢复网关，界面继续显示旧 applied 与新 desired 的真实状态。

带 token/query/basic-auth 的完整刷新 URL 存入用户应用支持目录下独立的
`credentials/sources.json`：目录权限为 `0700`、文件权限为 `0600`。它不进入公开的
sources JSON、API 响应、诊断、日志或界面；公开 `origin` 会移除 userinfo、query 和
fragment。来源快照仍是用户目录下权限为 `0600` 的按 digest 版本文件。升级时只尝试一次
从旧 `com.opensurge.sources` Keychain 项迁移；成功或失败都会写入迁移标记，避免后续启动
继续访问 Keychain 或反复触发授权。旧 Keychain 项不自动删除；迁移失败不阻止 Control
Service 启动，已有快照仍可使用，刷新地址可通过重新导入补回。

HTTPS source 请求使用 mihomo/Clash Meta 兼容的 User-Agent，因为部分订阅服务会按
客户端标识选择响应格式。草稿只做结构校验；apply 只由 privileged helper 对最终候选
执行一次真实 `mihomo -t`。生成配置把 geodata 下载指向 MetaCubeX 官方仓库列出的
JSDelivr-CF 入口，下载结果保存在 applied profile 所在数据目录供后续校验与启动复用。

运行中 source apply 必须写入一条 reload operation 供诊断审计；start/reload 的网络顺序与失败恢复见 [网关生命周期](decisions/gateway-lifecycle.md)。

来源列表只公开经过管理目录校验的 `snapshot_display_path`，继续清空原始
`snapshot_path` 与订阅取回地址。复制完整路径、Finder 定位和导出副本分别通过受认证的
来源文件接口执行；动作前必须同时校验 source ID、digest、规范化路径、私有权限和文件
内容摘要，不能把任意持久化路径交给 Finder。管理快照只读，导出副本写入 Control Service
用户数据目录下的 `exports/`，目录权限 `0700`、文件权限 `0600`，命名包含来源名、摘要短值
和时间戳且不得覆盖旧文件。导出成功后用用户会话中的 Finder 选中新文件；如果 Finder
调用失败，已经写出的副本必须保留，并在错误反馈中给出其显示路径。

## 配置与发现

网络配置通过 revisioned `GET/PUT /api/v1/config` 修改，写入要求 `If-Match`；只允许 topology、DHCP/DNS、
TUN、fake-IP 持久化、Sniffer 总开关、本机系统代理协同和 device-policy 初始化字段，运行中或 `prepared` 之后的 recovery 时拒绝。所有
production 写入经 helper 落到 root-owned config。`/events` 发送真实
config/gateway/drift/recovery 变化，诊断接口返回连接与脱敏后的短日志尾部。
`mihomo.sniffer_enabled` 默认 `false`，GET 始终返回布尔值；PUT 省略该字段时保留
已保存值，兼容旧客户端。开启后由网关生成固定的 HTTP/TLS/QUIC 嗅探配置，
关闭时显式生成 `sniffer.enable: false`；保存后在下次启动时生效。
上下游接口字段通过只读 `GET /api/v1/network/interfaces` 提供 macOS 网络服务候选，
但仍保留可输入形式以支持没有列入网络服务顺序的 bridge、VLAN 或临时接口。
安装器初始网络字段尚未保存为用户配置时，选择 `same_lan` 或 `same_wifi_dhcp` 会通过只读
`GET /api/v1/network/defaults` 读取当前 IPv4 默认路由对应的网络服务，把同一接口、当前
IPv4、子网前缀与 `dns.listen` 写入前端草稿；`same_wifi_dhcp` 还会在该网段内生成避开
Mac、路由器和受保护地址的建议池。同一条路径还挂在网络页的「根据当前网络重新填入」
按钮上，供 Mac 换网络后手工对齐。建议不自动保存、不执行 `networksetup`，
已有配置也不得被静默覆盖。
`isolated_lan` 不使用这条建议路径，继续由操作者手工配置独立下游接口和子网。
`same_lan` 不运行 DHCP 服务，因此地址池与租期整组必须禁用并明确标记为运行时不使用；
保留字段值只用于日后切换 topology，不能暗示当前模式会应用它们。

### TUN 协议栈

| 接口 | 字段与行为 |
| --- | --- |
| `GET /api/v1/config` | `transparent.tun_stack` 返回已保存的目标值。新配置和缺少该键的配置文件默认使用 `mixed`。 |
| `PUT /api/v1/config` | 使用当前 `If-Match` 提交完整网络配置。显式指定时只接受小写 `mixed`、`gvisor`、`system`。旧客户端省略字段时保留原值。 |
| `GET /api/v1/overview` | 可选的 `status.tun_stack` 仅在 `status.tun` 为 `ready` 且 Mihomo 报告可识别的栈时返回，统一为小写。缺失时不能从目标配置推断。 |

即使 `transparent.mode` 为 `off`，PUT 显式提交空串或不支持的栈名也会返回
`422 config_validation_failed`。已有网关运行记录时返回 `409 gateway_running`，即使
Mihomo 已退出也须先完成停止或清理。仍需网络恢复时返回 `409 recovery_required`，
仅准备过恢复卡的 `prepared` 阶段允许保存，保存后需重新准备。保存只更新持久配置，
下次启动按该配置生成 `tun.stack`。运行时回读与 CLI 展示见
[TUN 协议栈与运行状态](decisions/tun-mainline.md#tun-协议栈与运行状态)。

## 自定义 DNS 草稿

- `GET /api/v1/custom-dns` 返回 `document`（`schema_version: 1`、`enabled`、可选 `mode`、`yaml`）、
  revision/ETag、映射/策略数及 desired/applied；未保存过的草稿默认关闭。
  默认合并模式省略 `mode`。`mode: replace` 对所有来源生效。旧版空列表草稿返回
  `empty_nameserver: true`，可按原 revision 修复或禁用，启用的空列表不能应用。
- `PUT /api/v1/custom-dns` 接收同一 document，并要求 `If-Match`。Store 在锁内比较和
  原子写入，冲突返回 409；格式无效返回 422，不覆盖上次有效草稿。允许保存有应用前提
  冲突的格式合法草稿。此操作不写网关配置或改变进程。
- `POST /api/v1/custom-dns/import` 接收 `{document, format: "hosts"|"yaml", content}`，
  返回规范化 document 和将替换的 sections；不保存，由界面确认采用。
- `POST /api/v1/custom-dns/preview` 接收未保存 document，基于已保存网络设置及当前来源/
  overlay 生成只读预览，返回自定义/受管前后变化、双入口前提、blockers、DNS 引用和
  最终 DNS 片段。可同时传查询参数 `source_id` 和 `source_digest`，只读预览指定的
  库内版本。服务端校验快照，版本变化返回 422，不自动切换来源。返回的
  `system_dns_adaptations` 列出每项适配操作及可用的最终值。临时文件随请求清理；不启动核心或修改原始来源、草稿、desired/applied。

单个可导入/导出的文本最多 2 MiB；JSON 请求上限为单 document 14 MiB、导入 26 MiB，
用于容纳 JSON 转义和当前草稿加导入内容，解析后仍独立执行文本限制。Helper 的整个请求
上限为 32 MiB，以容纳来源/overlay 的 base64 与新草稿；各输入继续按自身格式校验。
输入正文没有服务器文件路径或远程抓取权限。完整格式、覆盖和生效语义归
[自定义 DNS 契约](decisions/mihomo-profile-overlay.md#file-based-custom-dns)。

## 操作进度、重试与 SSE

初次启动、停止、重载、Mihomo 恢复、路由器 DHCP 关闭/恢复 OFFER 检查，以及设备策略/
来源/Tailscale 配置应用，复用全局 operation 进度卡。客户端提交即显示等待状态，后续 `phase`、`phase_started_at`、
`notices` 来自 Go 生命周期实际边界；只显示阶段与耗时，不模拟百分比。进度卡在页面
切换后继续显示，刷新时只恢复未完成操作，不重新弹出旧完成记录。当前没有未收起的进行中
操作时，只展示最新操作的结果；该结果被关闭或自动消失后，不回退展示旧成功或失败。
轮询更新不能改变同一创建时间下的首次登记顺序，旧记录仍保留供诊断查看。
DHCP 检查复用同步请求的关联 ID，探测期间报告 `probing_dhcp`；只有探测结果符合要求且
恢复状态保存成功后，才显示完成。未收到 OFFER 只表示本次探测结果，不扩大为路由器状态的
绝对保证。网络页的 DHCP 接管 client acceptance 不会被“启动完成”替代。

Helper 请求可选 `watch_progress`：新 Helper 先发送带 `progress` 的 JSON 帧，最后仍
返回原有结果；旧客户端不请求该字段时只收到最终帧，新客户端也兼容旧 Helper 的单帧
响应。进度写入超时后停止观察，不能因为 UI 断开而阻塞网络清理。同步配置 API 仍保持
原请求/响应契约，可用 `X-OpenSurge-Operation-ID` 关联进行中的记录；该字段不是重放
授权，重复 ID 拒绝，ID 仅允许 1–128 个字母、数字、连字符或下划线。

同一操作共享状态轮询；读取失败可重试 GET，但不得自动重试原 POST/PUT。浏览器断连
或等待超时应显示“结果尚未确认”，保留原 ID 供重新查询和诊断，不将其当作网关已停止、
已失败或应该重新启动。认证失效继续遵守停止轮询与 SSE 的既有边界。

`/api/v1/events` 每两秒观察 config、gateway、device-policy 与 profile 的 desired/applied
digest 以及 recovery，只有
状态变化时发送 `state` SSE，另有 15 秒 heartbeat。诊断页通过受认证接口显示 live
connections 与最多 80 行近期日志；已知 mihomo/upstream 凭据在 API 返回前脱敏。
诊断 DTO 同时带最近 20 条持久化 start/stop/reload operation 与当前 recovery 状态，另有
`GET /api/v1/operations` 返回最近 50 条，便于审计幂等 operation ID、失败和完成时间。

## CLI 诊断入口

`omg` CLI 仍是受支持的运维、诊断、自动化和恢复接口。`status`、`doctor`、
`leases`、`logs`、`policies`、`local-routing`、`devices`、`connections`、
`providers`、`provider-update` 和 `snapshot` 都有机器可读 JSON 形态；
`logs --tail N --format json` 会返回最近的 dnsmasq/mihomo 日志行，并对每个日志
文件标出存在状态和读取错误。`snapshot --format json` 聚合 status、doctor、
leases、日志尾部、策略组、连接和 provider 状态，并把 mihomo API 不可用记录在
局部字段里，供 GUI 后端与自动化诊断复用。
`start --format json` 和 `stop --format json` 在动作成功后返回结构化成功 payload；
失败仍保留非零退出码，并在 `--format json` 时把
`{"command":"...","ok":false,"error":"..."}` 写到 stderr。

## 相邻规则

来源合成与准备态工作区见 [profile overlay](decisions/mihomo-profile-overlay.md)；连接与归属接口见 [连接观察](decisions/connection-observation.md)；DHCP 恢复接口见 [恢复契约](decisions/dhcp-recovery.md)。

## 设备地址确认更新

`POST /api/v1/device-policy/rebind` 用于 same-LAN 的用户确认地址更新，要求现有会话认证
和 `If-Match` 设备策略 revision。请求为 `device_id`、`from_ipv4`、`from_mac`、
`to_ipv4`、`to_mac`；不接收新的 Profile 或规则。旧身份必须匹配持久化登记，MAC/IP
一次仅变更一项，目标必须对应唯一、有当前流量的邻居。服务重新采样并校验 desired/applied
地址占用、短期 MAC 冲突和其他活跃地址；观察不可用/失配返回 409，不写配置。
成功响应与设备策略 GET 一致，保存沿既有 ConfigurationRunner 执行候选校验和 revision
检查。调用方随后执行一次常规 reload；此端点本身不启动/停止网关。

`GET /api/v1/devices` 的观察项可包含 `mac_conflict` 和 `observed_macs`。冲突包括同次
快照中的不同 MAC，以及服务在当前 LAN 的两分钟采样窗口内看到至少两次 MAC 转换。
历史限于内存且有容量上限，不能解释为完整设备身份审计或认证。
