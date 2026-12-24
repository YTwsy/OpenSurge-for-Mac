package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"open-mihomo-gateway/apps/desktop/internal/controlclient"
	"open-mihomo-gateway/apps/desktop/internal/desktopactions"
	"open-mihomo-gateway/apps/desktop/internal/loginitem"
	"open-mihomo-gateway/apps/desktop/internal/menustatus"
	"open-mihomo-gateway/apps/desktop/internal/native"
	"open-mihomo-gateway/apps/desktop/internal/servicelife"
	"open-mihomo-gateway/apps/desktop/internal/trayactivity"
	"open-mihomo-gateway/apps/desktop/internal/uninstall"
	"open-mihomo-gateway/apps/desktop/internal/updates"
)

type desktopHost struct {
	app             *application.App
	main            *application.WebviewWindow
	settings        *application.WebviewWindow
	client          *controlclient.Client
	mu              sync.Mutex
	language        string
	popup           *application.WebviewWindow
	trayMore        *application.WebviewWindow
	tray            *application.SystemTray
	status          *menustatus.Monitor
	activity        *trayactivity.Monitor
	services        *servicelife.Coordinator
	repairAvailable bool
	quitBusy        atomic.Bool
	quitting        atomic.Bool
	login           *loginitem.Manager
	updates         *updates.Checker
	loginSettings   func() error
	uninstaller     *uninstall.Manager
}

func (h *desktopHost) show(path string) {
	if h.popup != nil {
		h.popup.Hide()
	}
	h.main.UnMinimise()
	h.main.Show()
	native.Present(h.main)
	if path != "" {
		value, _ := json.Marshal(path)
		h.main.ExecJS(`window.dispatchEvent(new CustomEvent('opensurge:navigate',{detail:` + string(value) + `}));`)
	}
}

func (h *desktopHost) actions() *desktopactions.Actions {
	return &desktopactions.Actions{
		OpenBrowser: func(ctx context.Context) error {
			if h.quitBusy.Load() {
				return servicelife.ErrQuitting
			}
			ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			if err := h.client.OpenBrowser(ctx, h.app.Browser.OpenURL); err != nil {
				return &desktopactions.Failure{Code: "desktop_browser_failed"}
			}
			h.popup.Hide()
			return nil
		},
		OpenExternal: func(url string) error {
			if !native.ExternalURLAllowed(url) {
				return desktopactions.ErrFailed
			}
			return h.app.Browser.OpenURL(url)
		},
		CopyText: func(text string) error {
			var ok bool
			application.InvokeSync(func() { ok = h.app.Clipboard.SetText(text) })
			if !ok {
				return desktopactions.ErrFailed
			}
			return nil
		},
		SaveRecovery: h.saveRecovery,
		SaveDNSFile:  h.saveDNSFile,
		SetLanguage:  h.setLanguage,
		SetTrayAppearance: func(theme string) {
			native.SetAppearance(h.popup, theme)
			native.SetAppearance(h.trayMore, theme)
		},
		ToggleTrayMenu:        func() { native.ToggleTrayMenu(h.popup, h.trayMore) },
		SetSettingsAppearance: func(theme string) { native.SetAppearance(h.settings, theme) },
		ShowSettings:          h.showSettings,
		ShowMain:              h.show,
		MenuStatus:            h.menuSnapshot,
		TrayActivity:          func() any { return h.activity.Snapshot() },
		Reconnect:             h.reconnect,
		Utilities:             h.utilities,
		Uninstall:             h.uninstall,
		SetLogin: func(enabled bool) (any, error) {
			if !h.quitBusy.CompareAndSwap(false, true) {
				return nil, servicelife.ErrQuitting
			}
			defer h.quitBusy.Store(false)
			return h.login.SetEnabled(enabled), nil
		},
		LoginSettings: h.loginSettings,
		CheckUpdates:  func(ctx context.Context) any { return h.updates.Check(ctx) },
		Quit: func(ctx context.Context, full bool) (bool, error) {
			accepted, err := h.quit(ctx, full)
			if errors.Is(err, servicelife.ErrUnsafe) {
				err = &desktopactions.Failure{Code: "desktop_exit_unsafe"}
			}
			return accepted, err
		},
		SetSleep: func(ctx context.Context, enabled bool) (any, error) {
			if h.quitBusy.Load() {
				return nil, servicelife.ErrQuitting
			}
			return h.status.SetSleep(ctx, func(ctx context.Context) (menustatus.SleepPrevention, error) {
				var result menustatus.SleepPrevention
				err := h.client.WriteJSON(ctx, "PUT", "/api/v1/sleep-prevention", map[string]bool{"enabled": enabled}, &result)
				return result, err
			})
		},
	}
}

