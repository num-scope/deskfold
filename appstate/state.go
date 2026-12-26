// Package appstate models restorable resources independently of Deskfold's UI.
// Endpoints contain references only: no document bytes, shell history or cookies.
package appstate

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const (
	Chrome        = "com.google.Chrome"
	Safari        = "com.apple.Safari"
	Finder        = "com.apple.finder"
	Ghostty       = "com.mitchellh.ghostty"
	AppleTerminal = "com.apple.Terminal"
)

type Kind string

const (
	File        Kind = "file"
	Directory   Kind = "folder"
	Application Kind = "app"
	Terminal    Kind = "terminal"
	Link        Kind = "link"
	Browser     Kind = "tabs"
	Window      Kind = "window"
)

type Rect struct{ X, Y, W, H int }
type Tab struct{ URL, Title string }
type Entry struct {
	Kind         Kind
	Name, Target string
	Bundle       string
	Opener       string
	Frame        Rect
	Anchor       string
	Tabs         []Tab
	Active       int
	// Follow is opt-in for a particular captured window across switches.
	Follow bool
	Reuse  bool
}

func (e Entry) Key() string {
	if e.Anchor != "" && (e.Kind == Browser || e.Kind == Window || e.Kind == Terminal || e.Kind == Directory) {
		return string(e.Kind) + "\n" + e.Bundle + "\n" + e.Anchor
	}
	return string(e.Kind) + "\n" + e.Bundle + "\n" + e.Target
}
func (e Entry) Label() string {
	switch e.Kind {
	case File:
		return "文件"
	case Directory:
		return "文件夹"
	case Link:
		return "网页"
	case Terminal:
		return "终端"
	case Application:
		return "应用"
	case Window:
		return "窗口"
	case Browser:
		return "标签组"
	}
	return "未知"
}
func (e Entry) Detail() string {
	if e.Opener != "" {
		return filepath.Base(e.Opener) + "  ·  " + e.Target
	}
	switch e.Kind {
	case Browser:
		browser := "Chrome"
		if e.Bundle == Safari {
			browser = "Safari"
		}
		count := fmt.Sprintf("%d 个标签页", len(e.Tabs))
		if e.Name == browser || strings.HasPrefix(e.Name, browser+" · ") {
			return count
		}
		return count + " · " + browser
	case Window, Application:
		if e.Frame.W > 0 {
			return fmt.Sprintf("%s   %d × %d", e.Bundle, e.Frame.W, e.Frame.H)
		}
	}
	return e.Target
}

func IsWeb(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(value, "\r\n\x00")
}
func AvailableApplication(path string) bool {
	info, err := os.Stat(path)
	return err == nil && IsApplication(path, info)
}

func (e Entry) Validate() error {
	if e.Opener != "" {
		ext := strings.ToLower(filepath.Ext(e.Opener))
		if (e.Kind != File && e.Kind != Directory) || !filepath.IsAbs(e.Opener) ||
			runtime.GOOS == "darwin" && ext != ".app" || runtime.GOOS == "windows" && ext != ".exe" {
			return fmt.Errorf("请指定本地应用程序")
		}
	}
	if strings.TrimSpace(e.Name) == "" {
		return fmt.Errorf("资源缺少名称")
	}
	switch e.Kind {
	case Browser:
		if e.Bundle != Chrome && e.Bundle != Safari {
			return fmt.Errorf("不支持的浏览器")
		}
		if len(e.Tabs) == 0 {
			return fmt.Errorf("没有可恢复的标签")
		}
		for _, t := range e.Tabs {
			if !IsWeb(t.URL) {
				return fmt.Errorf("不支持的网页地址")
			}
		}
	case Link:
		if !IsWeb(e.Target) {
			return fmt.Errorf("请输入有效的 HTTP 或 HTTPS 地址，不包含账号密码")
		}
	case Directory, Terminal, File, Application:
		if !filepath.IsAbs(e.Target) {
			return fmt.Errorf("请选择本机文件或目录")
		}
	case Window:
		if e.Bundle == "" || !filepath.IsAbs(e.Target) {
			return fmt.Errorf("无法定位窗口的应用")
		}
	default:
		return fmt.Errorf("未知资源类型")
	}
	return nil
}

type Outcome string

const (
	Restored Outcome = "已恢复"
	Opened   Outcome = "已打开"
	Reused   Outcome = "已复用"
	Partial  Outcome = "部分恢复"
	Failed   Outcome = "失败"
	Skipped  Outcome = "已跳过"
	Updated  Outcome = "已更新"
	Stopped  Outcome = "已停止"
	Canceled Outcome = "已取消"
)

type Report struct {
	Name   string
	Status Outcome
	Detail string
}
type Scope struct {
	Windows, Finder, Chrome, Safari, Terminal, Ghostty bool
	Bundles                                            []string
}
type Capturer interface {
	Capture(context.Context, Scope) ([]Entry, []Report)
}

