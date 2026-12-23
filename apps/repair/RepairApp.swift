import AppKit
import ServiceManagement
import SwiftUI

private func t(_ zh: String, _ en: String) -> String {
    Locale.preferredLanguages.first?.hasPrefix("zh") == true ? zh : en
}

@main
struct RepairApp: App {
    var body: some Scene {
        Window(t("OpenSurge 安装修复", "OpenSurge Installation Repair"), id: "repair") {
            RepairView()
        }.windowResizability(.contentSize)
    }
}

private struct RepairView: View {
    private let failure = Failure(CommandLine.arguments)
    @State private var status = Diagnosis("")
    @State private var outcome = Outcome.none
    @State private var busy = true
    @State private var notice = ""
    @State private var confirm = false
    private var action: Action { outcome == .unsafe ? .retryInstaller : status.action(failure) }

    private var installerMessage: String {
        let service = failure.job == .helper ? t("系统服务", "System service") : t("用户服务", "User service")
        let description: String
        switch failure.step {
        case .bootstrap: description = t("\(service)注册失败", "\(service) registration failed")
        case .readiness: description = t("\(service)启动超时", "\(service) startup timed out")
        case .validation: description = t("\(service)安装文件校验失败", "\(service) validation failed")
        case .disabled: description = t("安装时\(service)已禁用", "\(service) was disabled during installation")
        case .conflict: description = t("\(service)路径冲突", "\(service) path conflict")
        case .gateway: description = t("网关安全检查或清理未完成", "Gateway checks or cleanup failed")
        case .account: description = t("账户权限不足", "Administrator account required")
        case .preflight: description = t("无法确认\(service)状态", "Could not verify the service")
        case .bootout, .shutdown: description = t("原有组件未退出", "Previous components did not stop")
        default: description = t("安装文件未准备完成", "Installation files are incomplete")
        }
        guard let code = failure.code else { return description }
        return description + t("（退出码 \(code)）", " (exit \(code))")
    }

    private var heading: String {
        if busy { return t("正在检查后台服务…", "Checking background services…") }
        switch action {
        case .settings: return t("请允许 OpenSurge 在后台运行", "Allow OpenSurge to run in the background")
        case .administrator: return t("修复系统服务需要管理员授权", "Administrator approval is needed")
        case .repairControl: return t("用户服务尚未恢复", "The user service is still offline")
        case .done: return t("两个后台服务均已就绪", "Both background services are ready")
        case .retryInstaller: return t("安装尚未完成", "Installation is incomplete")
        case .blocked: return status.control == .occupied
            ? t("端口 61767 已被占用", "Port 61767 is already in use")
            : t("后台服务暂时无法自动修复", "Automatic repair could not finish")
        }
    }

    private var guidance: String {
        if busy { return t("正在核对安装文件和服务状态，请稍候。", "Checking installed files and service status. Please wait.") }
        switch action {
        case .settings:
            return t("打开「登录项与扩展」，在后台活动中允许 OpenSurge 相关项目，然后返回重新检测。找不到开关或由组织管理时，请联系管理员。",
                     "Open Login Items & Extensions, allow the OpenSurge background items, then return and check again. If the switch is missing or managed, contact your administrator.")
        case .administrator:
            return t("将恢复 OpenSurge 的系统服务注册并尝试启动服务。macOS 会要求管理员授权。不会启动网关或更改网络设置。",
                     "Restore the system service registration and start the service. macOS will ask for approval. This will not start the gateway or change network settings.")
        case .repairControl:
            return t("请重新检测并尝试修复。如果仍然失败，请复制诊断报告。", "Check again to retry user service repair. Copy the report if the problem continues.")
        case .blocked:
            if status.control == .occupied {
                return t("请退出使用该端口的其他程序后重新检测。修复工具不会结束其他进程。", "Quit the other app using this port and check again. Repair will not stop other processes.")
            }
            if status.helper == .conflict || status.control == .conflict {
                return t("同名服务的安装路径与预期不符。为避免误操作，已停止修复。请复制诊断报告并联系维护者。", "A service with the same name has an unexpected path. Repair stopped to protect it. Copy the report and contact support.")
            }
            return t("请稍候再检测一次。如果仍未恢复，请复制诊断报告并附在 GitHub 问题中。", "Wait a moment and check again. If the problem continues, copy the report and attach the report to a GitHub issue.")
        case .retryInstaller:
            switch failure.step {
            case .account: return t("请登录 Mac 的管理员账户，再重新运行安装包。", "Sign in to an administrator account on this Mac, then run the installer again.")
            case .gateway: return t("请在 OpenSurge「网络设置」检查网关和网络恢复状态。确认可以安全停止网关后再重试安装。请保留恢复资料。", "Review gateway and recovery status in Network Settings. Retry installation when the gateway can safely be stopped. Keep your recovery records.")
            case .shutdown, .bootout: return t("旧服务未能安全退出。请关闭 OpenSurge 后重新运行安装包。", "The previous services could not stop safely. Close OpenSurge and run the installer again.")
            default: return t("请重新运行原安装包以完成安装。若仍然失败，请复制诊断报告。无需删除配置或恢复文件。", "Run the original package again to finish installation. If it fails again, copy the report. Keep your configuration and recovery files.")
            }
        case .done:
            return failure.stage == .desktop
                ? t("请返回 OpenSurge。若页面仍未更新，选择「重新连接后台服务」。", "Return to OpenSurge. If the page has not updated, select Reconnect to service.")
                : t("服务已恢复。上一次安装仍标记为失败，请重新运行原安装包，完成安装并确认结果。", "Services are ready. The installer still recorded a failure. Run the original package again to complete installation.")
        }
    }

