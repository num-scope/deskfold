// Package appstate 描述可恢复的资源及平台操作，保存引用和窗口信息，文档内容、命令历史和浏览器凭据不进入快照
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

// Kind 区分资源类型，决定条目的校验规则和恢复方式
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

// Rect 记录窗口左上角的屏幕坐标与尺寸，宽度为零表示没有可恢复的布局
type Rect struct{ X, Y, W, H int }

// Tab 保留网页地址与标题，恢复时以地址识别已打开的标签页
type Tab struct{ URL, Title string }

// Entry 描述一个可恢复的资源，Target 保存目标路径或网址，Anchor 标识采集时的窗口或会话
type Entry struct {
	Kind         Kind
	Name, Target string
	Bundle       string
	Opener       string
	Frame        Rect
	Anchor       string
	Tabs         []Tab
	Active       int
	// Follow 允许切换工作区时用匹配到的窗口更新这条记录
	Follow bool
	Reuse  bool
}

// Key 生成合并和跟踪时使用的资源键，支持窗口标识的条目优先按 Anchor 区分同一目标的多个窗口
func (e Entry) Key() string {
	if e.Anchor != "" && (e.Kind == Browser || e.Kind == Window || e.Kind == Terminal || e.Kind == Directory) {
		return string(e.Kind) + "\n" + e.Bundle + "\n" + e.Anchor
	}
	return string(e.Kind) + "\n" + e.Bundle + "\n" + e.Target
}

// Label 返回资源类型的中文显示名，未识别的类型统一标为未知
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

// Detail 按资源类型生成列表副标题，优先展示指定的打开方式，其次展示标签数量、窗口尺寸或目标地址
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

// IsWeb 检查地址是否为带主机名且不含用户凭据、回车、换行和空字节的 HTTP 或 HTTPS 链接
func IsWeb(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(value, "\r\n\x00")
}

// AvailableApplication 检查本地路径当前是否存在，并按所在平台的规则确认它能作为应用选择
func AvailableApplication(path string) bool {
	info, err := os.Stat(path)
	return err == nil && IsApplication(path, info)
}

// Validate 检查资源类型、名称、目标格式和指定的打开方式，实际路径的可用性由恢复流程检查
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

// Outcome 区分资源或服务的处理结果，供界面判断是否需要提示用户检查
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

// Report 记录单个操作的对象、结果和说明，用于汇总一次批量操作
type Report struct {
	Name   string
	Status Outcome
	Detail string
}

// Scope 指定允许采集的资源来源，Bundles 用于限制通用窗口采集涉及的应用
type Scope struct {
	Windows, Finder, Chrome, Safari, Terminal, Ghostty bool
	Bundles                                            []string
}

// Capturer 表示平台支持按范围采集窗口，返回可恢复条目和各来源的诊断信息
type Capturer interface {
	// Capture 按指定范围返回候选条目和诊断信息，由调用方决定哪些结果需要保存
	Capture(context.Context, Scope) ([]Entry, []Report)
}

// Backend 定义资源恢复接口，返回更新后的资源列表与逐项处理报告
type Backend interface {
	// Restore 依次恢复资源，返回的条目可能包含本次匹配到的新窗口标识
	Restore(context.Context, []Entry) ([]Entry, []Report)
}

// Refresh 仅刷新已经启用跟踪的资源，未找到对应窗口时保留上次记录
func Refresh(ctx context.Context, backend Backend, old []Entry) ([]Entry, []Report) {
	return RefreshProject(ctx, backend, old, "")
}

// RefreshProject 更新匹配到的已跟踪条目，并按需加入项目目录下新打开的文档
//
// 候选文件来自系统报告的已打开窗口，整个过程无需递归扫描项目目录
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
			// 窗口快照只反映现场状态，复用策略和指定的打开方式应沿用用户的选择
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
		// 先解析根目录和候选文件的符号链接，再判断真实路径是否位于项目内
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

// IsDocument 筛选可按普通文档打开的文件，排除可执行文件及已列出的脚本、安装包和快捷方式
func IsDocument(path string, info os.FileInfo) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return info.Mode().IsRegular() && info.Mode()&0111 == 0 && !slices.Contains([]string{".command", ".sh", ".zsh", ".tool", ".terminal", ".webloc", ".url", ".scpt", ".workflow", ".app", ".pkg", ".dmg", ".jar", ".action", ".osax", ".exe", ".bat", ".cmd", ".com", ".msi", ".lnk", ".ps1", ".vbs", ".wsf", ".hta", ".scr", ".desktop", ".appimage"}, ext)
}

// Merge 按资源键合并条目，已有条目原位更新，新条目按传入顺序追加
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
