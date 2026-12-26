package main

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	as "github.com/num-scope/deskfold/appstate"
	d "github.com/num-scope/deskfold/internal/desktop"
	svc "github.com/num-scope/deskfold/internal/services"
)

const sidebarWidth = 233

// shortcut 按平台为按键添加 Command 符号或 Ctrl 前缀，用于界面快捷键提示
func shortcut(key string) string {
	if ui.Cmd == ui.Super {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

var (
	purple      = s.Hex("#5056C9")
	lavender    = s.Hex("#E7EAFE")
	paper       = s.Hex("#F6F7FA")
	good        = s.Hex("#16765E")
	amber       = s.Hex("#9C5F20")
	noteIcon    = d.Glyph("M19 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h9l7-7V5a2 2 0 0 0-2-2ZM14 21v-5a2 2 0 0 1 2-2h5M8 8h8M8 12h3")
	quietButton = s.Of(s.Background(s.Transparent), s.BorderWidth(0), s.TextColor(d.Muted), s.Shadow(s.BoxShadow{}), s.Hover(s.Background(paper), s.TextColor(d.Ink)))
	panels      = d.Glyph("M3 4h18v16H3zM3 9h18M9 9v11")
	capture     = d.Glyph("M8 3H3v5M16 3h5v5M3 16v5h5M21 16v5h-5M7 8h10v8H7z")
	browser     = d.Glyph("M2 12a10 10 0 1 0 20 0a10 10 0 1 0-20 0M2 12h20M12 2c-6 4-6 16 0 20 6-4 6-16 0-20Z")
	prompt      = d.Glyph("M3 4h18v16H3zM7 9l3 3-3 3M13 15h4")
	asleep      = d.Glyph("M19 16A9 9 0 0 1 8 4a9 9 0 1 0 11 12Z")
	serviceIcon = d.Glyph("M3 4h18v6H3ZM3 14h18v6H3ZM6 7h2M6 17h2")
	settings    = d.Glyph("M3 6h8m4 0h6M3 17h4m4 0h10M11 3v6h4V3ZM7 14v6h4v-6Z")
)

// tileIcon 以指定的前景色和背景色绘制列表项图标
func tileIcon(icon *ui.SVG, bg, fg s.Color) {
	ui.Box().Style(s.Width(36), s.Height(36), s.Align(s.Center), s.Justify(s.Center), d.Fixed, s.Radius(10), s.Background(bg)).Children(func() {
		ui.Icon(icon).Style(s.Width(19), s.Height(19), s.TextColor(fg))
	})
}

// tag 以指定颜色绘制短标签，标记工作区或服务状态
func tag(text string, col s.Color) {
	ui.Text(text).Style(s.Padding(4, 8), s.Radius(6), d.Small, s.TextColor(col), s.Background(col.Mix(d.White, 0.91)), s.FontWeight(s.Semibold), d.Fixed)
}

// view 构建主窗口并注册状态采样、文件拖放、弹窗和工作区快捷键
func (a *app) view() {
	d.Theme(purple)
	a.poll()
	dragging := ui.NewSignal(false)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(d.White), s.Align(s.Stretch)).OnFileDragOver(dragging.Set).OnFileDrop(a.addPaths).Children(func() {
		a.sidebar()
		ui.Column().Style(d.Flex, s.Padding(24, 28, 16)).Children(func() {
			ui.Dynamic(func() {
				l := a.book.Get()
				a.heading(l, l.Work[a.selected.Get()])
			})
			a.toolbar()
			ui.Dynamic(func() {
				book := a.book.Get()
				w := book.Work[a.selected.Get()]
				switch a.tab.Get() {
				case 0:
					a.resources(w)
				case 1:
					a.processes(book, w)
				case 2:
					a.logs()
				}
			})
		})
	})
	ui.Show(func() bool { return dragging.Get() && a.dialog.Get() == nil && !a.locked() }, func() {
		ui.Overlay(func() {
			ui.Column().IgnoreInput(true).Style(s.Position(s.Absolute), s.Top(14), s.Bottom(14), s.Left(sidebarWidth+14), s.Right(14),
				s.Align(s.Center), s.Justify(s.Center), s.Gap(15), s.Padding(28), s.Background(s.Hex("#F4F6FFEE")),
				s.BorderWidth(2), s.BorderColor(purple), s.Radius(14)).Children(func() {
				ui.Icon(d.Folder).Style(s.Width(44), s.Height(44), s.TextColor(purple))
				ui.Text("松开以添加到「"+a.here().Name+"」").Style(d.Title, s.MaxLines(2))
			})
		})
	})
	ui.DialogFor(&a.dialog, a.modalView)
	ui.Shortcut(ui.Cmd, ui.KeyN, func() {
		if a.dialog.Peek() == nil {
			a.open("new")
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyO, func() {
		if a.dialog.Peek() == nil {
			a.open("add")
		}
	})
	ui.Shortcut(ui.Cmd, ui.KeyEnter, a.enter)
	for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
		ui.Shortcut(ui.Cmd, key, func() { a.jump(i) })
	}
	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		if a.canCapture() && !a.locked() && a.dialog.Peek() == nil {
			a.refresh()
		}
	})
}

