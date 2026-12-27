# 网关生命周期契约

本页维护进程、网络资源、runtime state、启停与恢复的所有权和执行顺序。DHCP 接管的用户恢复流程见 [恢复契约](dhcp-recovery.md)，系统设置写入细节见 [DNS 协同](local-system-dns-coordination.md) 与 [系统代理协同](local-system-proxy-coordination.md)。

OpenSurge for Mac 会把宿主 Mac 变成下游 LAN gateway。当前 runtime path
协调这些职责：

- dnsmasq 为下游客户端提供 DHCP 和 DNS；
- mihomo 提供代理能力，并在启用时承担透明 TUN 处理；
- macOS pf 负责从下游 LAN 到上游接口的 NAT；
- macOS IPv4 forwarding 由 sysctl 管理，并在停止时恢复。
- 显式启用时，macOS 上游网络服务的 HTTP/HTTPS 系统代理作为 TUN 兼容层，并由
  runtime state 保存启动前快照。
- 系统 DNS 协同在接管前将原 DNS 独立保存到 `runtime/system-dns-backups.json`，
  恢复失败不会把整份网关 runtime 锁在未清理状态。
- 启用下游 IPv6 接管时，BPF broker 和 IPv6 gateway alias 纳入同一个
  runtime/rollback 所有权；自动拓扑还拥有 dnsmasq RA/SLAAC，手工旁路由不发布 RA。

dnsmasq 由 OpenSurge 直接监管，必须使用 `--keep-in-foreground` 运行。不要使用
`--no-daemon`：后者是 dnsmasq 的调试模式，并会禁用为 TCP DNS 查询 fork 子进程；
局域网客户端的并发或长连接 TCP/53 查询因此可能阻塞整个 DNS 前端。生产前台模式会
切换工作目录到 `/` 并写 PID 文件，因此传给 dnsmasq 的配置、PID、租约和日志路径必须
先转换为绝对路径。日志应由 dnsmasq 直接写入绝对文件：`--log-facility=-` 在
`--keep-in-foreground` 下会省略原有时间戳；父进程仍捕获 stdout/stderr，用于保留日志
初始化前的启动错误。

## 下游 LAN 网段

下游网段由 `gateway.lan_ip` 与 `gateway.lan_prefix_len` 共同决定，`internal/lan`
的 `lan.Scope` 是唯一推导入口。`gateway.lan_prefix_len` 省略时按 /24，接受
/8–/30。所有需要判断“同网段”的地方都必须走 `cfg.LANScope()`，不要重新比较前三段
IPv4：

- pf NAT 的源 CIDR 和 mihomo `route-exclude-address`；
- dnsmasq `dhcp-range` 的 netmask 与 DHCP 地址池校验；
- `dhcp.bypass_gateway` 的可达性校验；
- 设备登记地址、`device_policy.protected_ipv4` 与 same-LAN 流量观察过滤。

前缀填错的后果是静默的：过窄会把同网段设备当成外部流量，过宽会把外部地址当成
本地并从 TUN 排除。GUI 的「根据当前网络重新填入」和 `GET /api/v1/network/defaults`
从 macOS 网络快照的真实掩码回填这个字段。

## Start 顺序

`internal/gateway/manager.go` 负责当前顺序。

`start` 会：

1. 要求 root 权限；
2. 如果 runtime state 已存在则拒绝启动；
3. 确保 runtime directories 存在；
4. 检查 dnsmasq、mihomo、pf、sysctl、接口和 LAN IP 归属，预检 controller TCP、
   mixed 与 DNS 的 TCP 和 UDP 端口是否可绑定。
5. 写入 mihomo、dnsmasq 和 pf config artifacts；
6. 记录启动前 IPv4 forwarding、PF enabled 状态；按配置读取系统 DNS 与 HTTP/HTTPS
   代理快照，检查现有代理冲突；DNS 读取失败终止启动，不能当成自动配置；
   同 UUID 有待恢复备份时保留其原值；