type Backend interface {
	Restore(context.Context, []Entry) ([]Entry, []Report)
}

// Refresh follows only resources chosen by the user. A closed window,
// disabled permission or transient failure must never erase its snapshot.
func Refresh(ctx context.Context, backend Backend, old []Entry) ([]Entry, []Report) {
	return RefreshProject(ctx, backend, old, "")
}

// RefreshProject can also follow documents opened from a user-selected folder.
// Only open document URLs reported by macOS are inspected. It never walks a project.
func RefreshProject(ctx context.Context, backend Backend, old []Entry, project string) ([]Entry, []Report) {
	out := append([]Entry(nil), old...)
	var sc Scope
	follow := false
	for _, e := range old {
		if !e.Follow {
			continue
		}
		follow = true
		switch e.Kind {
		case Browser:
			if e.Bundle == Chrome {
				sc.Chrome = true
			} else if e.Bundle == Safari {
				sc.Safari = true
			}
		case Terminal:
			if e.Anchor == "" && e.Frame.W > 0 {
				sc.Windows = true
				sc.Bundles = append(sc.Bundles, e.Bundle)
			} else if e.Bundle == Ghostty {
				sc.Ghostty = true
			} else {
				sc.Terminal = true
			}
		case Directory:
			if e.Bundle == Finder && e.Anchor != "" {
				sc.Finder = true
			} else {
				sc.Windows = true
				sc.Bundles = append(sc.Bundles, e.Bundle)
			}
		default:
			sc.Windows = true
			sc.Bundles = append(sc.Bundles, e.Bundle)
		}
	}
	if project != "" {
		sc.Windows = true
		sc.Bundles = nil
	} else if !follow {
		return out, nil
	}
	capture, ok := backend.(Capturer)
	if !ok {
		return out, []Report{{"跟踪窗口", Skipped, "系统没有提供此窗口信息，已保留原记录"}}
	}
	live, logs := capture.Capture(ctx, sc)
	n := 0
	for i, e := range out {
		if !e.Follow {
			continue
		}
		for _, v := range live {
			if e.Key() != v.Key() {
				continue
			}
			if v.Kind == Application && e.Frame.W != 0 {
				break
			}
			if v.Validate() != nil {
				break
			}
			v.Follow = true
			v.Reuse = e.Reuse
			v.Opener = e.Opener
			out[i] = v
			n++
			break
		}
	}
	if ctx.Err() != nil {
		return old, nil
	}
	if project != "" {
		known := make(map[string]bool)
		for _, e := range out {
			if e.Kind == File {
				known[e.Target] = true
			}
		}
		root, err := filepath.EvalSymlinks(project)
		if err != nil {
			logs = append(logs, Report{"项目文档", Partial, "项目目录不可用，已保留之前的文件记录"})
		} else {
			added := 0
			for _, v := range live {
				if v.Kind != File || known[v.Target] || v.Validate() != nil {
					continue
				}
				full, err := filepath.EvalSymlinks(v.Target)
				if err != nil {
					continue
				}
				rel, err := filepath.Rel(root, full)
				if err != nil || !filepath.IsLocal(rel) {
					continue
				}
				info, err := os.Stat(full)
				if err != nil || !IsDocument(full, info) {
					continue
				}
				if len(out) >= 400 {
					logs = append(logs, Report{"项目文档", Partial, "现场已满，未再追加项目文档"})
					break
				}
				v.Follow = true
				out = append(out, v)
				known[v.Target] = true
				added++
			}
			logs = append(logs, Report{"项目文档", Updated, fmt.Sprintf("捕获 %d 个新打开的项目文档", added)})
		}
	}
	logs = append(logs, Report{"跟踪窗口", Updated, fmt.Sprintf("已更新 %d 项，未找到的窗口保留上次记录", n)})
	return out, logs
}

func IsDocument(path string, info os.FileInfo) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return info.Mode().IsRegular() && info.Mode()&0111 == 0 && !slices.Contains([]string{".command", ".sh", ".zsh", ".tool", ".terminal", ".webloc", ".url", ".scpt", ".workflow", ".app", ".pkg", ".dmg", ".jar", ".action", ".osax", ".exe", ".bat", ".cmd", ".com", ".msi", ".lnk", ".ps1", ".vbs", ".wsf", ".hta", ".scr", ".desktop", ".appimage"}, ext)
}

func Merge(old []Entry, add ...Entry) []Entry {
	out := append([]Entry(nil), old...)
	index := map[string]int{}
	for i, e := range out {
		index[e.Key()] = i
	}
	for _, v := range add {
		if i, ok := index[v.Key()]; ok {
			out[i] = v
			continue
		}
		index[v.Key()] = len(out)
		out = append(out, v)
	}
	return out
}