// toolbar 根据当前标签页和平台能力选择操作按钮，后台任务执行期间提供停止入口
func (a *app) toolbar() {
	ui.Row().Style(s.Height(52), d.Fixed, s.Gap(8), s.MarginBottom(12), s.BorderWidth(0, 0, 1, 0), s.BorderColor(d.Line)).Children(func() {
		tabs := ui.TabsBase(&a.tab)
		tabs.List.Label("视图").Style(s.Direction(s.Horizontal), s.Gap(24), d.Fixed).Children(func() {
			for _, title := range []string{"工作现场", "本地服务", "操作记录"} {
				tabs.Tab().Label(title).Style(s.Height(51), s.Padding(0), s.Align(s.Center), s.Justify(s.Center),
					s.FontSize(14), s.FontWeight(s.Medium), s.TextColor(d.Muted), s.Hover(s.TextColor(d.Ink)),
					s.BorderWidth(0, 0, 2, 0), s.BorderColor(s.Transparent),
					s.Checked(s.TextColor(purple), s.FontWeight(s.Semibold), s.BorderColor(purple))).Children(func() {
					ui.Text(title)
				})
			}
		})
		ui.Spacer()
		ui.Dynamic(func() {
			if a.locked() {
				ui.ProgressBar(-1.0).Style(s.Width(64))
				ui.Text(&a.busy).Style(d.Caption, s.SingleLine(true), s.MaxWidth(224), s.MinWidth(0), s.Shrink(1)).Tooltip(&a.busy)
				ui.Button("停止后续操作").OnClick(func() {
					if a.cancel != nil {
						a.cancel()
						a.busy.Set("正在停止…")
					}
				})
				return
			}
			book := a.book.Get()
			w := book.Work[a.selected.Get()]
			switch a.tab.Get() {
			case 0:
				if w.Previous != nil {
					d.Tool("恢复上一份现场记录", d.Back, a.rollback)
				}
				if a.canCapture() {
					if w.TrackProject || slices.ContainsFunc(w.Items, func(v as.Entry) bool { return v.Follow }) {
						d.Tool("更新跟踪的窗口", d.Refresh, a.refresh).Tooltip("更新跟踪的窗口  " + shortcut("S"))
					}
					d.Action("采集窗口", capture, false, func() { a.open("capture") })
				}
				d.Action("添加资源", d.Add, false, func() { a.open("add") }).Tooltip("添加文件、应用、网页或终端目录  " + shortcut("O"))
			case 1:
				if len(w.Services) > 0 {
					refs := book.references()
					d.Action("休眠", asleep, false, func() { a.manage("sleep", w.Services) }).Disabled(func() bool {
						states := a.metrics.Get()
						return !slices.ContainsFunc(w.Services, func(id string) bool {
							return states[id].State == svc.Ready && book.Catalog[id].Sleep && refs[id] == 1
						})
					}).Tooltip("仅停止允许休眠的服务。共享服务和仍被依赖的服务会继续运行。")
					d.Action("全部启动", d.Play, false, func() { a.manage("launch", w.Services) }).Disabled(func() bool {
						states := a.metrics.Get()
						return !slices.ContainsFunc(w.Services, func(id string) bool { return !states[id].Live() })
					})
					d.Action("添加服务", d.Add, false, func() { a.open("services") })
				}
			case 2:
				if len(a.report.Get()) > 0 {
					d.Action("清空记录", d.Bin, false, func() { a.report.Set(nil) })
				}
			}
		})
	})
}

