package main

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/deskfold/internal/desktop"
	svc "github.com/num-scope/deskfold/internal/services"
)

// serviceIDs 按服务名称对服务编号排序，重名时按编号稳定区分，避免列表顺序随映射遍历变化
func serviceIDs(book *library) []string {
	return slices.SortedFunc(maps.Keys(book.Catalog), func(a, b string) int {
		if n := cmp.Compare(book.Catalog[a].Name, book.Catalog[b].Name); n != 0 {
			return n
		}
		return cmp.Compare(a, b)
	})
}

// servicePicker 异步查找项目启动命令并列出可关联的已有服务，复用已有服务时同时关联其前置依赖
func (a *app) servicePicker(root string) {
	w := a.here()
	book := a.book.Peek()
	if root == "" {
		root = w.Project
	}
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text("添加服务").Style(d.Title)
		ui.Text("从项目目录识别启动命令，保存时不会运行。").Style(d.Caption)
	})
	ui.Row().Style(s.Gap(8)).Children(func() {
		d.Action("选择项目目录", d.Folder, true, func() {
			d.Choose(a.win, mygo.OpenDialogOptions{Title: "识别项目服务", Directory: true}, func(paths []string) {
				if len(paths) > 0 && a.dialog.Peek() != nil {
					a.dialog.Set(&modal{kind: "services", id: paths[0]})
				}
			})
		})
		d.Action("手动配置", d.Add, false, func() { a.dialog.Set(&modal{kind: "service", spec: svc.Spec{Dir: root}}) })
		ui.Spacer()
		d.Action("关闭", nil, false, a.close)
	})
	if root == "" && len(book.Catalog) == len(w.Services) {
		return
	}
	msg := ui.NewSignal("")
	ui.ScrollView().Style(s.MaxHeight(340), s.Gap(12)).Children(func() {
		if root != "" {
			ui.Text(root).Style(d.Caption, s.SingleLine(true)).Tooltip(root)
			suggestions := ui.NewSignalFunc[[]svc.Spec](nil, nil)
			c := ui.Current()
			go func() {
				options := svc.Discover(root)
				// nil 留给加载状态，识别完成但没有建议时用空切片表示
				if options == nil {
					options = []svc.Spec{}
				}
				c.Post(func() { suggestions.Set(options) })
			}()
			ui.Dynamic(func() {
				options := suggestions.Get()
				if options == nil {
					ui.Text("正在识别启动命令…").Style(d.Caption)
					return
				}
				if len(options) == 0 {
					ui.Text("未找到启动命令，可手动配置。").Style(d.Caption)
				}
				for _, spec := range options {
					optionRow(spec, "检查配置", func() { a.dialog.Set(&modal{kind: "service", spec: spec}) })
				}
			})
		}
		shared := false
		for _, id := range serviceIDs(book) {
			if slices.Contains(w.Services, id) {
				continue
			}
			if !shared {
				shared = true
				ui.Text("关联已有服务时会一并关联前置服务，并共用启动设置。").Style(d.Caption)
			}
			spec := book.Catalog[id]
			optionRow(spec, "关联", func() {
				l := book.clone()
				ids, err := l.Catalog.Order([]string{id})
				if err == nil {
					work := &l.Work[a.selected.Peek()]
					for _, sid := range ids {
						if !slices.Contains(work.Services, sid) {
							work.Services = append(work.Services, sid)
						}
					}
					err = a.save(l, a.selected.Peek(), "已关联服务")
				}
				if err != nil {
					msg.Set(err.Error())
				}
			})
		}
	})
	formError(msg)
}

// optionRow 显示服务名称、命令和自动启动标记，将检查或关联操作交给调用方
func optionRow(spec svc.Spec, verb string, fn func()) {
	ui.Row().Style(d.Surface, d.Fixed, s.Gap(12), s.Padding(12)).Children(func() {
		tileIcon(prompt, lavender, purple)
		ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
			ui.Text(spec.Name).Style(d.Strong, s.SingleLine(true)).Tooltip(spec.Dir)
			text := spec.Command
			if spec.Auto {
				text = "自启 · " + text
			}
			ui.Text(text).Style(d.Caption, s.SingleLine(true)).Tooltip(text)
		})
		d.Action(verb, nil, false, fn)
	})
}

