# Mac 系统 DNS 与 IPv6 TUN 契约

本页维护系统 DNS 的读取、写入、恢复及 host TUN 路由范围。

`local_system_dns.enabled` 默认开启，仅在 TUN 与自动路由同时开启时生效。
它把配置的 upstream interface 对应的 macOS 网络服务 DNS 设为
`114.114.114.114`。这个地址是进入 TUN DNS 劫持的目的地址，mihomo 的实际
`nameserver` / `proxy-server-nameserver` 等解析器仍来自受管或导入配置。
UDP 与 TCP 53 都必须被劫持。LAN 路由器和链路本地 DNS 不保证进入 TUN。

## 生命周期与所有权

启动在改变主机前读取网络服务 UUID、接口、自动/手动 DNS 与原服务器列表。
读取失败必须终止启动，不能当成“自动”。准备时若同 UUID 已有尚未恢复的备份，
复用其中的原值，避免把上次接管值或运行期间的外部修改覆盖到原备份。

原 DNS 按 service UUID 独立保存在 `runtime/system-dns-backups.json`，不依赖
运行状态 `state.json` 的寿命。等 mihomo TUN 与路由检查通过、DHCP/DNS 和 pf
就绪后，在每次 Enable 前确保备份及写入意图已原子持久化；备份保存失败则不写 DNS，
启动失败并执行完整 rollback。应用后读回网络服务 DNS，设置或读回失败也会使启动
失败并 rollback。`verified_at` 只表示本次成功读回的证据，不代表持续监控。

停止和回滚在关闭 DNS/TUN 前尝试按备份恢复原设置；`restart-mihomo` 在关闭旧引擎
前尝试恢复，新引擎就绪后确认备份已持久化再重新接管。引擎重启期间保留备份，
避免恢复成功后、重新接管前的中断遗失原设置。恢复直接写回备份，不要求
当前 DNS 仍等于接管值；运行期间由用户或其他软件改写的 DNS 也会被原备份替换。
按原 UUID 查找当前服务名，同 UUID 改名或接口编号变化不阻断；原 UUID 消失则跳过，
不会把旧备份迁移或写入同名的新 UUID 服务。Stop 和 rollback 将恢复成功或原服务
已消失的条目视为完成，从独立备份中移除。

所有 Stop、rollback、interrupted 清理中的 DNS 读取、写入或恢复失败都记录 warning，
继续其他资源清理，并允许在其他清理完成后删除 `state.json`。失败的独立 DNS 备份
保留供下次 Stop 重试，即使运行状态已不存在也会尝试恢复。引擎重启不因前置 DNS
恢复失败而中断，原目标未确认消失时仍在新引擎就绪后尝试重新接管；重接管的备份
持久化、设置或读回失败仍返回实际功能错误，不能报告 DNS 已就绪。
跨 boot 清理仍不向旧 PID 发信号、不改新 boot 的 pf/forwarding。DNS 恢复警告
不等于主机解析已恢复，也不提供引擎崩溃后的网络 kill switch。

只修改该服务的 DNS 服务器，不改搜索域、其他服务、系统 supplemental resolver、
`/etc/resolver` 或 mDNS。原解析器用于 `.lan`、`home.arpa`、私有反向域、该服务
搜索域的 `nameserver-policy`，以及订阅中显式声明为 `system` / `dhcp://system` 的
辅助与策略解析器（`default-nameserver`、`direct-nameserver`、`proxy-server-nameserver`、
`nameserver-policy`、`proxy-server-nameserver-policy`），保留显式导入的同名 policy。
默认 blacklist 和 rule 模式为私有域保留真实地址；whitelist 保留导入过滤语义。
主 `nameserver` 仅包含无参数的 `system` 或 `dhcp://system` 时，渲染阶段将它们展开为
接管前的有效 Mac DNS 地址，按原顺序去重。若已有显式主上游，保留显式上游并移除系统引用。
`fallback` 移除系统引用，移除后为空则省略整个字段。显式自定义 DNS 先于协同逻辑生效。
这些处理不改写订阅、已选来源或自定义 DNS 草稿。