// sidebar 列出工作区并区分正在查看与已启用的工作区，同时汇总运行中的服务数量
func (a *app) sidebar() {
	ui.Column().Style(s.Width(sidebarWidth), s.Background(paper), s.Padding(28, 16, 16), d.Fixed, s.Gap(12), s.BorderWidth(0, 1, 0, 0), s.BorderColor(d.Line)).Children(func() {
		ui.Row().Style(s.Padding(0, 4, 0, 8)).Children(func() {
			ui.Text("工作区").Style(d.Strong, s.FontSize(15))
			ui.Spacer()
			d.Tool("新建工作区", d.Add, func() { a.open("new") }).Tooltip("新建工作区  " + shortcut("N")).Disabled(a.locked)
		})
		ui.ScrollView().Style(s.Gap(4), d.Flex).Disabled(a.locked).Children(func() {
			ui.Dynamic(func() {
				l := a.book.Get()
				for i, w := range l.Work {
					selected := func() bool { return a.selected.Get() == i }
					ui.Row().Label("查看 "+w.Name).OnClick(func() { a.pick(i) }).Style(s.MinHeight(44), d.Fixed, s.Gap(12), s.Padding(10, 8), s.Radius(8), s.Hover(s.Background(s.Hex("#ECEEF3"))), s.When(selected, s.Background(lavender))).Children(func() {
						ico := panels
						if w.Project != "" {
							ico = prompt
						}
						ui.Icon(ico).Style(s.TextColor(d.Muted), s.Width(18), s.Height(18), s.When(selected, s.TextColor(purple)))
						ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
							ui.Text(w.Name).Style(d.Strong, s.SingleLine(true), s.When(selected, s.TextColor(purple))).Tooltip(w.Name)
							var detail []string
							if len(w.Items) > 0 {
								detail = append(detail, fmt.Sprintf("%d 项资源", len(w.Items)))
							}
							if len(w.Services) > 0 {
								detail = append(detail, fmt.Sprintf("%d 个服务", len(w.Services)))
							}
							if len(detail) > 0 {
								ui.Text(strings.Join(detail, " · ")).Style(d.Caption, s.SingleLine(true))
							}
						})
						if l.Active == w.ID {
							d.Dot(good, 7)
						} else if len(w.Items)+len(w.Services) > 0 || w.Note != "" {
							title := "直接进入 " + w.Name
							if i < 9 {
								title += "  " + shortcut(fmt.Sprint(i+1))
							}
							d.Tool(title, d.Play, func() { a.jump(i) }).Style(s.Width(23), s.TextColor(purple))
						}
					})
				}
			})
		})
		d.Rule()
		sideLink := s.Of(s.MinHeight(40), s.Padding(8), s.Gap(12), s.Radius(8), s.TextColor(d.Muted), s.Hover(s.Background(s.Hex("#EDEFF6"))), d.Fixed)
		ui.Column().Style(s.Gap(4), d.Fixed).Children(func() {
			ui.ButtonBase().Label("查看所有服务").Style(sideLink).OnClick(func() { a.open("all") }).Disabled(a.locked).Children(func() {
				ui.Icon(serviceIcon).Style(s.Width(18), s.Height(18))
				ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
					ui.Text("全部服务").Style(s.FontSize(13))
					ui.Dynamic(func() {
						n, rss := 0, 0
						for _, st := range a.metrics.Get() {
							if st.Live() {
								n++
								rss += st.RSS
							}
						}
						if n > 0 {
							ui.Textf("%d 个运行中 · %.1f MB", n, float64(rss)/1024).Style(d.Caption, s.SingleLine(true))
						}
					})
				})
				ui.Icon(d.Next).Style(s.Width(14), s.Height(14))
			})
			ui.ButtonBase().Label("权限与数据说明").Style(sideLink).OnClick(func() { a.open("access") }).Disabled(a.locked).Children(func() {
				ui.Icon(shield).Style(s.Width(18), s.Height(18))
				ui.Text("权限与数据").Style(s.FontSize(13), d.Flex)
				ui.Icon(d.Next).Style(s.Width(14), s.Height(14))
			})
		})
	})
}

