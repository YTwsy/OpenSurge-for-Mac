[简体中文](#v035-rc3-授权启用后台服务) · [English](#english)

> **v0.3 series codename · Verdilion**

### v0.3.5-rc.3 授权启用后台服务

RC.2 的诊断报告显示，两个 OpenSurge 后台服务可能在安装前就已被禁用，而「登录项与扩展」里没有可用的开关。RC.3 将授权启用加入安装包自带的修复窗口，即使 App 和服务文件都还没装好，也能处理这种情况。详见 [#134][i134]。

1. 如果安装因后台服务被禁用而中断，在修复窗口选择 **授权启用并修复…**，核对要启用的服务。启用系统服务需要 macOS 管理员授权。仅启用当前账户的用户服务时，无需管理员密码。
2. 修复工具会逐项复查。看到 **已解除禁用，请继续安装** 后，关闭原来的失败窗口，选择 **重新打开安装包…**，再次打开下载的 RC.3 安装包。
3. 如果仍有服务被禁用或状态无法确认，选择 **复制诊断报告** 并贴到 GitHub。报告包含版本、服务状态和错误码。配置、网络地址和凭据均不在报告中。

从旧版升级请手动下载对应的 RC.3 安装包。修复过程无需终端、卸载应用或删除配置。RC.2 的注册重试和用户服务自动修复继续可用。

[查看 RC.2 到 RC.3 的变更][rcchanges]

### 延续 RC.1 的 DHCP 恢复改进

感谢在 [#122][i122] 和 [#134][i134] 中提供的反馈。

- **未完成 DHCP 恢复也可以升级。** 安装器会检查旧网关，保留恢复记录和离线恢复卡。保留数据卸载后，可直接运行新版安装包，旧版命令行工具缺失也能检查并清理运行状态。
- **重复停止不会重置恢复进度。** 新版启动时，若确认旧网关已停止且运行记录已清理，会从等待恢复路由器 DHCP 的步骤继续。
- **静态 IPv4 设置中断后保留原始资料。** 在 Mac 上打开「网络设置」，核对原网络后可重试。遇到资料损坏、快照缺失等情况，先手动检查路由器 DHCP、Mac IPv4 和 DNS。确认网络可用后，可以归档原始资料并结束流程。归档不会修改网络。

### 升级前

如果 OpenSurge 仍在提供 DHCP，请先安排好其他设备的网络接入，再到「网络设置」停止网关。若无法安全确认运行状态或清理失败，安装会暂停。请保留配置和恢复资料，查看安装日志中的 OpenSurge 错误。安装成功后网关保持停止，按需继续恢复。

[完整变更 v0.3.4...v0.3.5-rc.3][changes]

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

### v0.3.5-rc.3 Enable background services during installation

RC.2 diagnostics showed that both OpenSurge background services can be disabled before installation, with no usable switch in Login Items & Extensions. RC.3 adds an enable action to the repair window bundled with the installer. It works before the app or service files are installed. See [#134][i134].

1. If installation stops because a service is disabled, choose **Enable & Repair…** and review the listed services. The system service requires macOS administrator approval. Enabling only the service for your account requires no administrator password.
2. The repair tool checks the result for each service. When it shows **Services enabled. Resume installation.**, close the failed installer window, choose **Reopen Package…**, and select the RC.3 package you downloaded.
3. If a service stays disabled or its status cannot be verified, choose **Copy Report** and paste it into the GitHub issue. The report includes versions, service states and exit codes. It excludes configuration, network addresses and credentials.

To upgrade from an earlier version, download the RC.3 package for your Mac. You can complete the repair without Terminal while keeping your app and configuration. RC.2 registration retries and automatic user service recovery remain available.

[Changes from RC.2 to RC.3][rcchanges]

### DHCP recovery improvements carried over from RC.1

Thanks for the reports in [#122][i122] and [#134][i134].

- **Upgrade with DHCP recovery still pending.** The installer checks the old gateway and preserves recovery data and the offline card. Reinstalling after removing the app while keeping data works even when the old CLI is missing.
- **Repeated stops preserve recovery progress.** If the new service confirms that a previous takeover stopped and its runtime was cleared, recovery resumes at the router DHCP step.
- **Keep the original snapshot after interrupted static IPv4 setup.** Open Network Settings on the Mac and check the original network before retrying. If records are damaged or missing a snapshot, manually check router DHCP, Mac IPv4 and DNS. Once the network works, you can archive the records and end the workflow without changing network settings.

### Before upgrading

If OpenSurge still serves DHCP, arrange connectivity for other devices before stopping the gateway in Network Settings. Installation pauses if the runtime cannot be safely identified or cleanup fails. Keep your configuration and recovery records, and check the installation log for OpenSurge errors. The gateway stays stopped after installation.

[Full changes from v0.3.4 to v0.3.5-rc.3][changes]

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
[changes]: https://github.com/YTwsy/OpenSurge-for-Mac/compare/v0.3.4...v0.3.5-rc.3
[rcchanges]: https://github.com/YTwsy/OpenSurge-for-Mac/compare/v0.3.5-rc.2...v0.3.5-rc.3
[i122]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/122
[i134]: https://github.com/YTwsy/OpenSurge-for-Mac/issues/134