7. 在修改 host network 前保存 runtime state；
8. 启用 IPv4 forwarding；
9. 启动 mihomo，保留 300ms 初始存活检查。按实际配置核对新 PID 的 controller TCP、
   mixed 和 DNS 双协议监听，再检查 controller 版本和受管 DNS 的 UDP、TCP TXT 响应。
   探测使用内核内置的精确 `.invalid` 策略，外网解析质量需独立验证。任一失败即停止新进程并回滚。
10. 最多等待 10 秒让 mihomo 运行时确认 TUN ready；若失败，先给 mihomo 3 秒
    SIGTERM 清理窗口，再按需 SIGKILL 并 rollback；
11. 若下游 IPv6 生效，启动 BPF broker、记录 PID/fingerprint，再添加并等待 IPv6
    gateway alias 完成 DAD；
12. 启动 dnsmasq；自动拓扑此时才开始发布 RA/SLAAC/RDNSS，手工旁路由只启动 IPv6
    DNS listener；
13. 加载 PF anchor；
14. 所有网关服务 ready 后，先独立原子持久化 DNS 备份与接管意图，再应用并读回
    系统 DNS；保存备份失败时不写 DNS，保存、设置或读回失败均使启动失败并 rollback。
    随后按配置把上游 network service 的 HTTP/HTTPS 代理指向本机 mihomo mixed-port。

Rollback 是 start 契约的一部分。先按备份尝试恢复系统 DNS，再恢复可能已写入的系统代理，
再尝试停止已经启动的服务、卸载 PF 状态并恢复 forwarding。DNS 恢复失败只记录 warning，
保留独立备份供重试，继续其他清理；不因此保留网关服务或阻止删除 runtime state。
系统代理恢复失败仍保留 runtime state 和服务，避免 macOS 继续指向已经停止的本机代理端口。

初始进程、API、按需 DNS、TUN 与 IPv6 packet listener 的就绪等待均接受生命周期 context，
单次探测与轮询受同一阶段 deadline 约束。错误区分超时、取消、提前退出和明确 listener
失败，保留阶段耗时、最后探测错误及有界的明确启动日志；`connection refused` 本身不解释
慢启动原因。失败先使用独立的 3 秒 TERM 清理窗口，必要时 KILL。若清理仍报错，启动器
返回所属 PID，由 Gateway Manager 记录身份并保留可重试的 runtime，不能遗失进程所有权。
启动成功后的进程寿命不绑定到该请求；请求取消也不能取消已修改主机状态的 rollback。

在 `same_wifi_dhcp` 中，gateway start 发生前，恢复状态机已经可能把 Mac 设为
固定 IPv4，并要求操作者关闭路由器 DHCP。gateway rollback 只恢复本次 start
拥有的进程、PF、forwarding 和 runtime state，不能重新开启路由器 DHCP，也不会
在未确认 DHCP server 可用时把 Mac 冒险切回自动 DHCP。

因此固定 IPv4 已应用、但 gateway 尚未 active 时必须提供“放弃 DHCP 接管”：

- 若 DHCP OFFER 已可见，恢复 Mac 自动 DHCP 并完成恢复，菜单栏可退出 OpenSurge；
- 若没有 DHCP OFFER，明确以 `complete_static` 结束：不冒险切换 Mac，保留固定
  IPv4，也不声称路由器 DHCP 或其他客户端自动获取能力已恢复；这是用户主动放弃
  后的终态，因此菜单栏可退出 OpenSurge；
- TUN 启动失败时保留 `router_dhcp_disabled_confirmed` 和失败说明，让操作者选择
  解决冲突后重试，或走上述放弃/恢复分支。

## Stop 顺序

`stop` 会：

1. 要求 root 权限；
2. 如果存在 runtime state，则加载它；
3. 按独立备份及旧 state 中的快照尝试恢复系统 DNS；DNS 错误记录 warning 并保留
   独立备份，继续恢复 HTTP/HTTPS 系统代理；系统代理恢复失败仍保留服务和 state；
