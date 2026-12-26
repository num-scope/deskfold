package appstate

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed automation.js
var script string

// automate 调用内嵌的 macOS 自动化脚本，用标准输入传递 JSON 参数并解析返回值
//
// entry 为空时读取现场，否则请求恢复或聚焦指定窗口
func automate(ctx context.Context, bundle string, pid int, entry *Entry, reply any) error {
	sub, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]any{"bundle": bundle, "pid": pid, "entry": entry})
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(sub, "/usr/bin/osascript", "-l", "JavaScript", "-e", script)
	cmd.Stdin = bytes.NewReader(body)
	data, err := cmd.Output()
	if err != nil {
		if sub.Err() != nil {
			return fmt.Errorf("自动化已取消或未及时响应")
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			detail := strings.TrimSpace(string(exit.Stderr))
			if strings.Contains(detail, "-1743") {
				return fmt.Errorf("请在系统设置的“自动化”中允许 Deskfold 访问此应用")
			}
			if detail != "" {
				return fmt.Errorf("读取或控制窗口失败：%.240s", detail)
			}
		}
		return err
	}
	return json.Unmarshal(data, reply)
}

// terminalCWD 按终端设备查找已知 shell 进程的工作目录，设备名无效或查找失败时返回空字符串
func terminalCWD(ctx context.Context, tty string) string {
	if !strings.HasPrefix(tty, "/dev/ttys") {
		return ""
	}
	if _, err := strconv.Atoi(strings.TrimPrefix(tty, "/dev/ttys")); err != nil {
		return ""
	}
	text, err := exec.CommandContext(ctx, "/bin/ps", "-t", filepath.Base(tty), "-o", "pid=,comm=").Output()
	if err != nil {
		return ""
	}
	var result string
	for line := range strings.SplitSeq(string(text), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch strings.TrimPrefix(filepath.Base(fields[1]), "-") {
		case "bash", "zsh", "sh", "nu", "fish", "tcsh":
		default:
			continue
		}
		if _, err := strconv.Atoi(fields[0]); err != nil {
			continue
		}
		out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-anP", "-p", fields[0], "-d", "cwd", "-Fn").Output()
		if err != nil {
			continue
		}
		for v := range strings.SplitSeq(string(out), "\n") {
			if strings.HasPrefix(v, "n/") {
				result = v[1:]
			}
		}
	}
	return result
}

// readAutomation 将应用返回的目录、终端和浏览器记录转换为可恢复条目，过滤无效路径及网址
func readAutomation(ctx context.Context, bundle string, pid int) ([]Entry, error) {
	var rows []Entry
	if err := automate(ctx, bundle, pid, nil, &rows); err != nil {
		return nil, err
	}
	var result []Entry
	for _, v := range rows {
		v.Bundle = bundle
		switch v.Kind {
		case Terminal:
			if bundle == AppleTerminal {
				v.Target = terminalCWD(ctx, v.Target)
			}
			if strings.HasPrefix(v.Target, "file://") {
				u, err := url.Parse(v.Target)
				if err != nil {
					continue
				}
				v.Target = u.Path
			}
			if !filepath.IsAbs(v.Target) {
				continue
			}
			v.Name += " · " + filepath.Base(v.Target)
		case Directory:
			u, err := url.Parse(v.Target)
			if err != nil || u.Scheme != "file" {
				continue
			}
			v.Target = u.Path
			if v.Name == "" {
				v.Name = filepath.Base(u.Path)
			}
		case Browser:
			var tabs []Tab
			for i, t := range v.Tabs {
				if !IsWeb(t.URL) {
					continue
				}
				if i == v.Active {
					v.Active = len(tabs)
				}
				tabs = append(tabs, t)
			}
			if len(tabs) == 0 {
				continue
			}
			v.Tabs = tabs
			v.Active = min(max(0, v.Active), len(tabs)-1)
			title := v.Tabs[v.Active].Title
			if title == "" {
				title = v.Tabs[v.Active].URL
			}
			v.Name += " · " + title
		}
		if v.Anchor != "" {
			// 窗口编号可能在应用重启后复用，附加进程号以区分不同运行实例
			v.Anchor = fmt.Sprintf("%d:%s", pid, v.Anchor)
		}
		if v.Validate() == nil {
			result = append(result, v)
		}
	}
	return result, nil
}

