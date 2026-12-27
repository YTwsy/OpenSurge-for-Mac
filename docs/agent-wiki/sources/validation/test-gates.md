# 验证门槛与结论范围

本页按改动说明检查入口、通过标准与结论边界。自动化断言由
[Makefile](../../../../Makefile)、[Lab runner](../../../../tests/lab/lab.sh) 和各测试维护，
不在这里复制完整断言清单。环境准备与清理见 [Lab 运行](lab-gates.md)，
历史执行结果经 [证据入口](evidence-map.md) 定向读取。

高风险网络改动需要对应路径的实验室验证，单元测试不能替代。结论必须明确本次实际
运行的检查、被测版本与覆盖范围；GUI、构建与发布结果不扩大网络证明范围。

打包缓存改动运行 `python3 tests/packaging/test_mihomo_cache.py`，也包含在
`scripts/check-gui-packaging.sh` 中。它以临时源码归档和假 Go 工具验证命中、输入失效、
摘要损坏、缺失来源记录及失败不发布。真实核心另验证一次冷构建、相同输入命中及
命中后二进制 IPv6 隔离检查；这些检查均不创建系统 TUN，不替代网络门槛。

## 快速门槛

普通 Go 代码、解析与生成逻辑默认运行 `make test`（`go test ./...`），与后端 CI 一致。
Web 交互与文案按范围运行 `make web-test`，前端源码变化同时 `make web-build` 更新嵌入资源。原生桌面运行
`make desktop-test`。这些通过不证明真实网络、原生界面或安装。Go cache 权限受限时可把
`GOCACHE` 指向 `/private/tmp` 的专用路径。

## Host-network 门槛

启动等待与回滚状态一致性的隔离检查可运行：

```sh
OMG_PREPARED_MIHOMO_BINARY="$PWD/runtime/release-tools/bin/mihomo" \
  go test ./internal/mihomo -run '^TestStartupReadinessRealCore$' -count=1
```

该测试用 2.5 秒可控启动延迟调用正式 `Manager.StartContext`，仅开启随机 loopback
controller，并检查停止后监听释放。普通 Go 回归另覆盖 deadline、取消、提前退出、残留
进程所有权、来源事务与 DHCP 恢复阶段；这些结果用于等待/状态逻辑验收，不证明 DHCP、
PF/NAT 或 TUN 数据面。是否需要进一步网络门槛按本次改动与要声明的能力范围确定。

订阅自身 DNS 与准备态的隔离真实核心检查：

```sh
OMG_PREPARED_MIHOMO_BINARY="$PWD/runtime/release-tools/bin/mihomo" \
  go test ./internal/mihomo ./internal/controlapi -count=1
```

`TestSystemDNSApplyStoppedRealCore` 走停机来源应用事务和模拟原 DNS 快照后的正式配置校验，
覆盖节点 DNS 依赖与订阅刷新后的完全替代。`TestSystemDNSRealCore` 对停机、捕获到可用地址、
捕获地址被过滤三种状态校验正式配置并启动隔离准备态核心。独立解析器用 loopback DNS
查询记录和后续 CONNECT 尝试核实身份，不修改 Mac DNS。请使用当前 `scripts/build-opensurge-mihomo.sh`
校验的核心，避免复用其他版本的同名文件。

其中 `TestDNSReferencesRealCore` 默认只运行准备态矩阵：IPv4/IPv6 引用形式、UDP/TCP、
节点解析 policy、全局附加配置开关，使用全新临时缓存与受控上游/节点/Provider，并核对 hosts 别名、
真实地址过滤、普通 Fake-IP 和停止后监听释放。`TestPreparedDNSBindRaceRealCore` 验证
TCP 或 UDP 被竞争占用时的失败判定、清理和有界重试。测试不会停止已有网关。