DHCP 转手动 IPv4 前，Helper 从对应服务的 SystemConfiguration 读取自动 DNS 和搜索域，
在 runtime 的 `dhcp-dns.json` 中单独保存。仅当同一开机周期、服务 UUID、接口、手动 IPv4、
掩码、路由器匹配且没有手动 DNS 时复用。恢复 DHCP 后清理，下次切换前重新采集。
这些地址仅供解析使用，系统恢复仍按原始 `Servers` 执行，自动获取对应空列表。
来源卡片、预览、停机校验和准备态在主上游仅有系统引用时按需读取，运行中使用本次接管的原始快照。

停机校验和准备态未读取快照时暂时省略辅助与策略字段中的系统解析器。正式启动在写配置前读取
原 DNS，单独标记已完成捕获，重启引擎沿用运行快照。过滤自身、接管地址、loopback、
fake 地址和不可用地址并去重。原 DNS 不可用时保留同字段的显式上游，空的可选项省略。
省略 `default-nameserver` 会使用 mihomo 内置默认值。`x-opensurge-system-dns-adaptations`
区分延后、显式保留、移除、内置默认值、临时与正式回退，并记录实际绑定的上游。

`respect-rules` 开启或仍有 `proxy-server-nameserver-policy` 时，节点解析器不能为空。
若适配移除了唯一的系统上游，按 `nameserver`、`default-nameserver` 顺序选择首个可用的
直接 IP 端点。支持裸 IP、无参数 UDP/TCP、DoT（`tls://`）及 DoH（`https://`，保留路径与端口），
排除主机名、用户信息、查询参数、片段、分区地址和本地监听依赖。加密端点不参与自身 DNS 重写。无安全候选则
来源、预览和应用都报告字段与依赖。临时值仅进入渲染结果，正式启动优先绑定可用原 DNS。
原始字段与目标匹配的服务声明和来源跟随保留的 YAML 节点移动，新插入的地址独立标注为受管。

主上游只有系统引用且没有可用的原 DNS，或遇到 `system://`、`system#`、`system?`、
`dhcp://system#` 等含参数写法时，报告原值和字段位置。用户可在自定义 DNS 的合并模式中覆盖
`nameserver`，按需完全替代订阅 DNS，或关闭协同。旁路由和局域网 DHCP 接管的网络检查使用
已保存的网络设置、当前来源和已保存的两份草稿。准备恢复资料和更改 Mac 地址前都重新检查。
保存设置、放弃接管、停止和恢复都不依赖该检查通过。

