# Native desktop acceptance

This page owns repeatable native fixture procedures, not a record of a completed run. Host behavior lives in [the desktop contract](../decisions/desktop-host.md); installed checks are listed under [installation acceptance](#安装验收). Known results and gaps live in [the evidence map](evidence-map.md#桌面与安装).

Build with `make web-build desktop-test desktop-build`. The preview bundle is
`bin/OpenSurge Desktop Preview.app`; it has a separate identity from the installed
production app. The shared frontend defaults to the stable release, `v0.3.0`;
release builds override `OPENSURGE_RELEASE_TAG`. The shared series catalog
`packaging/release-codenames.json` supplies Verdilion for v0.3 builds.

After `make web-build`, run `python3 tests/desktop/test_source_import.py`
in a logged-in macOS session. It builds a temporary copy of the Wails host
with an automated WKOpenPanel delegate, and starts a real Control Service
with a fresh store and disconnected Helper. It checks 19,986-byte, 8 MiB and
10 MiB YAML drafts against the original bytes, filenames and validation state
after both file input and DOM drop. This covers WebKit file handles and the
native relay. Use step 2 below for physical Finder gestures and panel interaction.

Use the isolated fixture for actions, restart and failure tests:

```sh
python3 scripts/desktop-smoke-service.py /private/tmp/opensurge-desktop-smoke --web-root internal/webui/dist
# In another terminal:
"bin/OpenSurge Desktop Preview.app/Contents/MacOS/OpenSurgeDesktop" \
  --control-dir /private/tmp/opensurge-desktop-smoke
```

The fixture has no Helper, gateway processes, launchd actions or real network
configuration. It serves illustrative API responses and records request counts,
mutation bodies and event-stream activity in `observations.json`. It is a UI
transport fixture, not a substitute for Control API or network validation.

1. Confirm the main window loads from `wails://localhost` and shows fixture LAN IP
   `192.0.2.10`. Toggle sleep prevention and verify one PUT per explicit click,
   including the correct JSON body. This changes only the fixture's in-memory state.
2. Import a newly created, non-sensitive YAML using the system file picker. Then
   drag a second YAML from Finder onto the **Local mihomo YAML** drop zone and
   release after **Drop to import** appears. For each import, confirm that a
   draft appears and the fixture records one upload with the expected filename
   and byte count.
3. Type an unsaved source name or network field. Set `offline: true` in the fixture's
   `scenario.json`; verify a reconnect message appears without losing the page or
   draft. Set `offline: false` and increment `generation` to reject the old cookie;
   confirm automatic reauthentication and the same input element/value.
4. Restart the fixture using the same directory. It chooses a new loopback port;
   verify discovery follows the new endpoint without reloading the WebView.
5. Confirm SSE opens and reconnects, closes when the window host exits, and carries
   state changes before the stream ends. Unit tests additionally assert cancellation
   and prohibit automatic mutation replay after authentication failure.
6. Use `⌘1`–`⌘8` for pages and `⌘R` to refresh state without reloading a draft.
   `⌘W` hides the main window; opening the App again must reveal the same window
   and draft. Hidden/minimised/occluded windows suspend recurring requests and SSE.
7. Follow an HTTP(S) link to the system browser. Gateway confirmation uses a native
   sheet; cancel must leave the operation unsubmitted. File/custom-scheme navigation
   and unsolicited external redirects must not replace the bundled application.
8. Set the fixture's `recovery` to `true` and `mode` to `same_wifi_dhcp`. View its
   recovery card as plain text, close the modal, and download it with the native save
   panel. Cancel is not success. Compare the saved text and permissions with the
   fixture response. Check both languages, keyboard copy/paste, and window sizing.
   On first launch the window requests 1440 × 900 points (fitted to the available
   screen). Verify the transparent title area in both themes, the native traffic
   lights, top-strip dragging, resize, and quit/reopen restoring the chosen frame.
   Use only an isolated test bundle's saved frame when exercising first launch;
   do not remove a user's existing preview/window preference.

Run `make test web-test desktop-test` before opening a PR. Build both native
architectures with `OPENSURGE_DESKTOP_ARCH=arm64 make desktop-build` and
`OPENSURGE_DESKTOP_ARCH=x86_64 make desktop-build`. Restore the host architecture
before launching; a successful cross-build does not establish Intel UI behavior.

## Main window appearance and lifecycle

In both themes, open a connection filter and the Settings language picker. Confirm themed
options and checkmarks, a thin green-grey scrollbar, and readable green text selection
in a search field. Exercise Arrow keys, Home/End, typeahead, Enter and Escape; Escape
must retain the previous selection, and clicking outside must close the menu.
With macOS set to always show scroll bars, scroll the main window and the Settings
window. The scrollbar track should match the page background when switching
between Light, Dark and System, including on a fresh launch with Dark saved.
Switch languages, allow background refreshes, and reopen the main window to confirm
the saved language and native menus agree. A failed save must restore the prior choice.

Close both main and Settings windows and confirm the Dock entry disappears while the tray remains.
Reopen from the tray and a second launch; both restore Dock presence and the current
page. Cmd-H also hides Dock presence. Covering the main window with another app must
not hide the Dock entry; minimisation retains the usual Dock restore path.

With `--smoke-actions`, repeat close/reopen from the App icon after never opening
Settings and after explicitly opening and closing Settings. Only the main window
must appear; Settings stays hidden and the menu-bar popup must not flash. Native
window-visibility logs must show no Settings or menu-bar `visible=1` transition
during reopen. Also repeat with Settings left open: it stays open, while the main
window becomes key and retains its page. Check minimised-main restore, Cmd-H/unhide,
and directly launching the executable a second time with the same `--control-dir`.
Explicit Settings and tray shortcuts must still open their respective windows.

Launch with `--smoke-actions --smoke-startup-delay 3s` in the isolated fixture to
inspect cold loading. Before React appears, the native window shows a light mint
gradient and the OpenSurge icon, with no black frame. The normal host has no artificial
delay. Logs distinguish native-placeholder installation from the first React frame.

## Unified Settings

Use **OpenSurge → Settings…**, `⌘,`, and the desktop sidebar entry. Each must present
the same small window without replacing the main page or losing a draft. Repeating
the shortcut must not create another window. Minimise, maximise and fullscreen are
disabled. Close the main window while Settings remains open: Dock must remain; close
Settings too: Dock disappears, and the menu-bar popup can still reopen the main UI.

Choose English and Simplified Chinese; allow refreshes, switch to the main window
and reopen the tray to confirm the shared language and native menus agree. Set the
fixture offline before a save to verify a visible failure and unchanged saved choice.
Choose Light, Dark and System; all windows must follow, and switching back to System
must release the native override so subsequent macOS changes apply. Use the fixture's
`login_approval`, `login_failure` and `update_failure` scenarios to verify authoritative
login state and honest update failures. Check exactly one fixture mutation per click;
none of these tests may register a real login item or operate installed services.

Start a fresh fixture with `login_initial: "not_found"` to model a missing login
record after an update. Settings and the tray must show the registration hint and
an enabled, unchecked switch. Polling must not write anything. Enabling registers
exactly once and uses the fixture's actual enabled/approval result; `login_failure`
must leave the switch unchecked, show the error and allow another explicit attempt.
Preview bundles without smoke actions keep real login management unavailable.

For the actual macOS ServiceManagement bridge, run separately as the logged-in user:

```sh
python3 tests/desktop/test_login_item.py
```

This creates a uniquely identified, temporary test App, registers it, replaces its
ad-hoc-signed executable, verifies explicit recovery and disabled state, then
unregisters both test signatures and removes the test bundle. Cleanup failure keeps
the test files and fails the gate. It does not touch `/Applications/OpenSurge.app`,
its login item, background services or the gateway. It proves registration recovery
on the current host, not PKG upgrade continuity or launch after a real login.

## Menu-bar popup

Open the native tray popup (or use `⌘⇧M`). Verify its compact layout without the
main sidebar, focus-loss/Escape dismissal, and panel/network navigation reopening
the existing main window. Change language and theme in Settings and verify
the popup follows. Copy the fixture diagnostic summary and check native clipboard
paste. Toggle sleep prevention once from each window: each click records exactly
one PUT and the other window must show the acknowledged result.

Set `recovery: true` and `recovery_stage: gateway_stopped_waiting_router_dhcp` in
the fixture scenario to exercise recovery priority. Use `offline: true` to verify
unreachable status clears stale values and disables the sleep control; restore it
and increment `generation` to test reauthentication. With both windows hidden,
the native 15-second menu-bar status monitor keeps polling; a running/degraded
gateway also keeps its native two-second traffic observation loop. The main-window
reads and SSE remain stopped. This fixture never wakes or stops an installed service.

The overview additionally needs a running fixture with `traffic` and `routing`
objects in `scenario.json` (merged into their existing API responses). Use RFC 3339
sample timestamps supplied by the fixture, three downstream devices including one
inactive inventory row, and a separate `gateway_local`. Verify Mac-first rows, active
counts and rates after two samples. Routing and device rows must expand in place;
only their explicit desktop links navigate, retaining the selected connection owner.

Start with `gateway: stopped`: rates and chart occupy no space, the compact prompt
is visible, and **Open controls** only opens Network Settings. Change to `running`:
show a compact sampling prompt until two valid samples, then expand rates/chart and
the native window together, keeping its top anchored. Zero rates are valid data and
must not collapse the chart. Stop again to verify animated shrinking. Unknown/offline
status must not claim that the gateway is stopped. Reduced Motion skips the animation.
The active-device heading's **View all** opens the main Dashboard and scrolls/focuses
its **Active devices** section, including when Dashboard is already open. It does
not open Connections; each device's explicit connection link still does.
In Diagnostics, set `logs` in `scenario.json` to a process-name-to-lines object with
a long unbroken log line and confirm only its Recent logs region
scrolls horizontally, with no page-wide horizontal scrollbar; check keyboard access
to the log region as well as trackpad scrolling.
Set `traffic_unavailable: true` to confirm old rates disappear; hide both windows for
more than twenty seconds, confirm native traffic reads continue while main UI/SSE
reads stop, then reopen only the popup. Its retained curve/rates should display
immediately, without waiting for a second renderer sample. A slow local-routing
response must not delay traffic. Stopping the gateway must stop native traffic reads.
Compare native light/dark backgrounds over another window, keyboard focus, and
reduced transparency/contrast. The menu icon must use the original image at 18 points:
stopped at 55% opacity, unreachable at 35%, connecting at 75%, and running at 100%,
without adjacent text badges. Check degraded/recovery warning symbols and returning
to the brand image afterward. Smoke logs report the actual native size and opacity.
Opening the popup must not put a blue ring on More actions. Press Tab to reach More
and confirm a visible keyboard focus ring, Enter/Space to open, and Escape to dismiss
the popup. Repeat after hiding/reopening and after a pointer click.

From More actions, choose **Open in browser**. With `--web-root` above, the system
browser must reach the shared Dashboard using the fixture's HttpOnly session; the
desktop must stay on its existing page. Repeat after changing fixture `generation`
or restarting its port, and verify an offline failure remains retryable without
opening a stale link. Inspect only synthetic fixture requests; no real credentials
or bootstrap grants should appear in UI errors or request logs.
Expand and collapse Network status repeatedly, including by keyboard: the disclosure
and native window must animate together, keep the top edge anchored and show no right
scrollbar. Values align at the start of the second column as in the Swift Grid.
Check that the footer remains visible; on a short display, content may scroll without
a visible scrollbar. With `--smoke-actions`, the host logs measured native window
heights and the actual template image size for this acceptance check.
These native checks require a build with `private_mac_apis`, as provided by the App
builder; a browser screenshot alone does not verify the AppKit material.

With the gateway stopped and Network status collapsed, open More actions. The
menu must extend beyond the overview in its own native window, showing all options
including **Quit Desktop App Only…** without scrolling when the display has room.
The overview's frame must remain unchanged on opening/closing the menu. Repeat with
a running overview, both languages, and login/update feedback appearing while open.
Check trigger toggling, Escape returning focus to the trigger, and an overview click
closing only the menu. Clicking another app must dismiss both; reopening the tray
must leave the menu closed. On a display too short for all options, only the utilities
may scroll; both exit buttons must remain visible without scrolling. Smoke logs
distinguish `overview` and `more` geometry and report the parent frame on menu open.

## Service lifecycle

For lifecycle acceptance, add `--smoke-actions` to the preview invocation above.
This flag requires a custom discovery directory. The fixture records lifecycle
commands as mutation bodies and never executes launchctl. Without this flag, custom
discovery directories disable service management.

Verify reconnect records only `print`/`bootstrap` as needed and `kickstart` without
`-k`. UI-only exit must confirm that the gateway continues and issue no stop command.
Full exit must be disabled for running, recovering, unavailable or unknown status.
With a stopped fixture, open its confirmation, change the scenario to running, and
confirm: the App must stay open and record no `bootout`. Reset to stopped, confirm
again, and verify exactly one `bootout gui/<uid>/com.opensurge.control` followed by
App exit. Cancellation must restore the popup. Test Cmd-Q as the UI-only route.
Launch/reopen from behind another application and repeat after hiding/minimising
the main window: the main window must come forward without becoming always-on-top.
Start exit from the tray with the main window closed and another App in front. Its
confirmation must be a visible sheet on the foreground main window; cancellation
restores the hidden main window and popup. No lifecycle command may run on cancel.

## Login items and updates

With `--smoke-actions`, open **More actions**; settings and updates are already expanded.
Verify that Show at login uses the same switch style as the sleep control. Login changes affect
only fixture state. `login_approval: true` makes enablement require approval;
`login_failure: true` rejects a change and must preserve the actual checkbox state.
Without smoke actions, do not register a preview login item just to test the UI.

The fixture defaults to a hypothetical `v0.2.5` release. `release_tag` changes it;
`update_failure: true` fails checks. Verify the stable release link, no-newer-release
state and retryable failure. A failed check must clear the prior download link.
The native App menu's update action opens this same panel. Real checks use only the
official GitHub repository; fixture release versions are not claims about publication.

## Uninstall entry

Without smoke actions, the preview must show a disabled uninstall entry explaining
that it cannot remove the installed App. With `--smoke-actions`, a stopped fixture
enables it. Confirm the native dialog has **Uninstall and Keep Data**, **Remove All
Data** and a default **Cancel**. Change the fixture to running while that dialog is
open; confirming must fail without recording uninstall or login changes.

`uninstall_outcome` defaults to `cancel`; set it to `failure` or `success` to exercise
the other results. With fixture login enabled, cancellation/failure must record
disable followed by restore and leave the App running; success must record the chosen
mode once, leave fixture login disabled, and exit the App. This does not execute the
installed script, ask for administrator privileges or delete any installed data.

The minimum target is macOS 13. Native acceptance on macOS 14 alone must not be
reported as a macOS 13 runtime test. Installer upgrade and real gateway/network
acceptance remain separate gates.

## 安装验收

本节维护可复用的检查层级和通过标准，适用于安装、升级、登录项、退出与卸载变更。实际运行结果只进入任务记录；当前已知范围由 [证据入口](evidence-map.md#桌面与安装) 维护。安装行为见 [分发契约](../distribution.md)。

| 门槛 | 能证明什么 | 不能证明什么 |
| --- | --- | --- |
| `make test` / `make web-test web-build` / `make desktop-test` | Go、React、桌面认证与能力边界回归 | 真实网络、安装或 macOS 版本兼容性 |
| `check-gui-packaging.sh` | 生产宿主选择、进程匹配、脚本顺序、数据保留与卸载范围 | 真实 launchd / PackageKit / 管理员授权 |
| 两架构 App / PKG 构建和解包验证 | arm64 / x86_64 payload 与 macOS 13 编译目标 | Intel 硬件或 macOS 13 的实际运行 |
| 目标 macOS / 架构上的原生 fixture | WebView、窗口、标题栏、菜单、固定能力交互、TERM 退出 | 实际安装位置的身份门禁与 root 操作 |

`tests/packaging/test_installer.py` 仅在自己的临时目录运行脚本副本，将硬编码安装路径
重定位，并用假系统命令代替 launchd、权限变更、睡眠设置与 receipt 操作。它覆盖首次
seed、升级保留、预检阻断、失败停止、保留数据卸载后重装和彻底卸载。`fixture-launchd.sh` 模拟禁用、查询拒绝、注销延迟或超时、注册冲突、错误 5、
进程退出及监听端点不匹配。该门槛不触碰已安装 App。

在可恢复的目标 macOS 上验证真实 PKG 时，核对安装日志中两个服务分别出现 `ready`。
确认该系统的 `launchctl print` 任务路径、程序路径、PID 与 `lsof` 端点输出可识别。
另测禁用单个后台服务后重装，确认旧服务未被安装器停止、禁用状态保留，按用户选择恢复后可安装。

`tests/packaging/check-repair.sh` 使用模拟检查和授权结果验证修复决策、取消及报告字段。
覆盖授权范围变化、只启用用户服务、部分成功、启用后仍被禁用和查询失败。#134 回归从
两个服务都禁用且没有安装文件开始，调用 Swift 修复逻辑和临时目录中的探针及模拟 launchd，
确认按顺序只启用这两项，重跑安装脚本后两项均就绪，保留用户凭据和恢复记录。
构建和解包检查覆盖两个修复副本；不代表 PackageKit 能在每个 GUI 会话中拉起窗口。
在可恢复环境中，检查安装前禁用、安装后注册失败、管理员取消与批准、端口冲突、无服务启动、
原生菜单、复制及另存为。即使系统设置没有开关，也应能从随包窗口授权启用，复查后选择原包
继续安装。确认取消不更改禁用项，未授权时不启用，不重启已有服务或修改网关配置。
核对报告不含用户名、地址、凭据、配置或完整日志。无 GUI 会话时保留安装失败码。

在可恢复的测试安装中按受影响范围检查：

1. 从 Swift v0.2.4 升级及重复安装 Wails 包；确认单一 App、无旧进程/重复图标、数据保留。
2. 升级前分别设置登录项开启和关闭；升级后读取实际状态、重登录，确认不会意外启用或丢失。
3. 完整退出后重开 App，确认只唤醒 Control Service，网关保持停止。
4. 管理员授权取消、卸载保留数据后重装、彻底卸载；核对 LaunchAgent、Helper、receipt 和文件。
5. macOS 13 及 Intel 原生 GUI：系统 WebView、主窗口、物理菜单栏点击、登录项、退出与卸载。
6. 如果要宣称真实升级网络清理已验证，按 [validation gates](test-gates.md)
   执行相关 Lab 门槛，完成清理；fixture、截图和打包成功不代替这些证据。

### 独立登录项桥接门槛

`python3 tests/desktop/test_login_item.py` 在临时 App 身份中验证真实 ServiceManagement 桥接与两份 ad-hoc 签名间的显式恢复，并注销测试身份。它不证明安装包迁移或真实 logout/login 后的启动。交互步骤见 [desktop smoke](desktop-smoke.md#Unified-Settings)。