// storeService 校验并保存服务配置，禁止编辑运行中的服务，拒绝重复添加同一目录下的相同命令
func (a *app) storeService(v svc.Spec) error {
	l := a.book.Peek().clone()
	i := a.selected.Peek()
	v.Name = strings.TrimSpace(v.Name)
	v.Command = strings.TrimSpace(v.Command)
	v.Dir = strings.TrimSpace(v.Dir)
	if v.Name == "" {
		return fmt.Errorf("请输入服务名称")
	}
	if !filepath.IsAbs(v.Dir) {
		return fmt.Errorf("请选择工作目录或输入完整路径")
	}
	if v.Command == "" {
		return fmt.Errorf("请输入启动命令")
	}
	v.Dir = filepath.Clean(v.Dir)
	if v.ID == "" {
		v.ID = key()
		l.Work[i].Services = append(l.Work[i].Services, v.ID)
	} else if a.procs.Status(v.ID).Live() {
		return fmt.Errorf("服务运行中，请先停止再编辑")
	}
	if err := v.Validate(); err != nil {
		return err
	}
	for _, other := range l.Catalog {
		if other.ID == v.ID {
			continue
		}
		if other.Dir == v.Dir && other.Command == v.Command {
			return fmt.Errorf("相同命令和目录已存在，请直接关联「%s」", other.Name)
		}
	}
	l.Catalog[v.ID] = v
	return a.save(l, i, "已保存服务")
}

// serviceEditor 编辑前台命令、端口、前置服务和启停策略，开启休眠时同步开启自动启动
func (a *app) serviceEditor(v svc.Spec) {
	book := a.book.Peek()
	name, dir, command := ui.NewSignal(v.Name), ui.NewSignal(v.Dir), ui.NewSignal(v.Command)
	portText := ""
	if v.Port != 0 {
		portText = strconv.Itoa(v.Port)
	}
	port, auto, sleep := ui.NewSignal(portText), ui.NewSignal(v.Auto), ui.NewSignal(v.Sleep)
	labels := []string{"无前置服务"}
	ids := map[string]string{}
	dep := labels[0]
	for _, id := range a.here().Services {
		if id == v.ID {
			continue
		}
		label := fmt.Sprintf("%d. %s", len(labels), book.Catalog[id].Name)
		labels = append(labels, label)
		ids[label] = id
		if id == v.After {
			dep = label
		}
	}
	after := ui.NewSignal(dep)
	msg := ui.NewSignal("")
	save := func() {
		spec := svc.Spec{ID: v.ID, Name: name.Peek(), Dir: dir.Peek(), Command: command.Peek(), After: ids[after.Peek()], Auto: auto.Peek(), Sleep: sleep.Peek()}
		if s := strings.TrimSpace(port.Peek()); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 || n > 65535 {
				msg.Set("端口请留空或填写 1 至 65535 之间的数字")
				return
			}
			spec.Port = n
		}
		if err := a.storeService(spec); err != nil {
			msg.Set(err.Error())
		}
	}
	ui.Row().Style(s.Gap(8)).Children(func() {
		ui.Text("服务配置").Style(d.Title)
		if n := book.references()[v.ID]; n > 1 {
			tag(fmt.Sprintf("%d 个工作区共用", n), amber)
		}
		if a.procs.Status(v.ID).Live() {
			tag("停止后才可保存", amber)
		}
	})
	ui.Row().Style(s.Gap(12)).Children(func() {
		formField("服务名称", func() {
			ui.TextInput(name).Label("输入服务名称").Placeholder("1–60 个字符").Style(s.Height(32)).Focus()
		}).Style(d.Flex)
		formField("检查端口（可选）", func() {
			ui.TextInput(port).Label("端口").Placeholder("1–65535").Style(s.Height(32))
		}).Style(s.Width(136), d.Fixed)
	})
	formField("工作目录", func() {
		a.folderInput(dir, "工作目录")
	})
	formField("启动命令", func() {
		ui.TextInput(command).Label("输入启动命令").Placeholder("如 pnpm run dev").Style(s.Height(32))
		ui.Text("用 " + svc.Shell + " 执行。仅填写可信的前台命令，勿包含密码或令牌。").Style(d.Caption)
	})
	if len(labels) > 1 {
		ui.Row().Style(s.Gap(12)).Children(func() {
			ui.Text("前置服务").Style(d.Strong, s.FontSize(13))
			ui.Select(after, labels).Label("前置服务").Style(d.Flex, s.Height(32)).Tooltip("等待所选服务就绪后再启动")
		})
	}
	ui.Column().Style(s.Gap(10)).Children(func() {
		ui.Checkbox(auto, "进入工作区时自动启动").OnChange(func() {
			if !auto.Peek() {
				sleep.Set(false)
			}
		})
		ui.Checkbox(sleep, "切出时休眠，切回时重启").OnChange(func() {
			if sleep.Peek() {
				auto.Set(true)
			}
		})
		ui.Show(sleep.Get, func() {
			ui.Text("休眠会停止进程，内存状态不保留。共享或仍被依赖的服务会继续运行。").Style(d.Caption, s.MarginLeft(24))
		})
	})
	formError(msg)
	ui.Row().Style(s.Gap(8)).Children(func() {
		if v.ID != "" {
			d.Action("移除关联", nil, false, func() {
				a.dialog.Set(&modal{kind: "detach", id: v.ID})
			}).Style(s.TextColor(d.Error))
		}
		ui.Spacer()
		d.Action("取消", nil, false, a.close)
		d.Action("保存", nil, true, save)
	})
}

