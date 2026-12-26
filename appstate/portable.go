//go:build windows || linux

package appstate

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"

	"github.com/egoist/mygo"
)

// Native 在 Windows 和 Linux 上通过系统打开资源，平台后端仅提供恢复能力
type Native struct{}

// Restore 依次打开已保存的资源，无法还原窗口布局或浏览器标签组时标记为部分恢复
func (Native) Restore(ctx context.Context, entries []Entry) ([]Entry, []Report) {
	var rows []Report
	for _, v := range entries {
		if ctx.Err() != nil {
			rows = append(rows, Report{"恢复", Skipped, "已取消后续操作"})
			break
		}
		r := Report{v.Name, Opened, "已交给系统打开"}
		if err := openResource(v); err != nil {
			r.Status, r.Detail = Failed, err.Error()
		} else if v.Frame.W > 0 || v.Kind == Window || v.Kind == Browser {
			r.Status, r.Detail = Partial, "已打开，未恢复窗口布局或原有标签组"
		}
		rows = append(rows, r)
	}
	return slices.Clone(entries), rows
}

// openResource 校验条目后选择系统默认程序、指定应用或终端，打开本地资源前再次核对文件类型
func openResource(e Entry) error {
	if err := e.Validate(); err != nil {
		return err
	}
	switch e.Kind {
	case Link:
		return mygo.Shell.OpenExternal(e.Target)
	case Browser:
		for _, tab := range e.Tabs {
			if err := mygo.Shell.OpenExternal(tab.URL); err != nil {
				return err
			}
		}
		return nil
	}
	info, err := os.Stat(e.Target)
	if err != nil {
		return err
	}
	switch e.Kind {
	case Application, Window:
		if !IsApplication(e.Target, info) {
			return errors.New("请重新选择本机应用")
		}
		return launch(exec.Command(e.Target))
	case Directory, Terminal:
		if !info.IsDir() {
			return errors.New("请重新选择目录")
		}
		if e.Kind == Terminal {
			return openTerminal(e.Target)
		}
	case File:
		if !IsDocument(e.Target, info) {
			return errors.New("已跳过脚本或可执行文件")
		}
	}
	if e.Opener != "" {
		if !AvailableApplication(e.Opener) {
			return errors.New("请重新选择打开方式")
		}
		return launch(exec.Command(e.Opener, e.Target))
	}
	return mygo.Shell.OpenPath(e.Target)
}

// launch 启动独立应用并在后台等待其退出，返回值只反映启动是否成功
func launch(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
