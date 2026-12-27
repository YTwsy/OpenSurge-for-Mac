[简体中文](#v036-主要变化相对-v035) · [English](#english)

> **v0.3 series codename · Verdilion**

### v0.3.6 主要变化（相对 v0.3.5）

OpenSurge for Mac v0.3.6 集中修复 Mac 系统 DNS 协同与订阅解析器冲突、桌面端本地 YAML 导入失败，以及全订阅节点策略组无法在 UI 内测速的问题，并加固了启动监听与配置兼容性检查。感谢 @houyuting0222 在 [#137][i137] 中反馈并验证修复，以及 @miyao-git 在 [#138][i138] 和 [#139][i139] 中提供详细复现、代码分析并验证修复。

- **改进 Mac 系统 DNS 协同与自定义 DNS 替代（[#137][i137]）。** 自动适配订阅中的 `system` / `dhcp://system` 解析器：主 `nameserver` 仅有系统解析器时沿用接管前的原 Mac DNS（含局域网 DHCP 接管切换手动 IPv4 前自动记录的原 DNS）；已有显式上游时优先保留显式上游；辅助与策略解析器优先绑定原 Mac DNS，并在 `respect-rules` 或节点解析策略需要时使用直接 IP（含 IP 形式 DoT/DoH）引导上游。来源卡、预览与网络设置接管前检查提前提示 DNS 冲突并引导至「自定义 DNS」，支持新增的「完全替代订阅 DNS」模式（切换或刷新订阅后保持生效）。
- **修复桌面端本地 YAML 导入报 `multipart: NextPart: EOF`（[#138][i138]）。** 桌面 App 在跨 WebView 传输前完整读取并校验本地 YAML 字节与 multipart 边界，修复点选和拖拽导入失败的问题，并为后端 multipart 封装头部保留额外空间以完整支持 10 MiB 配置文件。
- **支持全订阅节点策略组测速并区分同名成员（[#139][i139]）。** 随包核心更新至 `1.19.35-opensurge.2`（新增组成员来源补丁），策略页和设备出口选择器支持发现并逐项检测仅存在于订阅 provider 中的叶子节点，可区分多个订阅中的同名节点并独立记录测速进度与历史；未测速节点不再仅凭内核初始标记显示为可达。
- **加固配置兼容与启动检查。** 支持导入 `sub-rules`、处理来源中 `dns.enable: false` 下的空 `nameserver` 列表，并按资源 URL 与请求头隔离 HTTP Provider 缓存路径；接管与启动阶段校验 `mihomo` 端口可用性、新进程监听归属及受管 DNS 的 UDP/TCP 响应。

### 升级前

- 如果 OpenSurge 仍在提供 DHCP，请先安排好其他设备的网络接入，再到「网络设置」停止网关。若无法安全确认运行状态或清理失败，安装会暂停。请保留配置和恢复资料，查看安装日志中的 OpenSurge 错误。
- 从旧版或 `v0.3.6-rc.1` 升级无需先卸载，直接运行正式版安装包即可保留现有配置与数据。安装成功后网关保持停止，需重新打开 `/Applications/OpenSurge.app` 手动启动（若使用浏览器控制台请刷新页面）。
- 如果此前为绕过 [#137][i137] 手动关闭了 `local_system_dns.enabled`、改写过临时配置或启用了排查草稿，升级后会保留原设置，请在「网络设置」重新开启并核对来源与自定义 DNS 草稿；若此前已在局域网 DHCP 接管模式下切到手动 IPv4 且未填写系统 DNS，建议恢复一次自动 DHCP 后重新接管，或在自定义 DNS 中显式指定上游。
- 因 HTTP Provider 缓存路径按来源隔离，升级后首次打开策略页或启动网关时可能需要联网重新拉取一次订阅节点。
- [完整变更 v0.3.5...v0.3.6][changes]

### 下载安装包

向下滚动到本页底部的 **Assets（资源）**，展开后按你的 Mac 芯片下载对应的 **`.pkg` 安装包**。

| Mac 类型 | Assets 中的安装包 | 最低系统 |
| --- | --- | --- |
| Apple Silicon（M1 及更新芯片） | **Apple Silicon 安装包**（文件名以 `arm64-unsigned.pkg` 结尾） | macOS 13+ |
| Intel Mac | **Intel 安装包**（文件名以 `x86_64-unsigned.pkg` 结尾） | macOS 13+ |

不确定芯片类型时，点击左上角 ** → 关于本机**，查看“芯片”或“处理器”。`Source code (zip)` 和 `Source code (tar.gz)` 是源码，安装 App 无需下载。

> 安装包未进行 Developer ID 签名或 notarization。从 GitHub 下载后，可使用 `SHA256SUMS` 和 GitHub 构建来源证明核验安装包。

### 安装

1. 下载与你的 Mac 芯片匹配的安装包。
2. 双击安装包。如果 macOS 阻止打开，请进入**系统设置 → 隐私与安全性**，选择**仍要打开**并完成身份验证，然后重新打开安装包。
3. 安装完成后，从 `/Applications` 打开 **OpenSurge**。

安装完成后，网关保持停止。请在 OpenSurge 中手动启动网关。

<details>
<summary>校验下载文件（可选）</summary>

下载 `SHA256SUMS`，运行 `shasum -a 256 安装包名称`，并与文件中的对应记录比较。

也可以使用 GitHub CLI 核对安装包的构建来源。

```sh
gh attestation verify OpenSurge-for-Mac-*-arm64-unsigned.pkg \
  -R YTwsy/OpenSurge-for-Mac
```

Intel 安装包请将命令中的 `arm64` 替换为 `x86_64`。

</details>

### 许可证

OpenSurge for Mac 自有代码采用 `GPL-3.0-only`。安装后可在 `/Library/Application Support/OpenSurge/share/licenses/` 查看第三方许可证、声明和对应源码链接。

- [OpenSurge-patched Mihomo `1.19.35-opensurge.2` 的上游基线源码][mhsource]
- [dnsmasq 2.93 源码][dnsmasq]

---

## English

### v0.3.6 highlights since v0.3.5

OpenSurge for Mac v0.3.6 addresses Mac system DNS coordination conflicts with subscription resolvers, desktop local YAML upload failures, and disabled delay testing on subscription-only policy groups, while hardening startup listener and profile compatibility checks. Thanks to @houyuting0222 for reporting and verifying the fix in [#137][i137], and to @miyao-git for the detailed reproducers, code analysis, and verification in [#138][i138] and [#139][i139].

- **Improved Mac system DNS coordination and replacement DNS ([#137][i137]).** Automatically adapts `system` and `dhcp://system` resolvers in subscriptions: when primary `nameserver` contains only system resolvers, OpenSurge reuses the pre-takeover Mac DNS snapshot (including DHCP DNS captured before switching to manual IPv4); mixed lists preserve explicit upstreams; auxiliary and policy resolvers bind to the original Mac DNS or safely bootstrap with a direct IP resolver (including literal-IP DoT/DoH) when required by `respect-rules` or node policies. Source cards, previews and Network Settings preflight checks now report DNS conflicts early with shortcuts to Custom DNS, including a new **Replace subscription DNS** mode that persists across source switches and refreshes.
- **Fixed desktop local YAML import failing with `multipart: NextPart: EOF` ([#138][i138]).** The desktop renderer now reads and verifies disk-backed YAML bytes and the matching multipart boundary before crossing the WebView transport, fixing both picker and drag-and-drop imports, while reserving envelope overhead in the Control Service so full 10 MiB profiles succeed.
- **Enabled testing for subscription-only policy groups and same-name members ([#139][i139]).** Bundles updated `1.19.35-opensurge.2` with the group member provider patch so Policies and device outlet pickers discover and probe provider-only leaf nodes, distinguish same-name nodes across multiple providers with separate progress and history, and keep untested nodes from showing as reachable before a probe runs.
- **Hardened profile compatibility and startup checks.** Imports `sub-rules`, treats empty `nameserver` lists under `dns.enable: false` as managed defaults, and isolates HTTP provider cache filenames by provider identity and headers. Takeover and startup now verify `mihomo` port availability, child PID socket ownership and managed UDP/TCP DNS readiness.

### Before upgrading

- If OpenSurge still serves DHCP, arrange connectivity for other devices before stopping the gateway in Network Settings. Installation pauses if the runtime cannot be safely identified or cleanup fails. Keep your configuration and recovery records, and check the installation log for OpenSurge errors.
- Upgrading from an earlier version or `v0.3.6-rc.1` does not require uninstalling first. Run the stable installer directly to preserve your existing configuration and data. The gateway stays stopped after installation; reopen `/Applications/OpenSurge.app` to start it manually (and reload any open browser console tabs).
- If you previously turned off `local_system_dns.enabled`, applied a modified YAML copy, or enabled troubleshooting drafts to work around [#137][i137], those settings are preserved during upgrade—re-enable the switch in Network Settings and review your selected source and Custom DNS draft. If you already switched to manual IPv4 in same-LAN DHCP takeover without manual DNS servers, restore automatic DHCP once before retrying takeover or configure explicit upstreams in Custom DNS.
- Because HTTP provider cache filenames are now isolated per source identity, opening Policies or starting the gateway for the first time after upgrading may require network access to fetch subscription nodes once.
- [Full changes from v0.3.5 to v0.3.6][changes]

### Download the installer

Scroll to **Assets** at the bottom of this release page, expand the list, and download the **`.pkg` installer** for your Mac.

| Mac | Installer in Assets | Minimum system |
| --- | --- | --- |
| Apple Silicon (M1 or newer) | **Apple Silicon installer** (filename ends in `arm64-unsigned.pkg`) | macOS 13+ |
| Intel Mac | **Intel installer** (filename ends in `x86_64-unsigned.pkg`) | macOS 13+ |

Unsure which chip you have? Open **Apple menu → About This Mac** and check Chip or Processor. `Source code (zip)` and `Source code (tar.gz)` contain source files. You can skip them when installing the app.

> The installers are not Developer ID signed or notarized. Use `SHA256SUMS` and GitHub build provenance to verify your download from GitHub.

### Install

1. Download the package matching your Mac.
2. Double-click the package. If macOS blocks it, open **System Settings → Privacy & Security**, choose **Open Anyway**, authenticate, and reopen the package.
3. After installation, open **OpenSurge** from `/Applications`.

The gateway remains stopped after installation. Start it manually in OpenSurge.

<details>
<summary>Verify the download (optional)</summary>

Download `SHA256SUMS`, run `shasum -a 256 PACKAGE_NAME`, and compare the result with the corresponding entry.

You can also verify the package's build provenance with the GitHub CLI.

```sh
gh attestation verify OpenSurge-for-Mac-*-arm64-unsigned.pkg \
  -R YTwsy/OpenSurge-for-Mac
```

For the Intel package, replace `arm64` with `x86_64`.

</details>

### License

OpenSurge for Mac’s own code is licensed under `GPL-3.0-only`. After installation, you can find third-party licenses, notices and corresponding source links in `/Library/Application Support/OpenSurge/share/licenses/`.

- [Upstream source for OpenSurge-patched Mihomo `1.19.35-opensurge.2`][mhsource]
- [dnsmasq 2.93 source][dnsmasq]

[mhsource]: https://github.com/MetaCubeX/mihomo/tree/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0
[dnsmasq]: https://thekelleys.org.uk/dnsmasq/dnsmasq-2.93.tar.gz
[changes]: https://github.com/YTwsy/OpenSurge-for-Mac/compare/v0.3.5...v0.3.6
[i137]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/137
[i138]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/138
[i139]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/139