    private func row(_ title: String, _ state: ServiceState) -> some View {
        let labels: [ServiceState: String] = [
            .ready: t("运行正常", "Ready"), .disabled: t("已禁用", "Disabled"),
            .conflict: t("服务路径冲突", "Unexpected path"), .missing: t("缺少组件", "Missing files"),
            .stopped: t("已停止", "Stopped"), .unloaded: t("未注册", "Not registered"),
            .unresponsive: t("尚未就绪", "Not ready"), .occupied: t("端口被占用", "Port in use"),
            .unknown: t("无法确认", "Unknown")
        ]
        return HStack {
            Image(systemName: busy ? "circle.dotted" : state == .ready ? "checkmark.circle.fill" : "exclamationmark.circle.fill")
                .foregroundStyle(busy ? Color.secondary : state == .ready ? .green : .orange)
            Text(title)
            Spacer()
            Text(busy ? t("检查中", "Checking") : labels[state] ?? "").foregroundStyle(.secondary)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 14) {
                Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 52, height: 52)
                VStack(alignment: .leading, spacing: 4) {
                    Text("OpenSurge for Mac").foregroundStyle(.secondary)
                    Text(heading).font(.title2.bold())
                }
                Spacer()
                if busy { ProgressView().controlSize(.small) }
            }
            if failure.stage != .desktop {
                Label(installerMessage, systemImage: "info.circle").foregroundStyle(.secondary)
            }
            VStack(spacing: 12) {
                row(t("系统服务", "System service"), status.helper)
                Divider()
                row(t("用户服务", "User service"), status.control)
            }.padding(14).background(.quaternary, in: RoundedRectangle(cornerRadius: 10))
            Text(guidance).fixedSize(horizontal: false, vertical: true).frame(minHeight: 62, alignment: .topLeading)
            if !notice.isEmpty { Text(notice).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
            Divider()
            HStack {
                Button(t("复制诊断报告", "Copy Report")) {
                    let clipboard = NSPasteboard.general
                    clipboard.clearContents()
                    notice = clipboard.setString(status.report(failure, outcome), forType: .string)
                        ? t("已复制诊断报告，可以粘贴到 GitHub 问题中。", "Report copied. Paste it into a GitHub issue.")
                        : t("无法复制，请改用保存按钮。", "Copy failed. Try saving the report.")
                }
                Button(action: export) { Image(systemName: "square.and.arrow.down") }
                    .help(t("保存诊断报告…", "Save Diagnostics…"))
                    .accessibilityLabel(t("保存诊断报告", "Save Diagnostics"))
                Spacer()
                Button(failure.stage == .preinstall || action == .retryInstaller
                       ? t("重新检测", "Check Again") : t("重新检测并修复", "Check & Repair")) { refresh() }
                if action == .settings {
                    Button(t("打开系统设置", "Open Settings")) { SMAppService.openSystemSettingsLoginItems() }
                        .keyboardShortcut(.defaultAction)
                } else if action == .administrator {
                    Button(t("授权修复…", "Authorize Repair…")) { confirm = true }.keyboardShortcut(.defaultAction)
                } else if action == .done {
                    Button(t("完成", "Done")) { NSApp.terminate(nil) }.keyboardShortcut(.defaultAction)
                }
            }.disabled(busy)
            Text(t("报告仅含版本、服务状态和错误码，不含配置、地址或凭据，不会自动上传。", "Reports include versions, service states and exit codes. No configuration, addresses or credentials are included. Nothing is uploaded."))
                .font(.caption).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
        }
        .padding(24).frame(width: 560)
        .alert(t("允许修复系统服务？", "Repair the system service?"), isPresented: $confirm) {
            Button(t("取消", "Cancel"), role: .cancel) {}
            Button(t("继续", "Continue")) { refresh(authorized: true) }
        } message: { Text(guidance) }
        .onAppear {
            NSApp.activate(ignoringOtherApps: true)
            refresh()
        }
    }

    private func refresh(authorized: Bool = false) {
        busy = true
        notice = ""
        let request = failure
        DispatchQueue.global(qos: .userInitiated).async {
            let result = ServiceRepair.recover(request, authorized: authorized)
            DispatchQueue.main.async {
                (status, outcome) = result
                busy = false
                switch outcome {
                case .cancelled: notice = t("你已取消授权。可以稍后再试。", "Authorization cancelled. You can try again later.")
                case .unsafe: notice = t("缺少可信的修复组件。请重新运行官方安装包。", "Trusted repair files are missing. Run the official installer again.")
                case .failed: notice = t("修复未完成，请复制诊断报告并反馈。", "Repair did not finish. Copy the report to share with support.")
                case .repaired: notice = t("后台服务已修复并重新检测。", "Background services have been repaired and checked again.")
                default: break
                }
            }
        }
    }

    private func export() {
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "OpenSurge-Installation.txt"
        guard panel.runModal() == .OK, let url = panel.url else { return }
        do {
            try status.report(failure, outcome).write(to: url, atomically: true, encoding: .utf8)
            notice = t("报告已保存。请自行附到 GitHub 问题中。", "Report saved. You can attach it to a GitHub issue.")
            NSWorkspace.shared.activateFileViewerSelecting([url])
        } catch {
            notice = t("保存失败，请选择其他位置重试。", "Save failed. Choose another location and try again.")
        }
    }
}
