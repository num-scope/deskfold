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

type Native struct{}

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

func launch(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