订阅自身 DNS 的引用绑定发生在最终解析配置合成后，正式端点仍为受管的 1053，
不改变本页的系统 DNS 接管目的地址或恢复顺序。准备态如需自身 DNS，只开启同一核心的
私有 loopback DNS，不调用系统 DNS 协同；引用分类、歧义声明及就绪检查见
[profile 契约](mihomo-profile-overlay.md#dns-reference-composition-and-binding)。

## 文件式自定义 DNS 的双入口约束

来源页的自定义 DNS 先于系统 DNS 协同合成到同一份 Mihomo 配置，随后沿既有引用绑定和
生命周期处理。启用候选必须同时满足 TUN、自动路由、系统 DNS 协同及 dnsmasq 使用
`127.0.0.1#1053` 上游；不满足时可保存草稿，禁止应用，不自动修改网络设置。
自定义候选还会拒绝指回自身网关 DNS 监听的已知转发环；系统接管使用的公网目的地址
不等同于本地监听，显式引擎上游仍沿受管出站接口处理。

生效期间 dnsmasq 加入 `no-hosts`，系统 hosts 是否使用交给 Mihomo `use-system-hosts`；
自定义 hosts 非空时生成 `use-hosts: true`，同一草稿的显式 false 报冲突。关闭并应用后
恢复原 dnsmasq 行为，始终不修改 `/etc/hosts`。DHCP 的单标签、配置域及未来租约范围
继续由 dnsmasq 所有；自定义 hosts/policy/别名链的交集在应用前拒绝，不加入
`dhcp-ignore-names`，也不声称实现 DHCP 动态名称同步或 mDNS 接管。

保存草稿不改变运行态。通过既有启动或来源应用进行完整切换；来源应用的完整 reload
会重启所属 dnsmasq，避免沿用旧服务缓存。客户端 TTL 缓存仍由客户端管理。
普通上游解析与 Fake-IP 的 AAAA 服从 `dns.ipv6`；启用 hosts 后，显式 IPv6 映射优先于该
开关，关闭时仍可返回 AAAA。这是保留手工固定地址的预期行为，不表示 IPv6 路径已就绪。
若固定名称只应使用 IPv4，仅保留它的 IPv4 hosts 映射。

预览由 Helper 在私有临时目录中读取 root-only workspace base 并合成，仅返回 DNS 区块和
诊断，不修改敏感文件权限或应用配置。Control Service 与 Helper 必须配套支持该接口；细节见
[自定义 DNS 契约](mihomo-profile-overlay.md#file-based-custom-dns)。
Mac 和下游的运行证据分别判断，当前验收范围见
[证据入口](../validation/evidence-map.md#文件式自定义-dns)。

## 独立的 Mac IPv6 路径

`transparent.mac_tun_ipv6` 默认 `true`，旧配置缺省时保留原行为。开启时 Mac
系统 TUN 使用 `fdfe:dcba:9877::1/126`，不依赖 `dns.ipv6`、下游
`transparent.tun_ipv6` 或上游原生 IPv6 检测。关闭时显式生成 `inet6-address: []`
覆盖核心自带地址，并移除公网、fake IPv6 和 Tailnet IPv6 的系统 TUN 捕获路由及
本机 IPv6 来源规则；IPv4 和下游 RA/BPF packet 路径保持原行为。

该开关不改 DNS AAAA 或 mihomo 顶层 IPv6，也不禁用 macOS 原生 IPv6；关闭后
本机不能经 TUN 访问 fake IPv6 或 Tailnet IPv6，应用是否回退 IPv4 需实际验证。
保存后完整重启网关生效；单独重启 mihomo 使用 runtime state 中已应用的值。
Control API 旧客户端省略字段时保留当前设置。启动/Doctor 在关闭时仅检查 IPv4
路由，状态依据已应用的开关显示 disabled。

统一生成 `route-address`：普通 IPv4 捕获减去 LAN/私有例外；本机 IPv6 开启时加入公网 IPv6
`2000::/3` 与整个 fake IPv6 `/64`。Tailnet peer/subnet 精确路由中的 IPv4 始终保留，
IPv6 仅在本机 IPv6 开启时加入。
不能让 Tailnet `/128` 替代普通 IPv6，也不能经 IPSet 合并丢掉 `/32` / `/128`
优先级。link-local、multicast 和普通/下游 ULA 不加入 host 捕获。

目的 fake `/64` 路由与来源身份不同：Mac 规则只能匹配
`IN-TYPE,TUN + IN-NAME,DEFAULT-TUN + SRC-IP-CIDR,fdfe:dcba:9877::1/128`。
下游继续走 `opensurge-ipv6` / `IN-USER`，不得扩大 Mac source 匹配范围。

## 验证入口

启动与 Doctor 有限检查 DNS 捕获 IPv4、fake IPv4、fake IPv6 池两端和公网 IPv6
目标的实际路由接口。status/overview 只读轻量状态，不运行 route/scutil 扫描。
Doctor 另检查当前 DNS 是否仍为接管值；Web 的 DNS 状态明确写为“启动时已校验”。

`make test` 用于路由矩阵、DNS 备份持久化、读写失败、自动/手动设置恢复、服务 UUID
变化、引擎重启与跨 boot 清理的回归；是否实际通过须查对应执行记录。
标准 TUN gate 使用补丁核心。共享 L2 Lab 的 upstream 是没有 macOS 网络服务的
虚拟 bridge，因此该夹具关闭 Mac DNS 协同；真实系统解析由 isolated-LAN 的本机模式门槛
验证。完整网络回归还需基础 Lab、TUN 和受影响的下游 IPv6 拓扑门槛。

本机 DNS 与路由验收见 [本机模式门槛](../validation/test-gates.md#mac-本机模式隔离门槛)。实际运行结果须从对应 artifacts 核对；这些门槛不证明订阅稳定性或所有独立 DoH、VPN DNS、内容过滤扩展。
