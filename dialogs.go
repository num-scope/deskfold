package main

import (
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	as "github.com/num-scope/deskfold/appstate"
	d "github.com/num-scope/deskfold/internal/desktop"
)

func (a *app) modalView(m *modal, panel ui.Element) {
	panel.Style(s.Width(504), s.Gap(16), s.Padding(24))
	switch m.kind {
	case "note":
		note := ui.NewSignal(a.here().Note)
		ui.Row().Style(s.Gap(12)).Children(func() {
			ui.Text("接续笔记").Style(d.Title, d.Fixed)
			ui.Text(a.here().Name).Style(d.Caption, s.SingleLine(true), d.Flex).Tooltip(a.here().Name)
		})
		msg := ui.NewSignal("")
		save := func() {
			l := a.book.Peek().clone()
			i := a.selected.Peek()
			l.Work[i].Note = strings.TrimSpace(note.Peek())
			if err := a.save(l, i, "已保存笔记"); err != nil {
				msg.Set(err.Error())
			}
		}
		ui.TextArea(note).Label("笔记内容").Placeholder("下次从哪里继续？").
			Style(s.Height(144)).OnShortcut(ui.Cmd, ui.KeyEnter, save).OnShortcut(ui.Cmd, ui.KeyS, save).Focus()
		formError(msg)
		a.buttons("保存", save)
	case "new", "edit":
		a.workspaceEditor(m.kind == "new")
	case "delete":
		ui.Text("移除工作区「" + a.here().Name + "」？").Style(d.Title).Tooltip(a.here().Name)
		ui.Text("现场记录、笔记和独占服务配置将被删除。项目和原文件会保留。").Style(d.Caption)
		a.confirm("移除工作区", func() error { return a.remove(a.selected.Peek(), "") })
	case "add":
		a.addDialog()
	case "item":
		a.itemDialog(m.entry)
	case "capture":
		a.captureDialog()
	case "captureResults":
		a.candidates(m)
	case "access":
		a.access()
	case "services":
		a.servicePicker(m.id)
	case "service":
		a.serviceEditor(m.spec)
	case "detach":
		book := a.book.Peek()
		ui.Text("移除服务「" + book.Catalog[m.id].Name + "」？").Style(d.Title)
		if book.references()[m.id] > 1 {
			ui.Text("仅解除与当前工作区的关联，其他工作区仍可使用。").Style(d.Caption)
		} else {
			ui.Text("这是唯一关联的工作区，服务配置也将删除。").Style(d.Caption)
		}
		a.confirm("移除服务", func() error { return a.remove(a.selected.Peek(), m.id) })
	case "all":
		a.allServices()
	case "stop":
		ui.Text("停止「" + a.book.Peek().Catalog[m.id].Name + "」？").Style(d.Title)
		if n := a.book.Peek().references()[m.id]; n > 1 {
			ui.Textf("停止将影响共用此服务的 %d 个工作区。", n).Style(s.TextColor(d.Error))
		}
		ui.Text("其他服务仍在使用时不会停止。").Style(d.Caption)
		a.buttons("停止服务", func() { a.manage("stop", []string{m.id}) })
	case "log":
		a.serviceLog(m.id)
	case "quit":
		ui.Text("还有服务在运行").Style(d.Title)
		ui.Text("退出会停止 Deskfold 启动的所有服务，包括共享服务。若停止失败，窗口会保持打开。").Style(d.Caption)
		a.buttons("停止并退出", func() { a.manage("quit", nil) })
	}
}

func (a *app) buttons(label string, submit func()) {
	ui.Row().Style(s.Gap(8), d.Fixed).Children(func() {
		ui.Spacer()
		d.Action("取消", nil, false, a.close)
		d.Action(label, nil, true, submit)
	})
}

func formError(msg *ui.Signal[string]) {
	ui.Show(func() bool { return msg.Get() != "" }, func() { ui.Text(msg).Style(s.TextColor(d.Error), s.FontSize(13), s.MaxLines(2)).Tooltip(msg) })
}

func (a *app) confirm(title string, fn func() error) {
	msg := ui.NewSignal("")
	formError(msg)
	a.buttons(title, func() {
		if err := fn(); err != nil {
			msg.Set(err.Error())
		}
	})
}

func formField(label string, content func()) ui.Element {
	return ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(label).Style(d.Strong, s.FontSize(13))
		content()
	})
}

