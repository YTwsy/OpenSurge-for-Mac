# 桌面分发与安装契约

本页维护安装身份、文件归属、升级与卸载的边界；构建命令见 [构建与发布](releasing.md)，平台通过范围见 [证据入口](validation/evidence-map.md#桌面与安装)。

从 v0.3.0 起，`make gui-build`、`make gui-test` 和 `make gui-installer` 使用 Wails
宿主，替代 v0.2.4 的 Swift 菜单栏宿主。版本发布不扩大下文记录的验收范围。

## 安装契约

| 项目 | v0.3 行为 |
| --- | --- |
| App 路径 / 身份 | `/Applications/OpenSurge.app` / `com.opensurge.menubar`，保持现有身份 |
| 主程序 | `OpenSurgeDesktop`；PKG 完整替换 bundle，移除旧 `OpenSurgeMenuBar` |
| 开发预览 | 独立的 `OpenSurge Desktop Preview.app` / `com.opensurge.desktop.preview` |
| 界面 | Wails + 系统 WebView，复用 React/TS；主窗口、菜单栏共享原有 Go API |
| 后台 | 用户 Control Service 与系统 root Helper 保持独立 |
| 首次窗口 | 请求 1440 × 900 points，适配屏幕，允许用户调整并记忆 |
| 启动 | 仅正式安装位置的 App 唤醒已有用户服务；不启动网关、不强制重启服务 |
| 登录项 | 使用原身份的 `SMAppService.mainAppService`；安装器不自动注册或注销 |
| 卸载 | 原有 root-owned 固定脚本，保留数据 / 彻底删除两种模式 |

Wails 接到 Installer 的 TERM 时只退出宿主，不显示交互退出确认，也不替 Installer 执行
网关清理。用户主动退出仍保留原生确认和最新状态门禁。postinstall 保留配置、来源、
凭据、策略与 runtime，安装后台服务并移除历史 `OpenSurge Menu Bar.app` 路径。

同一 bundle ID 不等于登录项迁移已经验证。签名身份、macOS 审批和系统登录项状态必须以
真实安装后的 `SMAppService` 返回值与重登录结果为准；不能凭 fixture 声称原登录项已继承。

## 文件归属与升级顺序

PKG 固定以 `/` 为 install location，`packaging/gui-components.plist` 将 App 标为不可 relocatable，避免 Installer 把它放回构建工作区的 `payload/Applications`。应用、CLI、用户 Control Service、root Helper 与 Web 静态资源随包分发。

安装包中的 mihomo 必须与本次源码、补丁和构建参数一致，并通过隔离核心检查。
匹配来源记录且二进制摘要正确的构建缓存可以复用；缺失记录、输入不匹配或二进制
损坏时必须重建，不能仅凭版本号或文件存在复用旧核心。详见 [构建与发布](releasing.md)。

applied config、mihomo/dnsmasq、runtime 与 broker 位于 root-owned 的 `/Library/Application Support/OpenSurge`，Helper 位于 `/Library/PrivilegedHelperTools`。Control Service 经 admin 组只读访问 applied 状态，系统写入使用 Helper 的固定动作。

安装包中的 `omg` 默认读取 `/Library/Application Support/OpenSurge/config.yaml`，可从任意目录运行。
源码开发构建默认读取 `examples/config.example.yaml`。两种构建都可用 `--config` 显式选择配置。

从 v0.3.5 起，preinstall 不读取、改写或删除用户 DHCP 恢复文件。存在已安装配置时，即使旧 CLI 已被卸载，也使用**新包脚本目录携带的** `omg-recovery upgrade-check` 在停止 GUI 前预检；缺少配置且有网关、准备态引擎或系统 DNS 的恢复记录时拒绝当作首次安装。预检在生命周期锁内识别开机归属和进程身份。仍在提供 DHCP 时要求用户先停止网关。跨开机状态沿用原有的中断清理规则。

先停止精确安装路径中的 Swift / Wails 宿主，再循环 bootout 用户 Control Service 并重扫可信 PID；等待中迟到的 bootstrap 也要清理。开发副本和 Preview 不属于升级进程处理范围。随后在 `omg-recovery upgrade-stop` 的同一次生命周期锁内复检并清理，按 ownership marker 释放睡眠接管，最后 bootout Helper。无法停止宿主、身份不明或清理失败时在覆盖 payload 前终止。用户在新版网络页继续恢复，安装器不修改 Mac 的 IPv4 获取方式或声称路由器 DHCP 已恢复。

postinstall 只在首次安装 seed managed 配置，不携带工作区 profile/device-policy 路径；安装版随后按设备策略契约初始化自己的空策略文件。升级保留 config、来源、凭据、设备策略和 runtime；落盘后移除旧 `/Applications/OpenSurge Menu Bar.app`。

### 后台服务注册

安装前后共用 `packaging/pkg-scripts/installer-services.sh`。在停止旧服务前，分别检查
`system/com.opensurge.helper` 和控制台用户的 `gui/<uid>/com.opensurge.control`。
明确禁用或同名任务的 plist、程序路径不符时停止，保留用户和管理策略。查询禁用列表失败时
记录警告，继续核实目标服务。只有查询明确返回服务不存在时，才按未注册处理。
bootout 后每 250 ms 检查一次，最多 20 次，超时拒绝继续。

postinstall 以安装包模板重新安装 plist，校验格式、标签、程序路径和可执行文件。
bootstrap 失败时复查禁用状态和并发注册。只有退出码 5 且服务仍未注册时才间隔 1 秒、
2 秒再试，最多三次。无论是否并发注册，都要核对任务身份和对应 PID 的监听端点。
每个服务最多检查 40 次，间隔 0.5 秒。Helper 使用 `/var/run/opensurge/helper.sock`，
Control Service 使用 `127.0.0.1:61767`。这能确认进程已打开目标端点，不能证明网关或代理可用。
失败日志标明服务、阶段和可用的退出码，禁止输出完整 launchd 环境或自动启用被禁用的任务。

### 安装诊断与修复

v0.3.5 的独立 SwiftUI 工具位于 `apps/repair/`。生产 App 内嵌在 `Contents/Helpers`，
PKG 脚本还携带同一签名副本的归档。在有控制台用户的会话中，安装脚本失败时尝试通过
`launchctl asuser` 和降权到该用户的 `sudo` 解包至用户私有临时目录并打开窗口。
传入的只有阶段、步骤、目标服务和退出码。不能弹窗时仍保留原退出码和安装日志。
安装器已报告失败时需要重跑原包，不能凭服务就绪宣称安装成功。

仅默认目录的正式安装宿主显示原生菜单入口。启动唤醒失败或延迟复检后仍不可达时主动打开。
WebView 没有启动程序或授权接口。预检、打开窗口和重新检测均不得擅自启用服务。
即使 preinstall 失败且没有安装文件，修复窗口也能在用户确认后解除禁用。确认范围绑定到
复查时仍被禁用的同一组服务。账户和网关检查失败、状态不明或注册路径冲突时不启用。
先经 macOS 授权执行固定的 `/bin/launchctl enable system/com.opensurge.helper`，
再以当前用户身份启用 `gui/<uid>/com.opensurge.control`，仅操作确认范围内的服务。
每次执行后复查两项状态。取消、失败、状态变化或不能验证时停止，不回滚已生效的授权。
禁止提权运行临时目录中的脚本。系统设置保留为辅助入口，用户可重新选择原来的本地 PKG，
由 macOS 打开。安装前不注册服务，不从命令行参数接受安装包路径。

安装后可以从安装模板恢复用户 Control Service，系统 Helper 仅经用户另行确认、校验固定
root 脚本和父目录、macOS 授权后修复。已注册但无 PID 的任务使用 kickstart，不强制替换
运行中进程。修复不执行 bootout、网关启停或网络恢复。复制和保存只序列化版本、枚举和数值，
不收集 launchd 原文、凭据、用户路径、配置、地址或完整日志，不上传。

## 卸载与登录项

卸载脚本安装在固定系统目录，必须 root-owned 且父目录不可由普通用户写入。它只在网关明确 stopped 后删除，不替用户停止网关；recovery 或宿主原有 forwarding 不单独阻断卸载。保留数据与彻底删除是两个固定范围，详情由原生确认展示，脚本成功后等待调用宿主自行退出。

宿主登录项清理、取消/失败恢复和 fresh-state 复核见 [桌面宿主契约](decisions/desktop-host.md)。同一 bundle ID、构建或 fixture 不能证明升级后的真实登录连续性；缺少当前 bundle 记录时提供显式注册，保留系统状态与错误，不重置 background-task 数据库。

## 旧宿主

`apps/menubar/`、旧构建和检查脚本保留供历史版本维护，已退出默认 GUI/发布链路。
显式 `make menubar-build` 输出到 `bin/legacy/OpenSurge.app`，不会覆盖 Wails 产物。
