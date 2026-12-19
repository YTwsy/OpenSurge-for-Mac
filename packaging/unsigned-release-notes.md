[简体中文](#v034-主要变化相对-v033) · [English](#english)

> **v0.3 series codename · Verdilion**

### v0.3.4 主要变化（相对 v0.3.3）

OpenSurge for Mac v0.3.4 升级了内置 Mihomo，改进了代理引擎异常退出后的自动恢复。默认仍使用 mixed 协议栈。如果恢复反复失败，可以从“连通性”页直接前往网络设置，手动切换到 gVisor。

- **Mihomo 升级到 `1.19.35-opensurge.1`。** 纳入上游 [v1.19.34][mh34] 和 [v1.19.35][mh35] 的修复，包括保留 HTTP 代理 CONNECT 响应后紧跟的数据。继续支持下游 IPv6 接入和独立的本机 IPv6 设置。见 [PR #128][p128]。感谢 @Jubeing 在 [#127][i127] 中建议升级并整理上游变更。
- **加强 mixed TUN 数据包校验。** 内置核心在读取 TCP 等协议头之前检查报文长度，并跳过无法安全处理的分片。[PR #124][p124] 引入了基于 [SagerNet 上游修复][sager] 的校验补丁，[PR #128][p128] 升级到 [MetaCubeX/sing-tun v0.4.30][sing] 时保留了该补丁。感谢 @tourusa 在 [#122][i122] 中提供崩溃堆栈并建议尝试 gVisor。我们尚未复现触发这次崩溃的原始流量，无法确认问题已完全解决。
- **Mihomo 自动恢复最多尝试三次。** 网关运行期间，检测到进程退出或连续两次检测到本地控制器拒绝连接时，OpenSurge 会尝试重启 Mihomo。如果故障持续，第二次和第三次尝试前分别至少等待 10 秒和 30 秒。停止网关会取消后续重试。见 [PR #125][p125]。
- **通过 `http://open.surge` 打开局域网管理页。** 请仅在受信任的局域网启用管理功能。看到“快捷访问”后，使用网关 DNS 的设备可通过该网址跳转到当前管理地址，仍需登录。升级后请应用配置或重启网关一次，让 DNS 转发生效。原来的 IP 地址和二维码继续可用。见 [PR #116][p116]。
- **局域网管理会自动复查暂时无法读取的地址。** 如果暂时无法确认网卡地址，OpenSurge 会暂停访问并定期复查。确认原网卡、IPv4 地址和子网前缀仍一致后，管理页会自动恢复，此时需要重新登录。如果确认原绑定已失效，请在 Mac 上重新选择地址并保存。见[修复记录][lanfix]。
- **在设备卡片中确认地址变化。** 旁路由模式下，设备的 IPv4 或 MAC 地址变化时，可在卡片内核对并更新地址，保留名称、规则和出口选择。地址归属不清时会提示核对，避免覆盖其他设备。见 [PR #119][p119]。
- **修复深色模式下的滚动条背景。** 主窗口和设置窗口的滚动条背景现在会跟随主题切换。见 [PR #117][p117]。感谢 @q2587218416 在 [#115][i115] 中报告问题并提供截图。
- **恢复从 Finder 拖入 YAML 的功能。** 可以再次将配置文件拖到“本地 mihomo YAML”区域导入。见 [PR #114][p114]。
- **安装版 `omg` 从任意目录运行时都默认读取网关配置。** 默认路径为 `/Library/Application Support/OpenSurge/config.yaml`，仍可用 `--config` 指定其他文件。见 [PR #123][p123]。

### 何时切换 TUN 协议栈

日常使用建议保留默认的 **mixed**，由 macOS 处理 TCP、gVisor 处理 UDP。若“连通性”页提示自动恢复失败，可先点 **恢复 Mihomo**，按当前配置重试。若问题反复出现，可试用 **gVisor**，让它同时处理 TCP 和 UDP。OpenSurge 不会自动切换协议栈。

1. 点击 **查看 TUN 协议栈设置**，或前往 **网络设置 → 高级 Mihomo / DNS 设置 → TUN 协议栈**。打开设置不会改变网关状态。
2. 停止网关。**现有连接会中断。** 使用局域网 DHCP 接管时，还需先按提示完成网络恢复。
3. 保持 **mihomo TUN** 开启，选择协议栈并点击 **保存网络配置**。手动启动网关后，在同一位置核对 **已保存** 和 **当前运行**。

### 升级说明

- 已有的 `system` 设置会保留。改为其他协议栈并保存后，界面仅提供 `mixed` 和 `gVisor`。下游 IPv6 仍为实验性功能，使用独立的数据路径。
- 内置 Tailscale 组件随 Mihomo 的依赖版本更新，本版仍为 `1.102.3`。感谢 @saup007 在 [#126][i126] 中提出升级到 `1.106.4` 的建议。我们会继续跟踪上游进展。
- 协议栈验证与手动切换见 [PR #129][p129] 和 [PR #130][p130]。
- [完整变更 v0.3.3...v0.3.4][changes]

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

- [OpenSurge-patched Mihomo `1.19.35-opensurge.1` 的上游基线源码][mhsource]
- [dnsmasq 2.93 源码][dnsmasq]

---

## English

### v0.3.4 highlights since v0.3.3

OpenSurge for Mac v0.3.4 updates the bundled Mihomo core and improves automatic recovery when the proxy engine exits unexpectedly. The default TUN stack remains mixed. If recovery keeps failing, you can jump from Connectivity to Network settings and switch to gVisor manually.

- **OpenSurge now bundles Mihomo `1.19.35-opensurge.1`.** Upstream fixes from [v1.19.34][mh34] and [v1.19.35][mh35] include preserving data that arrives immediately after an HTTP proxy’s CONNECT response. OpenSurge retains downstream IPv6 support and independent IPv6 settings for the Mac. See [PR #128][p128]. Thanks to @Jubeing for suggesting the upgrade and summarizing the upstream changes in [#127][i127].
- **The mixed TUN stack checks incoming packets more carefully.** The core checks packet lengths before processing transport headers and skips fragments it cannot handle safely. [PR #124][p124] introduced packet validation based on [SagerNet’s fix][sager]. [PR #128][p128] retained it when upgrading to [MetaCubeX/sing-tun v0.4.30][sing]. Thanks to @tourusa for sharing the crash trace and suggesting gVisor in [#122][i122]. We have yet to reproduce the original traffic that triggered the crash, so we cannot confirm a complete fix.
- **Automatic recovery can restart Mihomo up to three times per incident.** OpenSurge starts recovery when the process exits or the local controller refuses two consecutive checks. If the problem persists, it waits at least 10 seconds before the second attempt and 30 seconds before the third. Stopping the gateway cancels pending retries. See [PR #125][p125].
- **Open LAN management at `http://open.surge`.** Enable LAN management on a trusted network. Once **Quick access** appears, devices using the gateway’s DNS can follow the shortcut to the current management address. Sign-in is still required. Apply the configuration or restart the gateway once after upgrading to enable DNS forwarding. The IP address and QR code remain available. See [PR #116][p116].
- **LAN management recovers after temporary address checks fail.** If OpenSurge cannot verify the network address, it pauses access and checks again periodically. When it confirms the original interface, IPv4 address and subnet prefix, access resumes and you can sign in again. If the original binding is gone, select the address on your Mac and save it again. See the [fix][lanfix].
- **Confirm address changes on device cards.** In Selective Gateway mode, you can review and update a device’s IPv4 or MAC address while keeping its name, rules and egress choices. Conflicting addresses require verification before you can update the device. See [PR #119][p119].
- **Scrollbar backgrounds now follow the selected theme.** The main and Settings windows now use dark scrollbar backgrounds in dark mode. See [PR #117][p117]. Thanks to @q2587218416 for reporting the mismatch and sharing a screenshot in [#115][i115].
- **Drag and drop YAML files in the desktop app again.** Drag a file from Finder onto **Local mihomo YAML** to import it. See [PR #114][p114].
- **The installed `omg` CLI finds the gateway configuration from any directory.** It defaults to `/Library/Application Support/OpenSurge/config.yaml`. You can still specify a different file with `--config`. See [PR #123][p123].

### When to switch the TUN stack

Keep the default **mixed** stack for everyday use. macOS handles TCP and gVisor handles UDP. If **Connectivity** reports that automatic recovery failed, try **Recover Mihomo** with the current settings first. If the issue persists, you can try **gVisor** for both TCP and UDP. OpenSurge never switches stacks automatically.

1. Select **View TUN stack settings** or go to **Network → Advanced Mihomo / DNS settings → TUN stack**. Opening the settings leaves the gateway state unchanged.
2. Stop the gateway. **This interrupts existing connections.** For Same-LAN DHCP Takeover, also complete network recovery as prompted.
3. Keep **mihomo TUN** enabled, choose a stack and select **Save network configuration**. Start the gateway manually, then compare **Saved** and **Active** in the same settings.

### Upgrade notes

- OpenSurge preserves an existing `system` setting. Once you save a different stack, the menu offers only `mixed` and `gVisor`. Downstream IPv6 remains experimental and uses a separate packet path.
- The embedded Tailscale component follows the version pinned by Mihomo and remains at `1.102.3` in this release. Thanks to @saup007 for requesting `1.106.4` in [#126][i126]. We’ll continue tracking the upstream update.
- See [PR #129][p129] and [PR #130][p130] for stack verification and manual switching.
- [Full changelog for v0.3.3...v0.3.4][changes]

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

- [Upstream source for OpenSurge-patched Mihomo `1.19.35-opensurge.1`][mhsource]
- [dnsmasq 2.93 source][dnsmasq]

[mh34]: https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.34
[mh35]: https://github.com/MetaCubeX/mihomo/releases/tag/v1.19.35
[mhsource]: https://github.com/MetaCubeX/mihomo/tree/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0
[sing]: https://github.com/MetaCubeX/sing-tun/tree/v0.4.30
[sager]: https://github.com/SagerNet/sing-tun/commit/0bdadeb4c934e423ed5ca5b4b7bbd0e1bdb1049f
[dnsmasq]: https://thekelleys.org.uk/dnsmasq/dnsmasq-2.93.tar.gz
[changes]: https://github.com/YTwsy/OpenSurge-for-Mac/compare/v0.3.3...v0.3.4
[lanfix]: https://github.com/YTwsy/OpenSurge-for-Mac/commit/60da9980478d7f3153b2859759158b608b39774f
[i115]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/115
[i122]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/122
[i126]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/126
[i127]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/127
[p114]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/114
[p116]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/116
[p117]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/117
[p119]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/119
[p123]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/123
[p124]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/124
[p125]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/125
[p128]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/128
[p129]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/129
[p130]: https://github.com/YTwsy/OpenSurge-for-Mac/pull/130