正式 DNS 1053 空闲时额外设置 `OMG_DNS_REFERENCE_GATEWAY_CORE=1`，运行同一矩阵的
正式配置核心分支；占用时明确失败并保留现有服务。默认矩阵也用真实核心校验正式配置
语法，但语法检查不证明端口绑定成功。正式分支复用 Manager 的 DNS 就绪检查，不启动完整 Gateway Manager，
不接管 DHCP、pf、TUN 或系统 DNS，因此不能替代下列 host-network/TUN/workspace 门槛。

涉及 DHCP/DNS、mihomo 进程或配置生成、PF/NAT、IPv4 forwarding、rollback、网关生命周期
清理、Lab 拓扑或 runtime traffic defaults 的改动时，使用 `make lab-test` 验证 host-network 路径。
通过要求 Lima 客户端取得 DHCP/DNS、完成 ICMP/NAT、直连和 mixed-port HTTPS，并恢复
被接管的主机资源。运行前读取 [Lab 前提](lab-gates.md)，每轮检查当次 artifacts，收尾执行
`make lab-down`、`make lab-status`。未完成清理不能记为完整通过。

## Sniffer real-core

```sh
OMG_PREPARED_MIHOMO_BINARY="$PWD/runtime/release-tools/bin/mihomo" \
  go test ./internal/mihomo -run '^TestSnifferRealCore$' -count=1
```

该门槛使用正式渲染器生成的 Sniffer 和规则配置，仅把监听隔离到随机 loopback
端口并关闭 DNS。客户端通过 SOCKS5 提交真实 IP，再发送 HTTP Host 或 TLS SNI；
断言关闭时走兜底、开启后命中域名规则，并通过受控 CONNECT 出口与连接元数据核对
原始目标 IP 未被改写。覆盖 HTTP 80/8080、TLS 443/8443 及范围外端口的负对照。
不依赖公网或接管当前网关，不证明真实 TUN/LAN、QUIC 或 ECH 路径；对应端到端
声明仍需透明代理门槛或明确限定范围的真实设备验证。

## 局域网管理

认证和监听契约先运行 `make test`、`make web-test`、`make web-build`、`make desktop-test`
以及 `go test -race ./internal/controlapi -run '^TestLAN'`。回归覆盖默认关闭、私有密码哈希、
本地/局域网凭据隔离、真实前缀与 peer、Host/Origin、限速、过期/退出/改密撤销、SSE 关闭、
监听失败、本地可恢复性、地址变化暂停与旧请求竞争。UI fixture 另检查手机尺寸登录、
改密/退出、设置草稿冲突、二维码只含实际地址、HTTP 的 operation ID 后备。

快捷域名的隔离真实 DNS 检查：

```sh
OMG_SHORTCUT_DNSMASQ_BINARY=/absolute/path/to/dnsmasq \
  go test ./internal/controlapi -run '^TestLANShortcutRealDNSMasq$' -count=1
```

它只在临时 loopback 高端口启动 dnsmasq 和别名解析器，验证 UDP/TCP 转发、当前管理地址
及关闭后的 TTL 0 行为，不运行 DHCP、Helper 特权端口、PF 或 TUN。`TestLANShortcut*`
另覆盖 Host/peer/方法边界、固定跳转目标、部分绑定回滚、Helper 断连与 IP 入口故障隔离。
真实 LAN 还应从客户端打开 `http://open.surge/`，核对 302 的 Location、登录，以及占用
80 端口后 IP 入口仍可用；这不能由隔离 DNS 测试替代。

这些结果不证明物理设备可达性。真实 LAN 验收必须记录被测提交、macOS/浏览器与拓扑，
由同网段另一设备扫码后登录，验证读状态、修改策略与退出；另从不允许的子网连接，
验证地址/前缀变化后的暂停、端口释放与本机恢复，以及 Control Service 重启后重新登录。
远程启停、DHCP 恢复或配置应用还须结合 `make lab-test`，涉及透明代理时补
`make lab-test-tun`，核对 operation 结果与清理。不能以浏览器页面成功代替数据面证据。

## 策略控制面门槛