4. 停止 dnsmasq；
5. 若拥有下游 IPv6，且 runtime state 记录 RA 实际生效，则发送 router/prefix
   lifetime-zero withdrawal；随后删除 gateway alias，并停止 BPF broker；
6. 停止 mihomo；
7. 如果 PF anchor 已加载，则卸载 PF anchor；
8. 恢复 IPv4 forwarding 到启动前的值；
9. 移除 runtime state。

Stop 应该能容忍部分 runtime pieces 已经缺失。即使 `state.json` 不存在，仍尝试恢复
独立文件中保留的 DNS 备份。这个项目会修改 host network，所以清理质量是正确性的一部分。

停止使用 `LoadRecovery` 读取配置，只要求定位恢复状态所需的 runtime 与 Mihomo 配置路径；
不验证下一次启动的 DHCP 地址池、DNS 或设备策略草稿。实际卸载已加载的 PF anchor 前仍
要求 anchor 名称存在。Helper 继续要求 root-owned 配置、可信安装根内的路径及生命周期锁。
语法、字段类型或恢复路径无法读取仍是错误，不能靠默认值猜测清理位置。

准备态引擎的 journal 损坏或缺少进程身份时，不终止 Helper 的监听；错误写入日志，
配置修复与 DHCP 恢复等独立动作继续可用。启动/准备态动作仍须先完成资源交接，未知进程
不能被终止。Stop 会累计准备态错误并继续清理有独立身份记录的网关资源，保留未解决的
journal；同 boot 清理仍返回该错误并保留网关 state，跨 boot 则独立清除过期网关 state。

接口或 IPv6 alias 确认消失时，本地清理幂等完成；下游接口没有 link-local 或链路不可达时，
未发送的 IPv6 撤销通告单独报告 warning，不阻止其余本地清理。未知读取/发送错误、权限
错误及实际 alias 删除失败仍保留恢复 state。客户端未必收到撤销，不能报告旧路由、前缀
或 DNS 已立即失效。

若停止任一服务、PF 或 forwarding 恢复失败，manager 会保留 runtime state 与 applied
device-policy snapshot，避免把仍运行或 degraded 的网关误记为已完全停止，并允许后续
重试清理。所有清理步骤仍会尽量执行；这些错误清除后才移除 state。DNS warning
单独记录，不计入阻止 state 清理的错误；不能据此把 DNS 恢复报告为成功。

### 系统重启后的中断状态

root Helper 与 Control Service 会由 launchd 在开机后恢复，但 dnsmasq、mihomo、PF anchor
与 IPv4 forwarding 不会被 runtime state 文件冒充为已经恢复。每次正常 start 都把当前
boot session 和子进程启动指纹写进 state。Status 发现 state 来自上一次开机时，必须报告
`runtime_state=interrupted`，不得根据旧 PID 探测 mihomo API；`reload` 与
`restart-mihomo` 也必须拒绝这份不完整数据面。

对 interrupted runtime 执行 stop 是专门的 reconciliation，不是普通 stop：它不向旧 PID
发送信号，不卸载本次开机的 PF，不改写本次开机的 IPv4 forwarding；先按备份尝试恢复
系统 DNS。旧服务 UUID 消失正常跳过、不迁移到新服务；DNS 恢复错误只记录 warning，
保留独立备份后继续清理。若 state 记录了系统代理临时接管，则与普通 Stop 一样
无条件恢复启动前的 HTTP/HTTPS 快照；接管期间手动修改的 HTTP/HTTPS 设置也会被
该快照替换。系统代理恢复失败仍 fail closed 并保留 state。
最后移除旧 runtime state 与 applied device-policy snapshot，用户随后可显式
重新启动完整网关。旧版本没有 boot session 字段的 state 通过 `started_at` 与本次系统
启动时间比较迁移；没有任何 boot 归属证据的 state 不能被当作当前运行态。