// allServices 按服务汇总所有关联工作区和实时运行状态，允许用户跨工作区管理同一服务
func (a *app) allServices() {
	book := a.book.Peek()
	ui.Text("全部服务").Style(d.Title)
	if len(book.Catalog) == 0 {
		ui.Text("暂无服务。新服务将添加到「" + a.here().Name + "」。").Style(d.Caption)
		a.buttons("添加服务", func() {
			a.tab.Set(1)
			a.open("services")
		})
		return
	}
	ui.ScrollView().Style(s.MaxHeight(360), s.Gap(12)).Children(func() {
		for _, id := range serviceIDs(book) {
			v := book.Catalog[id]
			var names []string
			for _, w := range book.Work {
				if slices.Contains(w.Services, id) {
					names = append(names, w.Name)
				}
			}
			ui.Row().Style(d.Fixed, s.Gap(8)).Children(func() {
				ui.Column().Style(d.Flex, s.Gap(4)).Children(func() {
					ui.Text(v.Name).Style(d.Strong, s.SingleLine(true)).Tooltip(v.Dir)
					line := strings.Join(names, " · ")
					ui.Text(line).Style(d.Caption, s.SingleLine(true)).Tooltip(line)
				})
				ui.Dynamic(func() {
					st := a.metrics.Get()[id]
					if st.State == "" {
						st.State = svc.Idle
					}
					if st.Live() {
						tag(fmt.Sprintf("%s · %.1f MB", st.State, float64(st.RSS)/1024), good)
						d.Action("停止", d.Stop, false, func() { a.dialog.Set(&modal{kind: "stop", id: id}) })
					} else {
						tag(string(st.State), d.Muted)
						d.Action("启动", d.Play, false, func() { a.manage("launch", []string{id}) })
					}
				})
				d.Tool("日志 "+v.Name, d.File, func() { a.dialog.Set(&modal{kind: "log", id: id}) })
			})
		}
	})
	ui.Row().Children(func() { ui.Spacer(); d.Action("关闭", nil, false, a.close) })
}

// serviceLog 展示命令和最近的进程输出，手动刷新日志快照，复制时以当前显示内容为准
func (a *app) serviceLog(id string) {
	v := a.book.Peek().Catalog[id]
	ui.Column().Style(s.Gap(6)).Children(func() {
		ui.Text(v.Name).Style(d.Title, s.SingleLine(true)).Tooltip(v.Name)
		ui.Text(v.Command).Style(d.Caption, s.MaxLines(2)).Selectable()
	})
	lines := ui.NewSignal(a.procs.Logs(id))
	formField("进程输出（最近 96 KiB）", func() {
		ui.TextArea(lines).ReadOnly(true).Placeholder("暂无输出").Style(s.Height(288), s.FontSize(12))
	})
	status := ui.NewSignal("")
	ui.Row().Style(s.Gap(8)).Children(func() {
		d.Action("刷新", d.Refresh, false, func() { lines.Set(a.procs.Logs(id)); status.Set("") })
		d.Action("复制", nil, false, func() { mygo.Clipboard.WriteText(lines.Peek()); status.Set("已复制") }).Disabled(func() bool { return lines.Get() == "" })
		ui.Text(status).Style(d.Small)
		ui.Spacer()
		d.Action("关闭", nil, false, a.close)
	})
}