// heading 展示所选工作区的项目目录、使用时间和接续笔记，根据启用状态提供进入或切换操作
func (a *app) heading(l *library, w workspace) {
	editNote := func() { a.open("note") }
	ui.Row().Style(s.Gap(12), d.Fixed, s.MarginBottom(12)).Children(func() {
		ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.Text(w.Name).Style(d.Title, s.FontSize(24), s.SingleLine(true), s.MinWidth(0), s.Shrink(1)).Tooltip(w.Name)
				if l.Active == w.ID {
					tag("当前", good)
				}
				d.Tool("工作区设置", settings, func() { a.open("edit") }).Disabled(a.locked)
			})
			if w.Project != "" || !w.LastUsed.IsZero() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					if w.Project != "" {
						ui.Icon(d.Folder).Style(s.Width(14), s.Height(14), s.TextColor(d.Muted), d.Fixed)
						ui.Text(w.Project).Style(d.Caption, s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(w.Project)
					}
					if !w.LastUsed.IsZero() {
						if w.Project != "" {
							d.Dot(d.Line, 3)
						}
						ui.Text("上次打开  "+w.LastUsed.Format("1 月 2 日 15:04")).Style(d.Caption, d.Fixed)
					}
				})
			}
		})
		if w.Note == "" {
			d.Action("接续笔记", noteIcon, false, editNote).Style(quietButton, s.Height(36)).Tooltip("记下下一步").Disabled(a.locked)
		}
		if len(w.Items)+len(w.Services) > 0 || w.Note != "" {
			label := "切换到这里"
			if l.Active == w.ID {
				label = "恢复现场"
			} else if l.Active == "" {
				label = "进入工作区"
			}
			d.Action(label, d.Play, true, a.enter).Style(s.Height(36), s.Padding(0, 15)).Disabled(a.locked).
				Tooltip("打开资源和已授权的服务，保留其他窗口  " + shortcut("↵"))
		}
	})
	if w.Note != "" {
		ui.ButtonBase().Label("接续笔记").OnClick(editNote).Disabled(a.locked).
			Style(d.Fixed, s.Margin(4, 0, 8), s.Padding(12), s.Radius(8), s.Gap(12),
				s.Background(s.Hex("#F5F6FF")), s.Hover(s.Background(lavender))).Children(func() {
			ui.Icon(noteIcon).Style(s.TextColor(purple), s.Width(17), s.Height(17))
			ui.Text(w.Note).Style(s.FontSize(13), s.TextColor(d.Ink), s.MaxLines(2), d.Flex)
			ui.Icon(d.Edit).Style(s.TextColor(d.Muted), s.Width(15), s.Height(15))
		})
	}
}

// resourceIcon 按资源类型选择图标与配色，方便区分本地文件、终端、网页和应用
func resourceIcon(kind as.Kind) {
	switch kind {
	case as.Directory:
		tileIcon(d.Folder, s.Hex("#FFF3D9"), amber)
	case as.Terminal:
		tileIcon(prompt, s.Hex("#E1F4EF"), good)
	case as.Link, as.Browser:
		tileIcon(browser, lavender, purple)
	case as.Application, as.Window:
		tileIcon(panels, s.Hex("#F4EAFD"), s.Hex("#7C50AD"))
	default:
		tileIcon(d.File, s.Hex("#E9F2FF"), s.Hex("#356EB5"))
	}
}

