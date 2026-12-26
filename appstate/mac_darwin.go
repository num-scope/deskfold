package appstate

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework AppKit -framework ApplicationServices
#include "window.h"
*/
import "C"
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"
)

// Native 将 macOS 的采集和恢复实现暴露为当前平台的默认后端
type Native = Mac

// IsApplication 检查目标是否为扩展名为 .app 的应用目录
func IsApplication(path string, info os.FileInfo) bool {
	return info.IsDir() && strings.EqualFold(filepath.Ext(path), ".app")
}

// Mac 组合辅助功能接口和应用自动化接口，负责 macOS 的现场采集与恢复
type Mac struct{}

// HasAccess 查询当前进程是否拥有辅助功能权限，查询本身不会弹出授权请求
func HasAccess() bool { return C.df_access() != 0 }

// Running 返回指定应用首个运行实例的进程号，未运行时返回零
func Running(bundle string) int {
	p := C.CString(bundle)
	defer C.free(unsafe.Pointer(p))
	return int(C.df_running(p))
}

// windows 按应用标识列表读取原生窗口数据，解码为资源条目后释放桥接层分配的缓冲区
func windows(filter []string) ([]Entry, error) {
	p := C.CString(strings.Join(filter, "\n"))
	defer C.free(unsafe.Pointer(p))
	result := C.df_windows(p)
	if result == nil {
		return nil, errors.New("未能读取 macOS 窗口")
	}
	defer C.free(unsafe.Pointer(result))
	var out []Entry
	if err := json.Unmarshal([]byte(C.GoString(result)), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// arrange 将窗口标识、文档路径与布局交给原生层，返回匹配及布局恢复状态
func arrange(e Entry) int {
	if e.Bundle == "" {
		return 0
	}
	path := ""
	if e.Kind != Window {
		path = e.Target
	}
	a, b, c := C.CString(e.Bundle), C.CString(e.Name), C.CString(path)
	defer C.free(unsafe.Pointer(a))
	defer C.free(unsafe.Pointer(b))
	defer C.free(unsafe.Pointer(c))
	return int(C.df_arrange(a, b, c, C.int(e.Frame.X), C.int(e.Frame.Y), C.int(e.Frame.W), C.int(e.Frame.H)))
}

// Capture 按范围采集通用窗口和应用专属资源，合并有效条目并分别报告权限不足或应用未运行等情况
func (Mac) Capture(ctx context.Context, sc Scope) ([]Entry, []Report) {
	var entries []Entry
	var logs []Report
	if sc.Windows {
		live, err := windows(sc.Bundles)
		if err != nil {
			logs = append(logs, Report{"窗口", Failed, err.Error()})
		}
		// 已请求专属采集的应用由自动化接口提供更完整的记录，跳过通用窗口结果以免重复
		for _, v := range live {
			if v.Bundle == Finder && sc.Finder || v.Bundle == AppleTerminal && sc.Terminal || v.Bundle == Ghostty && sc.Ghostty || v.Bundle == Chrome && sc.Chrome || v.Bundle == Safari && sc.Safari {
				continue
			}
			if v.Validate() == nil {
				entries = append(entries, v)
			}
		}
		if !HasAccess() {
			logs = append(logs, Report{"窗口", Partial, "未授权辅助功能，仅可记录应用，无法读取文档与位置"})
		}
	}
	for _, source := range []struct {
		on       bool
		name, id string
	}{
		{sc.Finder, "访达", Finder}, {sc.Chrome, "Chrome", Chrome}, {sc.Safari, "Safari", Safari}, {sc.Terminal, "终端", AppleTerminal}, {sc.Ghostty, "Ghostty", Ghostty},
	} {
		if !source.on || ctx.Err() != nil {
			continue
		}
		pid := Running(source.id)
		if pid == 0 {
			logs = append(logs, Report{source.name, Skipped, "应用未运行"})
			continue
		}
		v, err := readAutomation(ctx, source.id, pid)
		if err != nil {
			logs = append(logs, Report{source.name, Failed, err.Error()})
			continue
		}
		if len(v) == 0 {
			logs = append(logs, Report{source.name, Skipped, "没有可记录的窗口"})
		}
		entries = Merge(entries, v...)
	}
	slices.SortStableFunc(entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries, logs
}

// localOpen 重新检查本地目标和指定应用后，使用系统 open 命令按资源类型打开目标
func localOpen(ctx context.Context, e Entry) error {
	args := []string{}
	if e.Kind != Link {
		if info, err := os.Stat(e.Target); err != nil {
			return err
		} else if e.Kind == File && !IsDocument(e.Target, info) {
			return errors.New("跳过非文档或可执行文件，请检查资源")
		} else if e.Kind != File && !info.IsDir() {
			return errors.New("路径类型已变更，请重新选择")
		}
	}
	if e.Opener != "" {
		if st, err := os.Stat(e.Opener); err != nil || !st.IsDir() {
			return errors.New("指定的打开方式不可用，请重新选择应用")
		}
		args = append(args, "-a", e.Opener)
	} else if e.Kind == Terminal {
		app := AppleTerminal
		if e.Bundle == Ghostty {
			app = Ghostty
		}
		args = append(args, "-b", app)
	} else if e.Kind == File && e.Bundle != "" {
		args = append(args, "-b", e.Bundle)
	}
	args = append(args, e.Target)
	sub, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(sub, "/usr/bin/open", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("打开失败：%w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// applyWindow 优先定位并复用现有窗口，无法匹配时请求系统打开，再有限次重试布局恢复
func applyWindow(ctx context.Context, e Entry) Report {
	r := Report{Name: e.Name, Status: Opened, Detail: "已交给系统打开"}
	if e.Kind == Application || e.Kind == Window {
		if e.Kind == Application && e.Bundle != "" && Running(e.Bundle) != 0 {
			r.Detail = "已激活应用"
			r.Status = Reused
		}
	}
	// 用户指定其他打开方式时，原应用的窗口标识和布局不再适用
	canLayout := e.Opener == "" && (e.Frame.W > 0 || e.Kind == Window)
	check := func() bool {
		if !canLayout {
			return false
		}
		switch arrange(e) {
		case 1:
			r.Status = Restored
			r.Detail = "已还原窗口位置"
			return true
		case 2:
			r.Status = Partial
			r.Detail = "窗口布局未完全恢复"
			return true
		}
		return false
	}
	if check() {
		return r
	}
	if err := localOpen(ctx, e); err != nil {
		return Report{e.Name, Failed, err.Error()}
	}
	if canLayout {
		if HasAccess() {
			for attempt := 0; attempt < 6; attempt++ {
				select {
				case <-ctx.Done():
					return Report{e.Name, Partial, "已打开，未确认窗口位置"}
				case <-time.After(170 * time.Millisecond):
				}
				if check() {
					return r
				}
			}
		}
		r.Status = Partial
		r.Detail = "未匹配到原窗口，请检查辅助功能权限"
	}
	if e.Kind == Link {
		r.Detail = "已交给默认浏览器"
	}
	return r
}