即使在同一次开机内，PID 也可能在 dnsmasq/mihomo 异常退出后复用。新 runtime state
同时保存进程启动指纹；status、stop 与 restart 只有在 PID 和启动指纹都匹配时才把它当作
OpenSurge 子进程。指纹不匹配表示原子进程已经消失，清理不得终止占用该 PID 的其他进程。

Helper 是长驻父进程，`StartDetached` 成功后必须由唯一后台 `cmd.Wait()` 回收子进程。
`Process.Release()` 只丢弃 Go 句柄，不会回收 Unix zombie；zombie 仍会通过 signal(0)
存活检查，导致正常 stop 也耗完整个 TERM 宽限期。后台 Wait 不把子进程寿命绑定到某次
HTTP/Helper 请求；boot session、PID 指纹、TERM/KILL 顺序和网络恢复契约均不因此改变。

## Reload 顺序

`reload` 只接受正在健康运行的网关。它先在同级临时 runtime 中使用同一份 desired 配置
渲染 mihomo、dnsmasq 与 PF artifacts，执行静态检查、接口/LAN IP、protected/reservation
冲突检查和真实 `mihomo -t`。这一步不写 applied snapshot，也不改变 host network。

共享 L2 的 reservation 检查保留每个地址的一次 ICMP/ARP 检查，最多四个并发，避免
离线设备逐个消耗探测等待。错误仍按配置顺序报告；无回应不代表地址空闲。重载前候选
校验和 stop 后正常 start 的最终检查都必须保留，不能把并发优化变成跳过安全检查。

全部通过后才调用完整 `stop`，再用已经通过校验的同一份 immutable config 调用完整
`start`。成功会自然写入新的 applied device-policy snapshot/digest；若使用 imported
profile，也把 profile 内容 digest 写进 runtime state，作为运行版本的唯一依据。预校验失败保持现有运行态；
stop 失败保留 state；stop 已成功但 start 失败时网关保持 stopped，由 Control API 根据
拓扑进入明确的重试/恢复路径。Reload 不承诺零中断，也不做 mihomo/dnsmasq 热替换。
新 mihomo 进程仍必须通过同一套 TUN readiness，否则 start fail closed 并 rollback。

运行中应用 imported profile 额外包一层 config 事务：先保留旧 config，写入并验证新
desired config，再调用上述 reload。失败时恢复旧 config；如果 reload 已完成 stop 且
runtime state 不存在，则尝试用旧 config 重新 start。只有新 start 成功、runtime state
记录新 profile digest 且 `runtime/mihomo.yaml` 已重新生成后，控制面才可把来源标记为
applied。网关停止时应用 profile 只更新 desired，留待下次正常 start。

来源应用失败后的恢复阶段必须与最终 runtime 状态一致。ReloadError 明确区分候选校验、
stop 与 start 失败；Helper 的失败响应同时保留阶段和配置回滚结果。配置恢复后只在 runtime
不存在时启动旧配置，恢复使用独立、有界的 90 秒 context；即使原请求取消，也要尝试完成
已停止旧网关的恢复。结果还须检查当前 boot 的进程、controller、TUN 与 IPv4 takeover
健康状态，不能以 state 文件存在冒充旧网关恢复成功。候选 start 失败后残留的健康进程
仍不等于旧 applied 配置；没有确认旧网关恢复时保留候选文件作为恢复材料。

