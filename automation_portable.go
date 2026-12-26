//go:build windows || linux

package main

import (
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/deskfold/internal/desktop"
)

// automationSettings 在 Windows 和 Linux 上说明手动添加资源及配置服务命令时的信任范围
func (a *app) automationSettings() {
	ui.Text("工作区只会打开已添加的资源。请仅添加可信的应用和服务命令。").Style(d.Caption)
}

// captureDialog 在缺少窗口采集能力的平台回到手动添加资源的流程
func (a *app) captureDialog() {
	a.addDialog()
}
