package main

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	as "github.com/num-scope/deskfold/appstate"
	d "github.com/num-scope/deskfold/internal/desktop"
	"os/exec"
)

// automationSettings 分别展示辅助功能和自动化的用途，以及对应的系统设置入口
func (a *app) automationSettings() {
	ui.Column().Style(s.Gap(6)).Children(func() {
		a.permissionStatus()
		ui.Text("用于读取打开的文档和还原窗口位置。手动添加文件无需此权限。").Style(d.Caption)
	})
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text("自动化").Style(d.Strong)
			ui.Spacer()
			d.Action("系统设置", nil, false, func() { a.settings("Automation") }).Label("打开自动化设置")
		})
		ui.Text("读取指定应用的标签页、目录和窗口。采集 Safari 前请关闭私人窗口。").Style(d.Caption)
	})
	d.Rule()
}

// settings 异步打开指定的 macOS 隐私设置面板，授权操作由用户在系统设置中完成
func (a *app) settings(kind string) {
	go exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_"+kind).Run()
}

// permissionStatus 显示当前辅助功能授权状态，以及缺少权限时仍能采集的内容
func (a *app) permissionStatus() {
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Text("辅助功能").Style(d.Strong)
		if as.HasAccess() {
			tag("已授权", good)
		} else {
			tag("未授权 · 仅记录应用", amber)
		}
		ui.Spacer()
		d.Action("系统设置", nil, false, func() { a.settings("Accessibility") }).Label("打开辅助功能设置")
	})
}

// captureDialog 让用户选择采集来源并在读取浏览器前提示隐私风险，确认后只生成预览
func (a *app) captureDialog() {
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text("采集窗口").Style(d.Title)
		ui.Text("只读取勾选的来源，确认后保存。").Style(d.Caption)
	})
	windows, finder, chrome, safari, terminal, ghostty := ui.NewSignal(true), ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Checkbox(windows, "桌面应用、文档和窗口位置")
		a.permissionStatus()
	})
	d.Rule()
	ui.Column().Style(s.Gap(12)).Children(func() {
		ui.Text("以下来源需要自动化权限").Style(d.Caption)
		ui.Checkbox(finder, "访达目录")
		ui.Row().Style(s.Gap(16)).Children(func() {
			ui.Checkbox(terminal, "终端工作目录").Style(d.Flex)
			ui.Checkbox(ghostty, "Ghostty 工作目录").Style(d.Flex)
		})
		ui.Row().Style(s.Gap(16)).Children(func() {
			ui.Checkbox(chrome, "Chrome 普通标签页").Style(d.Flex)
			ui.Checkbox(safari, "Safari 标签页").Style(d.Flex)
		})
		ui.Show(func() bool { return chrome.Get() || safari.Get() }, func() {
			ui.Text(func() string {
				if safari.Get() {
					return "Safari 可能包含私人标签页。请先关闭私人窗口，并检查网址中的敏感信息。"
				}
				return "网址可能含敏感信息，请在保存前核对。"
			}).Style(d.Caption, s.TextColor(amber))
		})
	})
	a.confirm("预览", func() error {
		sc := as.Scope{Windows: windows.Peek(), Finder: finder.Peek(), Chrome: chrome.Peek(), Safari: safari.Peek(), Terminal: terminal.Peek(), Ghostty: ghostty.Peek()}
		if !sc.Windows && !sc.Finder && !sc.Chrome && !sc.Safari && !sc.Terminal && !sc.Ghostty {
			return fmt.Errorf("请至少选择一项")
		}
		a.capture(sc)
		return nil
	})
}