// restoreBrowser 恢复或复用标签页并更新可跟踪的窗口标识，标签分散或混有无关页面时暂停跟踪
func restoreBrowser(ctx context.Context, v *Entry) Report {
	var r struct {
		ID                     string
		Added, Reused, Missing int
		Layout                 bool
		Unrelated, Scattered   bool
	}
	err := automate(ctx, v.Bundle, Running(v.Bundle), v, &r)
	if err != nil {
		return Report{v.Name, Failed, err.Error()}
	}
	if r.ID != "" && v.Target == "" && !r.Unrelated && !r.Scattered {
		v.Anchor = fmt.Sprintf("%d:%s", Running(v.Bundle), r.ID)
	}
	state := Restored
	detail := fmt.Sprintf("已请求打开 %d 页，复用 %d 页，未打开 %d 页", r.Added, r.Reused, r.Missing)
	if r.Missing > 0 || !r.Layout {
		state = Partial
	}
	if !r.Layout {
		detail += "。窗口位置未能复原"
	}
	if r.Unrelated || r.Scattered {
		state = Partial
		detail += "。部分网页在其他窗口，未合并或移动已有标签"
		if v.Follow {
			v.Follow = false
			detail += "，已暂停跟踪"
		}
	}
	if r.Added+r.Reused == 0 {
		state = Failed
	} else if r.Added == 0 && state == Restored {
		state = Reused
	}
	return Report{v.Name, state, detail}
}

// Restore 按顺序恢复条目，浏览器按标签组处理，终端和访达可按目录复用现有会话
//
// 返回更新后的条目副本及操作报告，取消时保留尚未处理的条目
func (Mac) Restore(ctx context.Context, entries []Entry) ([]Entry, []Report) {
	out := append([]Entry(nil), entries...)
	var logs []Report
	// 同一次恢复中按应用复用采集结果，避免为每个目录重复查询所有窗口
	existingByApp := map[string][]Entry{}
	for i, v := range out {
		if ctx.Err() != nil {
			logs = append(logs, Report{"恢复", Skipped, "已取消后续操作"})
			break
		}
		if err := v.Validate(); err != nil {
			logs = append(logs, Report{v.Name, Failed, err.Error()})
			continue
		}
		if v.Kind == Browser {
			logs = append(logs, restoreBrowser(ctx, &out[i]))
			continue
		}
		if (v.Kind == Terminal && (v.Anchor != "" || v.Reuse)) || (v.Kind == Directory && v.Bundle == Finder && v.Anchor != "") {
			existing, ok := existingByApp[v.Bundle]
			if !ok {
				if pid := Running(v.Bundle); pid != 0 {
					var err error
					existing, err = readAutomation(ctx, v.Bundle, pid)
					if err != nil {
						logs = append(logs, Report{v.Name, Failed, err.Error()})
						continue
					}
				}
				existingByApp[v.Bundle] = existing
			}
			found := false
			for _, e := range existing {
				if e.Target == v.Target {
					var result struct{ Focused bool }
					r := Report{v.Name, Reused, "已复用当前目录"}
					if err := automate(ctx, e.Bundle, Running(e.Bundle), &e, &result); err != nil || !result.Focused {
						r = Report{v.Name, Partial, "目录已经打开，未能将窗口前置"}
					}
					if v.Frame.W > 0 && arrange(v) != 1 {
						r.Status = Partial
						r.Detail += "，未能复原位置"
					}
					logs = append(logs, r)
					out[i].Anchor = e.Anchor
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		report := applyWindow(ctx, v)
		logs = append(logs, report)
	}
	return out, logs
}