`TestPreparedProviderIdentityRealCore` 使用上述 `OMG_PREPARED_MIHOMO_BINARY`，
需要包含组成员来源补丁的核心（从 `1.19.35-opensurge.2` 开始）。
在无接管的准备态中，用两个来源不同、名称相同且包含空格、斜杠和百分号的节点，
验证组内顺序、选中来源、一次成功与一次失败，以及刷新后各自的历史记录。
测试请求仅使用本地回环服务。GUI 安装包构建会用实际入包核心运行此检查。

`make policy-control-test` 启动真实 Mihomo 与 CLI，不开启 DHCP、PF、TUN，也不需 sudo。
用于策略/Provider API、选择缓存、本机模式协调与出口名称失效处理。通过要求真实核心的
选择、重启持久化、provider 读取/更新与候选回退符合 [profile](../decisions/mihomo-profile-overlay.md)
和 [设备策略契约](../decisions/device-policy-overlays.md)，本机模式不泄露内部 selector，
HTTP-only Global 的 UDP fail closed。它不能替代下游身份、DHCP/DNS 或真实 TUN 数据面。

## 下游 IPv6 门槛

修改下游 IPv6 RA/SLAAC/RDNSS、BPF broker、patched mihomo packet listener、设备身份
或停止撤销时，按拓扑运行对应门槛，才能宣称对应 host-network IPv6 路径已验证。

| 拓扑 | 入口 | 必须证明的范围 |
| --- | --- | --- |
| 独立下游 LAN | `make lab-test-ipv6-userspace` | 自动 RA/SLAAC/RDNSS、两设备 MAC/InUser 策略与停止撤销 |
| 同 LAN DHCP 接管 | `make lab-test-ipv6-same-wifi` | 共享 L2 前提、IPv4 绕行设备的 IPv6 REJECT、另一设备继续正常出站 |
| 手工旁路 | `make lab-test-ipv6-same-lan` | 手工 ULA、link-local 网关/DNS、不发布 RA及停止清理 |

三条门槛均要求真实 BPF packet path 的 TCP、UDP、QUIC-shaped carrier 与受控 HTTP/3-only
请求/响应，并核对 `/api/v1/connections` 的双栈设备归属。HTTP/3 不允许 TCP/HTTP2 fallback，
要求 DIRECT、SOCKS5 UDP 与 HTTP-only REJECT 分支各有对应证据。关闭后撤销拥有的路由、
alias、broker/socket 与 state；客户端允许按 RFC 4862 暂时保留 deprecated SLAAC 地址。

