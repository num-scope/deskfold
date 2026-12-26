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
	"slices"
	"strings"
	"time"
	"unsafe"
)

const (
	Chrome        = "com.google.Chrome"
	Safari        = "com.apple.Safari"
	Finder        = "com.apple.finder"
	Ghostty       = "com.mitchellh.ghostty"
	AppleTerminal = "com.apple.Terminal"
)

type Mac struct{}

func HasAccess() bool { return C.df_access() != 0 }

func Running(bundle string) int {
	p := C.CString(bundle)
	defer C.free(unsafe.Pointer(p))
	return int(C.df_running(p))
}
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

func (Mac) Capture(ctx context.Context, sc Scope) ([]Entry, []Report) {
	var entries []Entry
	var logs []Report
	if sc.Windows {
		live, err := windows(sc.Bundles)
		if err != nil {
			logs = append(logs, Report{"窗口", Failed, err.Error()})
		}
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

func applyWindow(ctx context.Context, e Entry) Report {
	r := Report{Name: e.Name, Status: Opened, Detail: "已交给系统打开"}
	if e.Kind == Application || e.Kind == Window {
		if e.Kind == Application && e.Bundle != "" && Running(e.Bundle) != 0 {
			r.Detail = "已激活应用"
			r.Status = Reused
		}
	}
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