// resources 展示现场资源及跟踪状态，工作区尚无资源时提供导入和项目设置入口
func (a *app) resources(w workspace) {
	if len(w.Items) == 0 {
		ui.Column().Style(d.Flex, s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.PaddingBottom(40)).Children(func() {
			ui.Image(workspaceArt).Style(s.Width(176), s.Height(112))
			ui.Text("拖入文件或文件夹").Style(d.Title)
			ui.Row().Style(s.Gap(8), s.PaddingTop(8)).Children(func() {
				d.Action("选择文件夹", d.Folder, true, func() { a.pickFiles(true) }).Disabled(a.locked)
				if w.Project == "" {
					d.Action("绑定开发项目", prompt, false, a.bindProject).Disabled(a.locked).Tooltip("添加项目目录，不运行命令")
				} else {
					d.Action("项目设置", settings, false, func() { a.open("edit") }).Disabled(a.locked)
				}
			})
		})
		return
	}
	ui.ScrollView().Style(d.Flex, s.Gap(4)).Children(func() {
		for i, e := range w.Items {
			settings := func() { a.dialog.Set(&modal{kind: "item", entry: i}) }
			menu := func(m *ui.Menu) {
				m.Item("打开").Disabled(a.locked()).OnClick(func() { a.reopen(i) })
				m.Item("资源设置…").Disabled(a.locked()).OnClick(settings)
				m.Separator()
				m.Item("从工作区移除").Danger().Disabled(a.locked()).OnClick(func() { a.removeItem(i) })
			}
			ui.Row().ContextMenu(menu).Style(s.Height(64), d.Fixed, s.Radius(8), s.Hover(s.Background(paper)), s.Padding(8), s.Gap(8)).Children(func() {
				ui.ButtonBase().Style(d.Flex, s.Gap(12)).Label("详情 " + e.Name).OnClick(settings).Disabled(a.locked).Children(func() {
					resourceIcon(e.Kind)
					ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
						ui.Text(e.Name).Style(d.Strong, s.SingleLine(true)).Tooltip(e.Name)
						ui.Text(e.Detail()).Style(d.Caption, s.SingleLine(true)).Tooltip(e.Detail())
					})
				})
				if e.Follow {
					tag("切出前更新", good)
				}
				ui.Text(e.Label()).Style(d.Caption, s.Width(52), s.MarginLeft(12), d.Fixed)
				d.Tool("打开 "+e.Name, d.Arrow, func() { a.reopen(i) }).Disabled(a.locked)
				ui.ButtonBase().Style(s.Width(28), s.Height(28), s.Radius(7), s.TextColor(d.Muted), s.Hover(s.Background(d.Line))).
					Label("更多操作 " + e.Name).Tooltip("更多操作").Menu(menu).Disabled(a.locked).Children(func() {
					ui.Icon(more).Style(s.Width(18), s.Height(18))
				})
			})
		}
	})
}

// removeItem 从工作区移除单个资源引用并保存上一份列表，保留磁盘上的原件
func (a *app) removeItem(index int) {
	l := a.book.Peek().clone()
	i := a.selected.Peek()
	w := &l.Work[i]
	w.snapshot(slices.Delete(slices.Clone(w.Items), index, index+1))
	if err := a.save(l, i, ""); err != nil {
		a.finish([]as.Report{{Name: "移除资源", Status: as.Failed, Detail: err.Error()}})
		return
	}
	// 撤销只适用于刚保存的这份工作区数据，避免旧提示回退用户后续的编辑
	saved := a.book.Peek()
	ui.Current().AddToast(ui.Toast{ID: "deskfold", Title: "已从工作区移除", Action: "撤销", OnAction: func() {
		if a.book.Peek() == saved && a.selected.Peek() == i && a.dialog.Peek() == nil && a.cancel == nil {
			a.rollback()
		}
	}})
}

// rollback 交换当前和上一份资源列表并保存，仅恢复记录，不启动应用或服务
func (a *app) rollback() {
	l := a.book.Peek().clone()
	w := &l.Work[a.selected.Peek()]
	w.Items, w.Previous = w.Previous, w.Items
	if err := a.save(l, a.selected.Peek(), "已恢复上一份现场记录"); err != nil {
		a.finish([]as.Report{{Name: "恢复现场记录", Status: as.Failed, Detail: err.Error()}})
	}
}

// logs 展示最近一次批量操作的逐项结果和说明，按结果状态区分需检查的项目
func (a *app) logs() {
	rows := a.report.Get()
	if len(rows) == 0 {
		ui.Column().Style(d.Flex, s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.PaddingBottom(40)).Children(func() {
			ui.Icon(history).Style(s.Width(40), s.Height(40), s.TextColor(purple))
			ui.Text("暂无操作记录").Style(d.Title)
		})
		return
	}
	ui.ScrollView().Style(d.Flex, s.Gap(12)).Children(func() {
		for _, r := range rows {
			ui.Row().Style(s.Gap(12), s.Padding(8), d.Fixed).Children(func() {
				col := good
				switch r.Status {
				case as.Failed:
					col = d.Error
				case as.Partial, as.Skipped, as.Canceled:
					col = amber
				}
				ui.Row().Style(s.Width(64), d.Fixed).Children(func() { tag(string(r.Status), col) })
				ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
					ui.Text(r.Name).Style(d.Strong, s.SingleLine(true)).Tooltip(r.Name)
					if r.Detail != "" {
						ui.Text(r.Detail).Style(d.Caption).Selectable()
					}
				})
			})
		}
	})
}

