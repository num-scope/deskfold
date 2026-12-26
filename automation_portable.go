//go:build windows || linux

package main

import (
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/deskfold/internal/desktop"
)

func (a *app) automationSettings() {
	ui.Text("工作区只会打开已添加的资源。请仅添加可信的应用和服务命令。").Style(d.Caption)
}

func (a *app) captureDialog() {
	a.addDialog()
}
