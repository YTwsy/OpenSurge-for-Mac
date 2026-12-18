# Mihomo 1.19.35 与 TUN 协议栈回归

2026-12-19（Asia/Shanghai），在 macOS 14.8.5 Apple Silicon 上验证 OpenSurge for Mac
v0.3.4 的本地候选包。两个协议栈在独立 LAN、同网段 DHCP 接管和手动旁路三个虚拟拓扑
均通过 IPv4 主 TUN 和下游 IPv6 共存检查。默认保留 `mixed`。没有变更 PF 重组策略。

## 被测范围

- 应用取自 `d3c3d310d5cb26179c92cb5a4b78e6a8a7c3967a` 的干净导出，
  本地构建标识为 `v0.3.4-rc.1`、build 5。下列摘要只适用于本机未签名 PKG。
  截至 `c647b13` 的后续增量只涉及测试和 Lab。未安装 PKG，未替换本机服务。
- Go 1.25.3，Lima 2.1.3，socket_vmnet 1.2.2，dnsmasq 2.93，两个 Ubuntu arm64
  客户端。核心为 `1.19.35-opensurge.1`，上游 `af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0`，
  保留两份补丁，sing-tun v0.4.30。两个架构分别核对了解包核心与先前构建的字节一致性。
- 两个 PKG 均通过安装包验证脚本，`omg status -h` 显示安装路径。x86_64 由
  Apple Silicon 交叉构建，部分检查在 Rosetta 下执行，未做 Intel 真机网络验收。

| 架构 | 本地 PKG SHA-256 | 内置 Mihomo SHA-256 |
| --- | --- | --- |
| arm64 | `50dc4acd1330272523b858a6281971dc2a68506698eafc5428d7e837e5b2af21` | `b4c3e4cc3c3194f6643b3d21a8e45fdd04c15801f52c51bf29f939ffba1ecd54` |
| x86_64 | `42591079238016a2a8c7ae677c1776568c0d9e07d90f9c286040df9b2a876d63` | `dd4867cdf08cc91ea5911b152431e85fcaf36c3a85c89d9d728daf62ec0b9ab1` |

## 真实核心与控制面

- 通过补丁测试、构建缓存和打包检查、策略控制集成、全量 Go、控制面/网关/运行时竞态、
  桌面竞态、417 项 Web 测试、i18n、Web 构建及 13 项 Lab 单元测试。
- arm64 的 DNS 引用矩阵通过 10 项准备态和 10 项正式 1053 监听组合。
  两个架构均通过两栈各 4 种本机 IPv6 与 DNS 开关组合的隔离检查。无效文件描述符
  令 TUN 初始化失败时，状态没有误报活动协议栈。
- 两架构、两栈的受控 Tailscale 出站配置均能被核心解析。两者依赖同为
  `github.com/metacubex/tailscale@ff0ecd818181`，没有单独升级或补丁。
  仅验证配置、规则与授权逻辑。真实身份复用、MagicDNS、Peer、Subnet Route、
  Exit Node 和实际连接释放均未验收。

## 下游数据面

表中为通过的本地证据目录后缀，完整路径为 `artifacts/lab/20261219-<后缀>/`。
每项核对 arm64 核心版本与摘要。启用 TUN 时还核对 `tun-stack.jsonl` 的实际栈、
就绪状态和进程身份。除显式重载与重启外，起止 PID 与指纹一致。

| 门槛 | mixed | gvisor |
| --- | --- | --- |
| `lab-test-tun` | 004023 | 004031 |
| `lab-test-ipv6-userspace` | 004530 | 004601 |
| `lab-test-ipv6-same-wifi` | 004634 | 004705 |
| `lab-test-ipv6-same-lan` | 003941、004738 | 004009 |
| `lab-test-tun-imported-egress` | 004808、005743 | 005255、005758 |
| `lab-test-tun-device-policy` | 004958 | 005315 |
| `lab-test-tun-local-routing` | 005102 | 005411 |

另通过关闭透明代理的 `lab-test`（004751，DHCP、DNS、ICMP/NAT、直连和显式代理），
以及 mixed 的 `lab-test-tun-imported-profile`（004758）和
`lab-test-policy-workspace`（004935）。本机模式期间检查了系统 DNS 恢复、
重启、Rule/Global/Direct 与下游隔离。设备策略重载及本机重启均确认更换进程。

三种拓扑都使用客户端的 UDP/TCP DNS、到 fake IPv4 的实际路由及控制器连接记录，
逐项核对 IPv4 TCP 的 `DEFAULT-TUN`、源端口、目标、DIRECT 和受控 HTTP CONNECT。
下游 IPv6 另经 BPF 与 `opensurge-packet`，验证双向 TCP/UDP、HTTP/3 直连及
SOCKS5 UDP，HTTP-only 出口无法转发 QUIC。该路径本身不能证明主 TUN 的 TCP 栈。

