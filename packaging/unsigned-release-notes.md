[简体中文](#v035-主要变化相对-v034) · [English](#english)

> **v0.3 series codename · Verdilion**

### v0.3.5 主要变化（相对 v0.3.4）

OpenSurge for Mac v0.3.5 改进了升级与安装失败时的恢复和诊断体验，解决未完成 DHCP 恢复记录或后台服务被禁用导致的安装阻断。感谢 @tourusa 在 [#122][i122] 和 [#134][i134] 中反馈恢复阻断并验证升级流程，也感谢 @houyuting0222 在 [#134][i134] 中提供排查日志、诊断报告并验证安装修复。

- **新增安装诊断与修复窗口。** 安装失败时会尝试打开，已安装新版后也可从 **OpenSurge → 安装诊断与修复…** 进入；可自动恢复用户服务、按提示授权修复系统服务，并支持一键复制或保存脱敏诊断报告（不含配置、地址或凭据）。
- **支持安装前授权启用被禁用的后台服务。** 即使尚未装好 App 或「登录项与扩展」无可用开关，也可在修复窗口选择 **授权启用并修复…**，解除禁用后点 **重新打开安装包…** 继续安装，无需终端或删除配置。
- **加固后台服务注册检查。** 安装器会核对服务状态与进程身份，等待旧服务退出，对 `Bootstrap failed: 5` 最多重试三次，并确认两个服务监听就绪。
- **支持未完成 DHCP 恢复时升级与重装。** 升级和保留数据重装会保留恢复记录与离线恢复卡；重复停止不会重置恢复进度，静态 IPv4 中断或资料损坏时也可在「网络设置」核对后重试或归档（归档不修改网络）。

### 升级前

- 如果 OpenSurge 仍在提供 DHCP，请先安排好其他设备的网络接入，再到「网络设置」停止网关。若无法安全确认运行状态或清理失败，安装会暂停。请保留配置和恢复资料，查看安装日志中的 OpenSurge 错误。
- 从旧版或 `v0.3.5-rc.*` 升级无需先卸载，直接运行新版安装包即可保留现有配置与数据。安装成功后网关保持停止，按需继续恢复或手动启动。
- [完整变更 v0.3.4...v0.3.5][changes]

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

### v0.3.5 highlights since v0.3.4

OpenSurge for Mac v0.3.5 improves installation and upgrade recovery, fixing blocks caused by pending DHCP recovery records or disabled background services. Thanks to @tourusa for reporting the recovery upgrade block and verifying the fix in [#122][i122] and [#134][i134], and to @houyuting0222 for sharing detailed logs and diagnostic reports and verifying installation repair in [#134][i134].

- **Standalone Installation Repair window.** Tries to open when installation fails, and is also available from **OpenSurge → Installation Repair…** in the updated app. It restores the user service automatically when possible, guides administrator approval for the system service, and lets you copy or save a redacted diagnostic report (excluding configuration, addresses and credentials).
- **Authorize enabling disabled background services before installation.** Even before the app is installed or when Login Items & Extensions has no usable switch, choose **Enable & Repair…** in the repair window, then **Reopen Package…** to resume installation without Terminal or removing configuration.
- **Hardened background service registration.** The installer checks service policy and job identity, waits for previous jobs to exit, retries `Bootstrap failed: 5` up to three times, and verifies that both services are listening.
- **Upgrade or reinstall with DHCP recovery pending.** Upgrades and keep-data reinstalls preserve recovery records and the offline card. Repeated stops keep recovery progress, and interrupted static IPv4 setup or damaged records can be reviewed, retried or archived in Network Settings without modifying the network.

### Before upgrading

- If OpenSurge still serves DHCP, arrange connectivity for other devices before stopping the gateway in Network Settings. Installation pauses if the runtime cannot be safely identified or cleanup fails. Keep your configuration and recovery records, and check the installation log for OpenSurge errors.
- Upgrading from an earlier version or `v0.3.5-rc.*` does not require uninstalling first. Run the stable package directly to keep your existing configuration and data. The gateway stays stopped after installation.
- [Full changes from v0.3.4 to v0.3.5][changes]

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

[mhsource]: https://github.com/MetaCubeX/mihomo/tree/af0c8cd6fe314e01cad8bb6bfbe3df717262a1a0
[dnsmasq]: https://thekelleys.org.uk/dnsmasq/dnsmasq-2.93.tar.gz
[changes]: https://github.com/YTwsy/OpenSurge-for-Mac/compare/v0.3.4...v0.3.5
[i122]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/122
[i134]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/134