// Export uses the same native save panel as recovery cards. No renderer path
// is accepted; the user chooses the destination in the macOS dialog.
func (h *desktopHost) saveDNSFile(name, text string) (bool, error) {
	filename, err := h.app.Dialog.SaveFile().SetFilename(name).AddFilter("YAML", "*.yaml").AttachToWindow(h.main).PromptForSingleSelection()
	if err != nil || filename == "" {
		return false, err
	}
	return true, os.WriteFile(filename, []byte(text), 0600)
}

func (h *desktopHost) saveRecovery(ctx context.Context) (bool, error) {
	readContext, cancel := context.WithTimeout(ctx, 10*time.Second)
	data, err := h.client.Read(readContext, "/api/v1/recovery/card?download=1", 1<<20)
	cancel()
	if err != nil {
		return false, err
	}
	filename, err := h.app.Dialog.SaveFile().SetFilename("OpenSurge-WiFi-DHCP-Recovery-Card.txt").AddFilter("Text", "*.txt").AttachToWindow(h.main).PromptForSingleSelection()
	if err != nil || filename == "" {
		return false, err
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return true, os.WriteFile(filename, data, 0600)
}

func (h *desktopHost) setLanguage(language string) {
	h.mu.Lock()
	if h.language == language {
		h.mu.Unlock()
		return
	}
	h.language = language
	h.mu.Unlock()
	native.SetLanguage(h.main, language == "en")
	if h.popup != nil {
		native.SetLanguage(h.popup, language == "en")
	}
	if h.trayMore != nil {
		native.SetLanguage(h.trayMore, language == "en")
	}
	if h.settings != nil {
		native.SetLanguage(h.settings, language == "en")
		title := "OpenSurge 设置"
		if language == "en" {
			title = "OpenSurge Settings"
		}
		h.settings.SetTitle(title)
	}
	h.setMenu(language == "en")
}

// Only the installed host can open the bundled repair window. No web request
// can select a program, request elevation or supply arguments.
func (h *desktopHost) showInstallationRepair() {
	if !h.repairAvailable || h.quitBusy.Load() || h.quitting.Load() {
		return
	}
	if err := exec.Command("/usr/bin/open", "/Applications/OpenSurge.app/Contents/Helpers/OpenSurge Repair.app").Run(); err != nil {
		h.app.Dialog.Error().SetTitle("OpenSurge").SetMessage(h.text("无法打开修复工具，请重新运行官方安装包。", "Cannot open Installation Repair. Run the official installer again.")).Show()
	}
}

func (h *desktopHost) setMenu(english bool) {
	t := func(zh, en string) string {
		if english {
			return en
		}
		return zh
	}
	menu := h.app.Menu.New()
	appMenu := menu.AddSubmenu("OpenSurge")
	appMenu.Add(t("关于 OpenSurge", "About OpenSurge")).SetRole(application.About)
	appMenu.Add(t("设置…", "Settings…")).SetAccelerator("CmdOrCtrl+,").OnClick(func(*application.Context) { h.showSettings() })
	if h.repairAvailable {
		appMenu.Add(t("安装诊断与修复…", "Installation Repair…")).OnClick(func(*application.Context) { go h.showInstallationRepair() })
	}
	appMenu.Add(t("检查更新…", "Check for Updates…")).OnClick(func(*application.Context) {
		h.showSettings()
		go h.updates.Check(context.Background())
	})
	appMenu.AddSeparator()
	appMenu.Add(t("隐藏 OpenSurge", "Hide OpenSurge")).SetRole(application.Hide).SetAccelerator("CmdOrCtrl+h")
	appMenu.Add(t("隐藏其他应用", "Hide Others")).SetRole(application.HideOthers).SetAccelerator("CmdOrCtrl+OptionOrAlt+h")
	appMenu.Add(t("显示全部", "Show All")).SetRole(application.ShowAll)
	appMenu.AddSeparator()
	appMenu.Add(t("退出 OpenSurge…", "Quit OpenSurge…")).OnClick(func(*application.Context) { h.quitFromMenu(true) })
	appMenu.Add(t("只退出桌面 App…", "Quit Desktop App Only…")).SetAccelerator("CmdOrCtrl+q").OnClick(func(*application.Context) { h.quitFromMenu(false) })
	edit := menu.AddSubmenu(t("编辑", "Edit"))
	for _, item := range []struct {
		zh, en, key string
		role        application.Role
	}{
		{"撤销", "Undo", "CmdOrCtrl+z", application.Undo}, {"重做", "Redo", "CmdOrCtrl+Shift+z", application.Redo},
		{"剪切", "Cut", "CmdOrCtrl+x", application.Cut}, {"复制", "Copy", "CmdOrCtrl+c", application.Copy},
		{"粘贴", "Paste", "CmdOrCtrl+v", application.Paste}, {"全选", "Select All", "CmdOrCtrl+a", application.SelectAll},
	} {
		edit.Add(t(item.zh, item.en)).SetRole(item.role).SetAccelerator(item.key)
	}
	view := menu.AddSubmenu(t("显示", "View"))
	view.Add(t("显示主窗口", "Show Main Window")).OnClick(func(*application.Context) { h.show("") })
	view.Add(t("显示菜单栏面板", "Show Menu Bar Panel")).SetAccelerator("CmdOrCtrl+Shift+m").OnClick(func(*application.Context) { h.showTray() })
	for i, page := range []struct{ path, zh, en string }{
		{"dashboard", "总览", "Overview"}, {"network", "网络设置", "Network Settings"}, {"sources", "代理与规则源", "Sources"}, {"devices", "设备", "Devices"},
		{"connections", "连接", "Connections"}, {"policies", "策略", "Policies"}, {"connectivity", "连通性", "Connectivity"}, {"diagnostics", "诊断", "Diagnostics"},
	} {
		view.Add(t(page.zh, page.en)).SetAccelerator(fmt.Sprintf("CmdOrCtrl+%d", i+1)).OnClick(func(*application.Context) { h.show(page.path) })
	}
	view.AddSeparator()
	view.Add(t("刷新状态", "Refresh Status")).SetAccelerator("CmdOrCtrl+r").OnClick(func(*application.Context) { h.main.ExecJS(`window.dispatchEvent(new Event('opensurge:refresh'));`) })
	view.Add(t("放大", "Zoom In")).SetAccelerator("CmdOrCtrl+=").OnClick(func(*application.Context) { h.main.SetZoom(min(h.main.GetZoom()+0.1, 1.5)) })
	view.Add(t("缩小", "Zoom Out")).SetAccelerator("CmdOrCtrl+-").OnClick(func(*application.Context) { h.main.SetZoom(max(h.main.GetZoom()-0.1, 0.75)) })
	view.Add(t("实际大小", "Actual Size")).SetAccelerator("CmdOrCtrl+0").OnClick(func(*application.Context) { h.main.SetZoom(1) })
	windowMenu := menu.AddSubmenu(t("窗口", "Window"))
	windowMenu.Add(t("最小化", "Minimise")).SetRole(application.Minimise).SetAccelerator("CmdOrCtrl+m")
	windowMenu.Add(t("关闭窗口", "Close Window")).SetRole(application.CloseWindow).SetAccelerator("CmdOrCtrl+w")
	windowMenu.Add(t("进入全屏幕", "Enter Full Screen")).SetRole(application.ToggleFullscreen).SetAccelerator("CmdOrCtrl+Control+f")
	h.app.Menu.Set(menu)
	if h.tray != nil {
		h.tray.SetMenu(h.trayMenu(english))
	}
}