同一轮还要独立验证第二台 VM 的 [IPv4 主 TUN 路径](#主-tun-协议栈对照)。
下游 IPv6 的 `opensurge-packet` listener 始终使用自己的用户态协议栈。
仅通过 IPv6 业务不能证明 `transparent.tun_stack` 已切换。

QUIC-shaped 数据只证明 carrier；受控 HTTP/3 不证明所有协议版本、0-RTT、迁移或公网代理
组合。Unix 注入单测不代替 BPF/RA。完整运行规则见 [IPv6 契约](../decisions/downstream-ipv6-takeover.md)。

真实订阅和公网出口是独立补充，不替代受控门槛：

```sh
sudo -v && \
  OMG_LAB_IPV6_REAL_PROFILE=/absolute/path/to/profile.yaml \
  make lab-test-ipv6-imported-egress
```

要求 `tun_ipv6: auto` 的原生上游条件成立，分别验证受测 VM 的域名 REJECT、DIRECT IPv6
HTTPS/UDP 和真实叶子节点的 fake-AAAA/IPv6 字面地址路径；节点先通过 SOCKS5 UDP
ASSOCIATE 探测。Mac 与 DIRECT 客户端回显须落在上游 GUA，不要求隐私地址逐 socket 相同。
下游仍是 ULA，DIRECT 由 Mihomo/gVisor 建立新 socket，不是运营商委派 GUA 的原样转发。

订阅仅复制到 `0600` runtime；artifact 只留脱敏证据，不能含订阅、完整配置、原始日志、
selector 输出或 cache，并扫描凭据/节点标识。确认 stop 成功后再删除 runtime secrets；
清理失败保留私有恢复材料并记录失败。

## 物理设备与同 LAN 入口

物理客户端的命令、通过标准、主动 OFFER 与完整恢复统一见 [物理网络验收](physical-network.md)。
确定性 Lab、人工客户端和 ADB 结果分别记录；不互相替代。

## 透明代理门槛

涉及透明代理的改动，需要运行 `make lab-test-tun` 才能宣称 TUN 透明代理路径已验证；
导入配置、出口切换与准备态另按下表选择对应门槛。

| 改动范围 | 入口 | 通过标准与限制 |
| --- | --- | --- |
| TUN 接入与 readiness | `make lab-test-tun` | 客户端无显式代理，HTTPS 出现在 TUN 日志，停止后资源与 state 清理 |
| imported profile 合成 | `make lab-test-tun-imported-profile` | imported overlay 在 TUN 下工作；fixture 的 MATCH,DIRECT 不证明远端代理 |
| provider 与策略切换 | `make lab-test-tun-imported-egress` | DIRECT 阶段代理无命中，切换后新请求命中 egress-proxy 且出现 CONNECT |
| prepared workspace 与 App 候选启动 | `make lab-test-policy-workspace` | 预览不改 desired，最终校验一次，准备态交接、选择缓存与两设备 TUN 出口/清理正确 |

受控 CONNECT proxy 的 DNS 与上游 socket 必须绑定真实上游接口，防止重入待测 TUN。
prepared gate 不证明原生 UI 或真实 Tailnet Exit Node；CLI 持久化配置路径由 imported-egress
覆盖。退出准备态的进程/cache 所有权与候选事务见 [profile 契约](../decisions/mihomo-profile-overlay.md)。

出口失效的准备态真实核心回归可以单独运行：

```sh
OMG_PREPARED_MIHOMO_BINARY="$PWD/runtime/tools/bin/mihomo" \
  go test ./internal/controlapi -run 'TestPolicyWorkspaceMissingDeviceEgressRealCore$' -count=1
```

它检查连续预览、回退与原选择恢复，仅开放随机 loopback controller，不接管主机网络。

标准 TUN Lab 关闭系统代理协同。若要证明解决 Network Extension 冲突，需在真实 Mac 上
保留冲突扩展，记录原 HTTP/HTTPS/PAC/自动发现状态，对比 TUN-only 与协同开关的目标应用
访问，再 stop 确认恢复。mock `networksetup` 和关闭协同的 Lab 不证明该兼容结论。

### 主 TUN 协议栈对照

按 [Lab 前提](lab-gates.md) 启动 VM 后，用同一个已校验的候选核心依次运行两栈。
例如测试同口手工旁路时执行以下命令。

```sh
export OMG_LAB_MIHOMO_BINARY=/absolute/path/to/candidate/mihomo
sudo -v && OMG_LAB_TUN_STACK=mixed make lab-test-ipv6-same-lan
sudo -v && OMG_LAB_TUN_STACK=gvisor make lab-test-ipv6-same-lan
```

同样分别运行 `lab-test-tun`、`lab-test-ipv6-userspace` 和 `lab-test-ipv6-same-wifi`。
核对每轮 artifact 里的核心架构、版本和 SHA-256。所有 TUN 门槛都要求 CLI 读到
Mihomo `/configs` 的 TUN 已启用且实际栈与请求一致，见 `tun-stack.jsonl`。
对照运行前后 PID 和进程启动指纹。显式 reload 和 restart-mihomo 要求更换进程，
其余阶段出现意外重启即失败，避免自动恢复掩盖崩溃。

三个受控 IPv6 拓扑在原有断言后，通过第二台 VM 分别用 UDP 和 TCP 向网关查询
相同的 fake A，核对路由和源地址。VM 直接连接该地址，依次验证 DIRECT 与受控
HTTP CONNECT。源站在返回前核对 `/connections` 的 `DEFAULT-TUN`、IPv4 源地址、
端口、域名、fake-IP 和出口。额外核对代理只在切换后收到 CONNECT、直连 UDP
摘要一致。证据分别保存在 `egress/tun-ipv4-direct.json` 和 `egress/tun-ipv4-proxy.json`。

同口手工旁路额外校验 3,256 字节合法 UDP 数据报和之后的 20 次小包往返。
每种 TCP 出口各记录 10 次新连接的 HTTP 请求时间、单连接上传与下载各三次
（每次 4 MiB）、四路并发下载总速率，并校验内容。CPU 时间差与 RSS 采样仅覆盖
Mac 上该 Mihomo 进程，采样窗口含启动 guest 命令、DNS 及业务请求。数据适用于
同一台机器和同一夹具下的粗略比较，不设硬性性能阈值，不推断公网吞吐。
UDP 摘要只证明业务完整性，确认实际分片数量仍需独立抓包。

## Mac 本机模式隔离门槛

修改本机身份、Rule/Global/Direct、系统 DNS 或本机与下游隔离时，运行
`make lab-test-tun-local-routing`。通过要求本机选择改变而下游保留其设备/网关规则，
HTTP-only Global 的 UDP 拒绝，系统 TUN 的 IPv4/IPv6 精确来源不会匹配 packet listener。
开启 AAAA 的无原生 IPv6 场景也需真实探针；范围以 [本机路由](../decisions/local-mac-routing-modes.md)
与 [系统 DNS 契约](../decisions/local-system-dns-coordination.md) 为准。

`transparent.mac_tun_ipv6` 关闭/开启需复验完整重启后的 host TUN 地址、路由、
本机 IPv4 连通性和停止清理；关闭时不应存在公网、fake 或 Tailnet IPv6 捕获，
下游 IPv6 listener 与设备规则需保持独立。隔离解析检查
`OMG_PREPARED_MIHOMO_BINARY=... go test ./internal/mihomo -run TestMacTUNIPv6ConfigRealCore -count=1`
检查本机开关与 DNS AAAA 的四种组合：显式空地址不得回填，开启时地址不得丢失。
配置保留 `tun.enable: true`，但提供无效文件描述符且关闭自动路由，要求核心在创建
接口前报错；不创建系统 TUN。打包必须针对即将入包的二进制运行该检查。
核心构建另运行 overlay 中的 `TestOpenSurgeIPv6WithoutNativeUplink`，注入无原生
IPv6 的检测结果，避免宿主已有 IPv6/TUN 掩盖冷启动缺陷；覆盖 DNS、本机、下游与
顶层开关的独立性。两层检查均不替代该网络门槛或夸克等实际应用的 IPv4 回退验收。

使用发布同源的 patched Mihomo，不能退回引导用的上游 v1.19.27。系统 DNS 验收要求
`getaddrinfo` 随机新域名返回 fake A/AAAA、系统代理关闭、UDP/TCP DNS 捕获、Mihomo 重启
后再次接管和 stop 恢复原设置。结合下游 IPv6 门槛才支持完整的本机/下游隔离结论。

## 每设备策略门槛

reservation、模式、selector、规则或连接刷新数据路径使用 `make lab-test-tun-device-policy`。
通过要求两 VM 的跨第三段 `/22` 租约和 applied 身份成立，跟随/独立模式、出口切换、重载、
UDP REJECT、旧 LAN dormant 设备排除均符合契约；设备刷新只关闭目标设备，共享组刷新
只关闭实际经过该组的连接。Mac 的 mixed-port 样本不代替系统 TUN 身份验收。
规则集/模版仅改变编译时由 `make test` 覆盖，不为每条用户规则重跑 Lab。

真实双设备、主动 OFFER 与恢复命令见 [DHCP 接管验收](physical-network.md#局域网-dhcp-接管)。
身份是路由归属，不是防 MAC spoofing 认证；已知结果与未覆盖范围见 [证据入口](evidence-map.md#物理网络)。

## Tailscale 出站门槛

```sh
OMG_LAB_TAILSCALE_PEER_AUTH_KEY_FILE=/private/path/peer.key \
OMG_LAB_TAILSCALE_OPEN_SURGE_AUTH_KEY_FILE=/private/path/managed.key \
make lab-test-tailscale
```

首次注册 peer VM 与 managed tsnet：one-off key 使用两个仓库外 `0600` 文件；可复用且非
Ephemeral 的 key 可共用文件。身份持久化后复跑不再需要对应 key。Mac 原生 App 必须
Running 且未使用 Exit Node；peer 只使用 Lima NAT/control NIC，不能经待测下游网络。

通过要求 peer IPv4/MagicDNS 的 TCP/UDP 与来源授权都在真实 Tailnet/TUN 上成立：授权
请求来自同一托管身份，未授权请求 REJECT，不能借用本机原生 route。App 在线提示仅为
advisory；应用路径由 peer 观察与 Mihomo action 证明。停止清除 runtime，artifact 不含
Auth Key、Tailnet 地址、完整配置、原始日志或 tsnet state。完整断言由 Lab runner 维护。

这条门槛不证明远端 Subnet Router、公网 Exit Node、Headscale 或全部 NAT/DERP 组合。
这些路径需补充真实远端验收：

1. 远端 LAN 的 SOCKS5 服务须经已批准子网路由可达；IPv4 重叠时配置 4via6 目标。
2. 启用托管 Tailscale、接受路由与对应 MagicDNS 后缀，分别授权本机和下游。AAAA 与下游 RA 接管分开判断。
3. 分别从 Mac 与下游终端执行请求；`socks5h` 让远端服务解析目标站点，服务域名仍由客户端解析，`--noproxy ''` 排除代理例外。
4. 同时检查 SOCKS5 握手、TLS 校验、HTTP 结果、受测来源与 Tailscale action。若需确认具体远端转发节点，另取路由或抓包证据。
5. 公网 Exit Node 单独选择默认出口，移除上述显式 SOCKS5 代理后再验收 HTTPS、出口与日志；子网成功不替代默认出口。

角色和授权见 [Tailscale 契约](../decisions/tailscale-outbound.md)，实际结果见 [证据入口](evidence-map.md#tailscale)。

## same-WiFi 上游断链恢复门槛

需要物理 Wi-Fi 断开/重关联证据时，执行 [断链恢复方法](physical-network.md#物理上游断链恢复)。
单测仅证明恢复事务与锁，虚拟 LAN 不代替物理链路、睡眠或重启恢复。

## 合盖运行门槛

单元和打包检查覆盖 lease、marker 所有权、外部 SleepDisabled 拒绝接管及异常恢复。
正式声明仍需在安装环境按 Mac 型号、macOS 和电池/电源分别检查：启用后合盖继续运行，
关闭后恢复睡眠，Control Service kill、Helper kill 和系统重启后恢复，并记录 `pmset -g`
的 SleepDisabled。保持通风，不在包内测试。具体契约见 [睡眠接管](../decisions/lid-closed-sleep-prevention.md)。

## 桌面构建与安装门槛

打包脚本、生产 bundle、登录项、真实 PackageKit 与各 macOS/架构的检查统一见
[桌面与安装验收](desktop-smoke.md#安装验收)。实际覆盖与未覆盖见 [证据入口](evidence-map.md#桌面与安装)。

## 桌面交互

原生窗口、菜单栏、会话与固定能力按 [desktop smoke](desktop-smoke.md) 检查。
fixture、实际安装和 host-network 分别限定结论。

## 结果与维护

执行记录、证据回写与归档统一遵循 [Wiki 维护规则](../../README.md#阅读与维护)。