## 手动旁路性能

待打包与全量测试结束后，按 mixed、gvisor、gvisor、mixed、mixed、gvisor 的顺序
重新启动并测量，证据依次为 005505、005534、005601、005629、005656、005725。
下表为每栈三轮中位数，括号内是各轮最小值至最大值。每轮单连接上传、下载各三次
4 MiB 取中位数，另开四路并发下载，均校验内容。吞吐单位为 Mbps。

| 栈 / 出口 | 单路下载 | 单路上传 | 四路下载合计 | 短 HTTP 请求 ms | UDP 往返 ms | 平均 CPU % | 采样峰值 RSS MiB |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| mixed / direct | 278 (269–316) | 176 (150–194) | 157 (140–163) | 2.18 | 0.56 | 46.25 | 37.90 |
| gvisor / direct | 195 (178–212) | 130 (130–153) | 264 (219–314) | 2.50 | 0.56 | 56.36 | 39.00 |
| mixed / proxy | 285 (255–288) | 156 (137–308) | 181 (162–508) | 2.63 | — | 43.06 | 38.50 |
| gvisor / proxy | 203 (190–338) | 113 (106–132) | 290 (190–309) | 6.05 | — | 51.82 | 40.60 |

每轮直连校验一个 64 字节、一个 3,256 字节和再连续 20 个 64 字节 UDP 数据报的摘要。
两个栈各 66 次均收到正确响应，延迟只统计每轮最后 20 次。没有抓取实际分片计数。
HTTP CONNECT 只测 TCP。每轮短 HTTP 请求为 10 次新连接。CPU 和 RSS 只采样主机
Mihomo 进程，窗口包括 guest 命令启动、DNS 和流量探测。

该夹具中 mixed 的单路吞吐较高，gvisor 的四路合计中位数较高，部分结果波动明显。
样本只覆盖本机与两个虚拟客户端之间的受控流量，不预测 WAN 性能或长期丢包率。

## 反复故障和人工停机

使用隔离 Lab 目录、直接控制模式、独立令牌、真实 CLI 和控制 API。每次确认
Lab 核心的执行路径、父子进程、PID、指纹、参数、配置与摘要后，发送 SIGTERM。
共 9 次进程退出和 6 次成功自动恢复。没有向已安装核心注入故障。

1. `mixed` 的前三次恢复约在演练第 6、21、56 秒完成。检查持久化冷却为
   10 秒和 30 秒，5 秒轮询使观测间隔更长。第四次退出后状态保持
   `failed/process_missing`，继续观察一个轮询周期未出现第四次重启。
2. 通过 API 停止，带配置版本保存 `gvisor` 后启动。CLI 读到新运行周期的
   `tun=ready` 和 `tun_stack=gvisor`。
3. 在两个运行周期的 10 秒、30 秒冷却窗口分别发起停止。两次均观察到原截止时间
   后 6 秒，重试预算已清除，网关没有自行启动。

演练使用 `--direct-root`，实际故障退出、界面导航与下游数据面分项验证。
未端到端操作安装版 Helper 和桌面 App，未复现 [#122 原始触发流量](issue-122-mixed-tun.md)。

## 复测与限制

- 高并发时曾在假 dnsmasq 参数尚未写入时超时，Sniffer 在控制器就绪而转发尚未
  就绪时收到 EOF。调整假进程原子写入及受控代理就绪探测，保留业务断言。
  两项均各连续通过 10 次。打包在限制 Go 并发后完成。
- 修正了探针端口字符串、Linux 单个命令行参数过长和跨轮次出口缓存的问题。
  早期测试在进入直连阶段前就发出了 CONNECT，核对选择缓存后在普通导入门槛
  显式选择 DIRECT。准备态交接仍由集成测试自行验证缓存并切回 DIRECT。
- 公网验证用了直连预检可达的 `example.com` 和 `www.apple.com.cn`。出现过
  出口建连超时，策略工作区在相同站点复测通过。公网失败和本地受控探针分开记录。
  结果不覆盖真实订阅、物理 Wi-Fi 竞争 RA 或任意公网路径。

## 清理

两台 Lima 客户端均已停止，Lab helper 网络已关闭，Lab PF anchor 已卸载，
没有残留 Lab 运行状态。原安装版网关恢复为 running，TUN 恢复为 ready。
配置文件 SHA-256 未变。对照启动前的网关、运行周期状态、Mihomo、TUN、PF、
转发、DHCP、系统 DNS、IPv4/IPv6 接管与本机 TUN IPv6 共 11 项，全部一致。