func (a *app) folderInput(value *ui.Signal[string], title string) {
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.TextInput(value).Label("输入"+title).Placeholder("选择或输入完整路径").Style(d.Flex, s.Height(32))
		d.Tool("选择目录", d.Folder, func() {
			d.Choose(a.win, mygo.OpenDialogOptions{Directory: true, Title: title}, func(paths []string) {
				if len(paths) > 0 {
					value.Set(paths[0])
				}
			})
		}).Style(s.Width(32), s.Height(32))
	})
}

func (a *app) workspaceEditor(create bool) {
	w := a.here()
	title, submit := "工作区设置", "保存"
	if create {
		w = workspace{}
		title, submit = "新建工作区", "创建"
	}
	name, project, note := ui.NewSignal(w.Name), ui.NewSignal(w.Project), ui.NewSignal(w.Note)
	track := ui.NewSignal(w.TrackProject)
	msg := ui.NewSignal("")
	save := func() {
		if err := a.storeWorkspace(name.Peek(), note.Peek(), project.Peek(), create, track.Peek()); err != nil {
			msg.Set(err.Error())
		}
	}
	ui.Text(title).Style(d.Title)
	formField("名称", func() {
		ui.TextInput(name).OnSubmit(save).Label("工作区名称").Placeholder("1–50 个字符").Style(s.Height(32)).Focus()
	})
	formField("项目目录（可选）", func() {
		a.folderInput(project, "项目目录")
		ui.Show(func() bool { return strings.TrimSpace(project.Get()) != "" || track.Get() }, func() {
			ui.Checkbox(track, "切出时收录此目录中打开的文档（需辅助功能权限）").Style(s.MarginTop(4))
		})
	})
	formField("接续笔记（可选）", func() {
		ui.TextArea(note).Label("笔记内容").Placeholder("下次从哪里继续？").Style(s.Height(88))
	})
	formError(msg)
	ui.Row().Style(s.Gap(8)).Children(func() {
		if !create {
			d.Action("移除工作区", nil, false, func() { a.open("delete") }).Style(s.TextColor(d.Error))
		}
		ui.Spacer()
		d.Action("取消", nil, false, a.close)
		d.Action(submit, nil, true, save)
	})
}

func (a *app) addDialog() {
	ui.Text("添加资源").Style(d.Title)
	ui.Row().Style(s.Gap(8)).Children(func() {
		d.Action("文件或应用", d.File, false, func() { a.pickFiles(false) })
		d.Action("文件夹", d.Folder, false, func() { a.pickFiles(true) })
		d.Action("采集窗口", capture, false, func() { a.open("capture") })
	})
	d.Rule()
	reuse := ui.NewSignal(false)
	ui.Column().Style(s.Gap(10)).Children(func() {
		ui.Text("终端目录").Style(d.Strong)
		ui.Row().Style(s.Gap(8)).Children(func() {
			for _, v := range []struct{ label, bundle string }{{"终端", as.AppleTerminal}, {"Ghostty", as.Ghostty}} {
				d.Action(v.label, prompt, false, func() {
					a.close()
					d.Choose(a.win, mygo.OpenDialogOptions{Title: "选择终端目录", Directory: true}, func(paths []string) {
						if len(paths) == 0 || a.dialog.Peek() != nil {
							return
						}
						entry := as.Entry{Kind: as.Terminal, Name: v.label + " · " + filepath.Base(paths[0]), Bundle: v.bundle, Target: paths[0], Reuse: reuse.Peek()}
						if err := a.addEntries(entry); err != nil {
							a.finish([]as.Report{{Name: "添加终端", Status: as.Failed, Detail: err.Error()}})
						}
					})
				})
			}
		})
		ui.Checkbox(reuse, "复用已打开的目录（需自动化权限）")
	})
	d.Rule()
	address, msg := ui.NewSignal(""), ui.NewSignal("")
	targetApp := ui.NewSignal(0)
	submit := func() {
		target := strings.TrimSpace(address.Peek())
		if !as.IsWeb(target) {
			msg.Set("请输入不含账号密码的 HTTP 或 HTTPS 网址")
			return
		}
		u, _ := url.Parse(target)
		entry := as.Entry{Kind: as.Link, Name: u.Host, Target: target}
		if targetApp.Peek() != 0 {
			entry.Kind, entry.Bundle = as.Browser, as.Chrome
			entry.Tabs = []as.Tab{{URL: target, Title: u.Host}}
			if targetApp.Peek() == 2 {
				entry.Bundle = as.Safari
			}
		}
		if err := a.addEntries(entry); err != nil {
			msg.Set(err.Error())
		}
	}
	ui.Column().Style(s.Gap(10)).Children(func() {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text("网页").Style(d.Strong)
			ui.Spacer()
			ui.Segmented(targetApp, "默认浏览器", "Chrome", "Safari").Label("浏览器")
		})
		ui.TextInput(address).OnSubmit(submit).Label("网页地址").Placeholder("粘贴完整网址").Style(s.Height(32)).Focus()
		ui.Show(func() bool { return targetApp.Get() != 0 }, func() {
			ui.Text("复用已有标签页需要自动化权限。").Style(d.Caption)
		})
		formError(msg)
	})
	a.buttons("添加网页", submit)
}