控制面在 operation 完成前协调 DHCP 恢复记录：健康旧网关恢复保留原运行/客户端验收
阶段；确认 stopped 且 runtime 已消失才提供重新启动；stop 部分失败、degraded、interrupted
或无法确认的状态保留恢复要求与原始错误。源码及隔离真实核心验证范围见
[重载与恢复记录](../../tasks/finished_archived/reload-readiness-and-recovery-state.md#2026-10-21-实现与验证)。

## 过程反馈与完成边界

生命周期通过 context 中的 `gateway.Progress` 回调报告真实阶段，包括校验、停止、启动、
恢复和 rollback；观察者不得决定动作是否继续，也不得在动作返回后继续更新已结束的
operation。全局 Web 进度不使用估算百分比，初次 start 和 reload 走同一条反馈链。
网关启动成功仍不等于局域网客户端验收通过；原有 DHCP/DNS/TUN 客户端验收阶段保留。

Tailscale 只发起原有的一次 best-effort 预热。生命周期最多等待两秒让请求写出，不等待
4 秒 Tailnet / 15 秒 Exit Node 探测结果；预热请求使用独立、有界的 context，避免 HTTP
生命周期结束时顺带取消。该边界只改变等待时间，不增加出口就绪门禁、周期探测、重试、
自动切换或内核恢复逻辑，详见 [Tailscale 出站](tailscale-outbound.md)。

## Mihomo 独立恢复

`restart-mihomo` 用于上游接口断开并重新关联后，Mihomo/TUN 进程仍存活但出站 socket
没有恢复，或 Mihomo 进程已经退出而网关 runtime 仍存在的场景。它不是配置 reload：

1. 要求 root 权限和已有 gateway runtime state；
2. 对当前已经生成的 applied Mihomo config 运行真实 `mihomo -t`，关闭旧 TUN 前按备份
   尝试恢复系统 DNS；DNS 失败记录 warning，保留独立备份并继续重启；
3. 先把 runtime state 中的 Mihomo PID 清零，再停止旧进程；
4. 把旧 `mihomo.log` 归档为带 UTC 时间戳的 `mihomo-before-restart-*.log`；
5. 使用同一份 applied config 启动 Mihomo，通过 readiness 后原子写回新 PID，再确认
   DNS 备份已持久化并接管原 UUID 服务；原服务已消失则跳过，不替换为新 UUID。
   重接管的备份持久化、设置或读回失败仍返回功能错误，不能报告 DNS 已就绪。

这个动作不停止 dnsmasq、不卸载 PF、不恢复 IPv4 forwarding，也不修改 Mac 静态地址或
router；系统 DNS 按上述顺序恢复与重新接管。若已启用系统代理协同，替代进程失败时先恢复启动前系统代理，避免端点
继续指向已停止的 mihomo；state 保持 Mihomo PID 为 0，便于再次执行恢复或完整
`stop`。旧事故日志不会被新进程清空。Control API 在 same-WiFi DHCP 拓扑中只允许 active、
client validated 或明确跳过客户端验收的接管阶段执行，且成功或失败都不改变 DHCP 恢复
状态机。替代进程必须通过 TUN readiness。

Helper 的重启信任检查不再要求 dnsmasq 二进制或未应用的设备策略文件存在；仍检查
Mihomo 可执行文件、已渲染配置、实际使用的 profile/工作目录及 Tailscale 路径。现有
profile digest、boot、PID 指纹和真实 `mihomo -t` 不变。该调整不代表已建立完整的 applied
配置清单：当前 `LoadRuntime` 的其他语义校验仍保留。

Control Service 每 5 秒巡检当前开机期间的 active runtime。DHCP 接管阶段允许恢复时，
发现 Mihomo 进程缺失就立即尝试重启，controller 的 `connection refused` 需要连续
两次观测确认。每次故障最多自动重启三次。第二、三次分别从上一次尝试完成起冷却
10 秒、30 秒，到期后在首次仍能确认故障的巡检中重试。第三次仍然失败时，状态转为
`failed`，连通性页显示手动恢复入口。连续两次健康观测才结束本次故障并重置次数。

Control Service 以网关 runtime 的启动时间识别同一次运行，在发起自动重启前先持久化
已用次数，命令完成后持久化下一次可重试时间。Control Service 自身重启时沿用同一次
网关运行的次数和冷却时间。如果上一次重启命令尚未报告结果，已预留的次数仍计入
总数，从重新接管时开始相应的冷却。缺少启动时间的旧 runtime 只能在内存中计数。

用户主动停止网关会取消待执行的重试。巡检只对当前有效的网关运行发起恢复。
配置或状态读取失败、上次开机留下的 interrupted runtime、其他生命周期操作占用，
以及不允许恢复的 DHCP 阶段都会中断连续观测，保留已用次数。
若进程仍在但版本或 TUN 查询超时，或启用透明代理时核心明确报告 TUN 已关闭，
该次观测不能确认健康，也不会单独触发自动重启。控制器拒绝连接仍按连续两次确认处理。

租约读取或坏行不决定网关生命周期状态。Status 保留可确认的 boot、进程和 runtime
结论，通过 `devices_error` 单独报告设备观测不完整；可解析的租约继续返回，数量不再
冒充完整结果。CLI、菜单栏与 Web 展示该区别，interrupted 清理入口保持可用。
runtime JSON 损坏或 boot 无法读取仍属于未知状态，不能降级成已停止。

## 配置修复与 DHCP 恢复

配置表单通过 `LoadEditable` 读取已有值，不以旧配置完整有效为前提；提交时按 revision
和生命周期锁防止覆盖并发修改，先合并替代字段，再完整验证新候选后原子保存。仅保存
拓扑字段不改 runtime/profile/cache 路径，也不启动核心，因此不要求先成功停止准备态；
后续启动仍须完成准备态资源交接。新候选无效时不替换原文件。

DHCP OFFER 探测和 Mac 自动 DHCP 恢复读取恢复配置，不依赖设备策略草稿或待部署的
DHCP 地址池。操作目标仍须为配置指定的非空接口；设置 DHCP 还核对当前网络服务实际
使用该接口，原有恢复阶段、OFFER/人工确认要求保持不变。

start、stop、reload、手动/自动 `restart-mihomo`、prepared policy workspace，以及所有
配置 apply/rollback 共享 Control Service 生命周期互斥锁。runtime 目录中的跨进程
advisory lock 还会排斥直接运行的 `sudo omg`；CLI 生命周期入口必须先根据 config 定位并
取得这把锁，再在锁内重新读取 desired config，然后才构造 Manager。不能先把配置读进内存、
等待锁、再启动旧 candidate。配置 apply 则从 revision 检查、prepared core 交接、候选写入、
真实校验、reload/start 到失败 rollback 全程持有同一把锁，不能在持久化和运行切换之间留缝。

App 的候选启动复用 Manager 生命周期：锁内检查 revision/停止状态、合成候选、停止 prepared
core，再确定 IPv6 自动解析和设备策略快照、执行既有预检、渲染并做一次真实 `mihomo -t`。
`StartCandidateLocked` 只在最终校验成功后、网络接管前调用配置提交。后续启动使用已生成文件，
不重新读取草稿。校验/提交失败保留旧 desired；提交后接管失败按原 rollback 恢复网络，保留
已验证的新 desired 供重试。已有运行中 reload/apply 的预校验和恢复契约不变。

候选启动动作上限为 110 秒，真实校验同时受动作 context 和 90 秒进程上限约束。Helper 连接
仍为 2 分钟，Web operation 仍为 3 分钟；不将所有操作扩大为多轮校验的预算。取消/超时后
不再提交或开始下一接管阶段；已发生的修改继续通过独立有界的 rollback 恢复。

Web GUI 的直接 start 也在锁内检查请求捕获时的 gateway state 仍是 stopped；策略页每次
read/select/test 同样绑定 captured running/stopped state。若外部 CLI 在请求排队期间改变
状态，本次请求必须要求刷新，不能把 running 快照中的空草稿误当成停止态配置。Control
Service 发现跨进程锁正在被外部生命周期命令持有时，把 Mihomo 缺失视为受控停机窗口，
不触发自动恢复。锁文件不保存状态，进程退出后以内核释放的文件锁为准，不能根据文件是否
存在判断忙闲。这个自动化只实现了窄的
Mihomo-only 重启边界；在真实 same-WiFi 断开/重连门槛完成前，不得把单元测试描述成物理
链路恢复已经验收。


## 验证入口

真实运行路径按 [验证门槛](../validation/test-gates.md) 选择；实现入口为 `internal/gateway/manager.go`。