// processes 展示工作区关联服务的运行状态、依赖和共享关系，按就绪状态提供启停、日志及端口入口
func (a *app) processes(l *library, w workspace) {
	if len(w.Services) == 0 {
		ui.Column().Style(d.Flex, s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.PaddingBottom(40)).Children(func() {
			ui.Icon(serviceIcon).Style(s.Width(40), s.Height(40), s.TextColor(purple))
			ui.Text("暂无本地服务").Style(d.Title)
			d.Action("添加服务", d.Add, true, func() { a.open("services") }).Style(s.MarginTop(8)).Disabled(a.locked)
		})
		return
	}
	references := l.references()
	ui.ScrollView().Style(d.Flex, s.Gap(12)).Children(func() {
		for _, id := range w.Services {
			spec := l.Catalog[id]
			ui.Column().Style(d.Surface, s.Padding(16), s.Gap(12), d.Fixed).Children(func() {
				ui.Row().Style(s.Gap(8)).Children(func() {
					tileIcon(prompt, lavender, purple)
					ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
						ui.Text(spec.Name).Style(d.Strong, s.SingleLine(true))
						ui.Text(spec.Dir).Style(d.Caption, s.SingleLine(true)).Tooltip(spec.Dir)
					})
					ui.Dynamic(func() {
						status := a.metrics.Get()[id]
						if status.State == "" {
							status.State = svc.Idle
						}
						col := d.Muted
						if status.Live() {
							col = good
						}
						if status.State == svc.Pending || status.State == svc.Fault {
							col = d.Error
						}
						tag(string(status.State), col)
						if status.State == svc.Ready && spec.Port > 0 {
							url := fmt.Sprintf("http://localhost:%d", spec.Port)
							d.Tool("打开 "+url, d.Arrow, func() { a.openServiceURL(url) }).Disabled(a.locked)
						}
						if status.Live() {
							d.Action("停止", d.Stop, false, func() { a.dialog.Set(&modal{kind: "stop", id: id}) }).Disabled(a.locked)
						} else {
							d.Action("启动", d.Play, false, func() { a.manage("launch", []string{id}) }).Disabled(a.locked)
						}
					})
					d.Tool("日志 "+spec.Name, d.File, func() { a.dialog.Set(&modal{kind: "log", id: id}) }).Disabled(a.locked)
					d.Tool("设置 "+spec.Name, settings, func() { a.dialog.Set(&modal{kind: "service", spec: spec}) }).Disabled(a.locked)
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					line := "手动启动"
					if spec.Auto {
						line = "进入时启动"
					}
					if references[id] > 1 {
						line += " · 共享"
					} else if spec.Sleep {
						line += " · 允许休眠"
					} else {
						line += " · 不休眠"
					}
					if spec.After != "" {
						line += " · 依赖 " + l.Catalog[spec.After].Name
					}
					ui.Text(line).Style(d.Caption, s.SingleLine(true), d.Flex)
					ui.Text(func() string {
						st := a.metrics.Get()[id]
						if st.Message != "" {
							return st.Message
						}
						if !st.Live() {
							if spec.Port > 0 {
								return fmt.Sprintf("端口 %d", spec.Port)
							}
							return ""
						}
						ports := ""
						if len(st.Ports) > 0 {
							ports = " · 端口 " + strings.Trim(fmt.Sprint(st.Ports), "[]")
						}
						return fmt.Sprintf("PID %d · %.1f MB · %.1f%% CPU%s", st.PID, float64(st.RSS)/1024, st.CPU, ports)
					}).Style(d.Caption, s.MaxWidth(310), s.SingleLine(true))
				})
			})
		}
	})
}