func canFollow(e as.Entry) bool {
	return e.Anchor != "" || (e.Bundle != "" && e.Frame.W > 0)
}

func (a *app) itemDialog(index int) {
	w := a.here()
	if index < 0 || index >= len(w.Items) {
		return
	}
	e := w.Items[index]
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(e.Name).Style(d.Title, s.MaxLines(2)).Tooltip(e.Name)
		detail := e.Detail()
		if e.Kind == as.Directory || e.Kind == as.File {
			detail = e.Target
		}
		ui.Text(detail).Style(d.Caption, s.MaxLines(3)).Tooltip(detail).Selectable()
		if e.Frame.W > 0 {
			ui.Textf("位置 (%d, %d)  ·  尺寸 %d × %d", e.Frame.X, e.Frame.Y, e.Frame.W, e.Frame.H).Style(d.Caption)
		}
	})
	follow := ui.NewSignal(e.Follow)
	opener := ui.NewSignal(e.Opener)
	if e.Kind == as.Directory || e.Kind == as.File {
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.Text("打开方式").Style(d.Strong, s.FontSize(13))
			ui.Text(func() string {
				if v := opener.Get(); v != "" {
					return filepath.Base(v)
				}
				if e.Bundle != "" {
					return e.Bundle
				}
				return "系统默认"
			}).Style(d.Caption, d.Flex, s.SingleLine(true))
			d.Action("选择应用", nil, false, func() {
				d.Choose(a.win, mygo.OpenDialogOptions{Title: "选择应用程序", DefaultPath: "/Applications"}, func(paths []string) {
					if len(paths) > 0 {
						opener.Set(paths[0])
					}
				})
			})
			d.Action("重置", nil, false, func() { opener.Set("") }).Disabled(func() bool { return opener.Get() == "" })
		})
		if e.Frame.W > 0 {
			ui.Show(func() bool { return opener.Get() != "" }, func() {
				ui.Text("指定应用后不恢复原窗口位置。").Style(d.Caption)
			})
		}
	}
	var selected []*ui.Signal[bool]
	if e.Kind == as.Browser {
		if canFollow(e) {
			ui.Text("取消勾选会移除标签页并关闭窗口跟踪。").Style(d.Caption)
		} else {
			ui.Text("取消勾选可从工作区移除标签页。").Style(d.Caption)
		}
		ui.ScrollView().Style(s.Gap(12), s.MaxHeight(230)).Children(func() {
			for _, tab := range e.Tabs {
				enabled := ui.NewSignal(true)
				selected = append(selected, enabled)
				ui.Row().Style(d.Fixed, s.Gap(7)).Children(func() {
					ui.Checkbox(enabled, "").Label("保留 " + tab.URL)
					ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
						if tab.Title != "" {
							ui.Text(tab.Title).Style(d.Strong, s.SingleLine(true)).Tooltip(tab.Title)
						}
						ui.Text(tab.URL).Style(d.Caption, s.SingleLine(true)).Tooltip(tab.URL).Selectable()
					})
				})
			}
		})
	}
	if canFollow(e) {
		ui.Checkbox(follow, "切出前更新此窗口")
	}
	a.confirm("保存", func() error {
		v := e
		v.Opener = opener.Peek()
		v.Follow = follow.Peek()
		if len(selected) > 0 {
			v.Tabs = nil
			v.Active = 0
			for i, sel := range selected {
				if !sel.Peek() {
					v.Follow = false
					continue
				}
				if i == e.Active {
					v.Active = len(v.Tabs)
				}
				v.Tabs = append(v.Tabs, e.Tabs[i])
			}
		}
		if err := v.Validate(); err != nil {
			return err
		}
		l := a.book.Peek().clone()
		work := &l.Work[a.selected.Peek()]
		work.snapshot(work.Items)
		work.Items[index] = v
		return a.save(l, a.selected.Peek(), "已保存资源设置")
	})
}

func (a *app) access() {
	ui.Text("权限与数据").Style(d.Title)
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
	ui.Column().Style(s.Gap(8)).Children(func() {
		ui.Text("本地存储").Style(d.Strong)
		ui.Text("当前和上一份记录均以明文保存，包含路径、网址、标题、笔记和命令。").Style(d.Caption)
		ui.Text("请勿在命令中填写密钥。每个服务仅在内存中保留最近 96 KiB 日志。").Style(d.Caption)
		ui.Text(a.file).Style(d.Small, s.MaxLines(3), s.Padding(8, 12), s.Background(paper), s.Radius(6)).Tooltip(a.file).Selectable()
	})
	ui.Row().Style(s.Gap(8)).Children(func() {
		d.Action("在访达中显示", d.Folder, false, func() { go exec.Command("/usr/bin/open", filepath.Dir(a.file)).Run() })
		ui.Spacer()
		d.Action("关闭", nil, true, a.close)
	})
}
func (a *app) settings(kind string) {
	go exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?Privacy_"+kind).Run()
}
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

func (a *app) candidates(m *modal) {
	selected := make([]*ui.Signal[bool], len(m.candidates))
	for i := range selected {
		selected[i] = ui.NewSignal(false)
	}
	follow := ui.NewSignal(false)
	count := func() int {
		n := 0
		for _, v := range selected {
			if v.Get() {
				n++
			}
		}
		return n
	}
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Text("采集预览").Style(d.Title)
		ui.Spacer()
		if len(selected) > 0 {
			ui.Text(func() string { return fmt.Sprintf("已选 %d / %d", count(), len(selected)) }).Style(d.Caption)
			ui.Button(func() string {
				if count() == len(selected) {
					return "取消全选"
				}
				return "全选"
			}).Style(quietButton, s.TextColor(purple), s.Width(76)).OnClick(func() {
				on := count() != len(selected)
				for _, v := range selected {
					v.Set(on)
				}
			})
		}
	})
	ui.ScrollView().Style(s.Gap(8), s.MaxHeight(296)).Children(func() {
		for _, r := range m.logs {
			ui.Text(r.Name+" · "+r.Detail).Style(s.TextColor(amber), s.FontSize(12), d.Fixed)
		}
		if len(selected) == 0 {
			ui.Text("此范围没有可添加的内容。").Style(d.Caption)
		}
		for i, e := range m.candidates {
			ui.Column().Style(d.Fixed, s.Gap(6), s.Padding(12), s.Radius(8), s.Background(paper)).Children(func() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Checkbox(selected[i], "").Label("选取 " + e.Name)
					ui.Column().Style(d.Flex, s.Gap(3)).OnClick(func() { selected[i].Set(!selected[i].Peek()) }).Children(func() {
						ui.Text(e.Name).Style(d.Strong, s.SingleLine(true)).Tooltip(e.Name)
						ui.Text(e.Detail()).Style(d.Caption, s.SingleLine(true)).Tooltip(e.Detail())
					})
					tag(e.Label(), d.Muted)
				})
				if len(e.Tabs) > 0 {
					expanded := ui.NewSignal(false)
					ui.Button(func() string {
						if expanded.Get() {
							return "收起网址"
						}
						return "查看网址"
					}).Style(quietButton, s.TextColor(purple), s.Width(68), s.MarginLeft(16), s.Padding(0)).OnClick(func() { expanded.Set(!expanded.Peek()) })
					ui.Show(expanded, func() {
						for _, t := range e.Tabs {
							ui.Text(t.URL).Style(d.Caption, s.MarginLeft(24), s.SingleLine(true)).Tooltip(t.URL).Selectable()
						}
					})
				}
			})
		}
	})
	if len(selected) == 0 {
		a.buttons("重新选择", func() { a.open("capture") })
		return
	}
	ui.Show(func() bool {
		for i, item := range m.candidates {
			if selected[i].Get() && canFollow(item) {
				return true
			}
		}
		return false
	}, func() {
		ui.Checkbox(follow, "切出前更新选中的窗口").Tooltip("仅更新可匹配的窗口，其他窗口保留上次记录")
	})
	a.confirm("添加所选项", func() error {
		l := a.book.Peek().clone()
		w := &l.Work[a.selected.Peek()]
		var chosen []as.Entry
		for i, v := range selected {
			if v.Peek() {
				e := m.candidates[i]
				e.Follow = follow.Peek() && canFollow(e)
				chosen = append(chosen, e)
			}
		}
		if len(chosen) == 0 {
			return fmt.Errorf("请至少选择一项")
		}
		w.snapshot(as.Merge(w.Items, chosen...))
		return a.save(l, a.selected.Peek(), fmt.Sprintf("已保存 %d 项", len(chosen)))
	})
}
