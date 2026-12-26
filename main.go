// Package main 实现 Deskfold 桌面应用，协调工作区切换、现场恢复和本地服务的启停
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	as "github.com/num-scope/deskfold/appstate"
	d "github.com/num-scope/deskfold/internal/desktop"
	svc "github.com/num-scope/deskfold/internal/services"
)

// modal 携带弹窗类型及其上下文，采集结果与诊断信息在用户确认前保留在弹窗中
type modal struct {
	kind, id   string
	entry      int
	spec       svc.Spec
	candidates []as.Entry
	logs       []as.Report
}

// app 连接界面、工作区数据、平台适配器和当前实例管理的服务
type app struct {
	win           *mygo.Window
	file          string
	backend       as.Backend
	procs         *svc.Manager
	book          ui.Signal[*library]
	selected, tab ui.Signal[int]
	report        ui.Signal[[]as.Report]
	dialog        ui.Signal[*modal]
	busy          ui.Signal[string]
	metrics       ui.Signal[map[string]svc.Status]
	cancel        context.CancelFunc
}

// start 加载本地工作区并选中上次启用的工作区，启动时不会自动恢复资源或运行服务
func start(file string) (*app, error) {
	l, err := readLibrary(file)
	if err != nil {
		return nil, err
	}
	a := &app{file: file, backend: as.Native{}, procs: svc.New()}
	a.book.Set(&l)
	a.selected.Set(max(0, l.find(l.Active)))
	return a, nil
}

// main 启动单实例窗口，关闭时先处理未完成的任务和仍在运行的服务
func main() {
	mygo.App.SetName("Deskfold")
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	dir, err := d.Support("Deskfold")
	if err != nil {
		log.Fatal(err)
	}
	a, err := start(filepath.Join(dir, "workspaces.json"))
	mygo.App.WhenReady(func() {
		if err != nil {
			go func() { mygo.Dialog.Error("无法载入工作区，原件未改动", err.Error()); mygo.App.Quit() }()
			return
		}
		a.win = mygo.NewWindow(mygo.WindowOptions{Title: "Deskfold", Width: 1180, Height: 770, MinWidth: 990, MinHeight: 655, StateKey: "main", Content: ui.View(a.view)})
		a.win.OnClose(func(e *mygo.CloseEvent) {
			if a.cancel != nil {
				e.PreventDefault()
				a.cancel()
				a.win.Update(func() { a.busy.Set("正在停止，请稍后退出") })
				return
			}
			if a.procs.Live() {
				e.PreventDefault()
				a.win.Update(func() { a.open("quit") })
			}
		})
		mygo.App.OnSecondInstance(func(_ []string, _ string) { a.win.Show(); a.win.Focus() })
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// pick 在侧栏选中指定工作区并切回工作现场页，保留当前运行中的工作区
func (a *app) pick(i int) {
	ui.Current().CloseToast("deskfold")
	a.selected.Set(i)
	a.tab.Set(0)
}

// jump 检查目标索引和界面状态，再选中工作区并执行切换
func (a *app) jump(i int) {
	if a.cancel != nil || a.dialog.Peek() != nil || i < 0 || i >= len(a.book.Peek().Work) {
		return
	}
	a.pick(i)
	a.enter()
}

// here 取得侧栏当前选中的工作区，供事件回调读取而不订阅后续更新
func (a *app) here() workspace { return a.book.Peek().Work[a.selected.Peek()] }

// open 在没有后台任务运行时打开指定类型的弹窗
func (a *app) open(kind string) {
	if a.busy.Peek() == "" {
		a.dialog.Set(&modal{kind: kind})
	}
}

// close 清除当前弹窗状态，关闭弹窗并释放其临时视图
func (a *app) close() { a.dialog.Set(nil) }

// locked 订阅任务状态，供界面在执行操作时禁用冲突的控件
func (a *app) locked() bool { return a.busy.Get() != "" }

// notify 显示非空操作提示，连续触发时用新消息替换上一条
func notify(text string) {
	if text != "" {
		ui.Current().AddToast(ui.Toast{ID: "deskfold", Title: text, Timeout: 2400 * time.Millisecond})
	}
}

// save 先保存工作区数据，再清理失去关联的服务记录并更新视图
//
// 写入失败时保留原有界面和编辑内容，方便用户修正后重试
func (a *app) save(l library, idx int, note string) error {
	if a.cancel != nil {
		return fmt.Errorf("当前操作尚未完成")
	}
	if err := l.save(a.file); err != nil {
		switch {
		case errors.Is(err, os.ErrPermission):
			return fmt.Errorf("无法写入工作区，请检查存储目录的访问权限")
		case errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("找不到存储目录，请在「权限与数据」中检查存储位置")
		}
		return err
	}
	for id := range a.book.Peek().Catalog {
		if _, ok := l.Catalog[id]; !ok {
			a.procs.Forget(id)
		}
	}
	a.book.Set(&l)
	if a.selected.Peek() != idx {
		a.pick(idx)
	}
	a.close()
	notify(note)
	return nil
}

// addEntries 合并当前工作区的资源并保留上一次列表，保存成功后切回工作现场页
func (a *app) addEntries(entries ...as.Entry) error {
	if a.cancel != nil {
		return fmt.Errorf("当前操作尚未完成")
	}
	l := a.book.Peek().clone()
	w := &l.Work[a.selected.Peek()]
	w.snapshot(as.Merge(w.Items, entries...))
	if err := a.save(l, a.selected.Peek(), "已更新工作现场"); err != nil {
		return err
	}
	a.tab.Set(0)
	return nil
}

// addPaths 逐项检查选取或拖入的路径，统一保存有效项并单独报告无法添加的路径
func (a *app) addPaths(paths []string) {
	if a.cancel != nil || a.dialog.Peek() != nil {
		return
	}
	var items []as.Entry
	var failed []as.Report
	for _, path := range paths {
		e, err := entryFor(path)
		if err != nil {
			failed = append(failed, as.Report{Name: filepath.Base(path), Status: as.Failed, Detail: err.Error()})
			continue
		}
		items = append(items, e)
	}
	if len(items) > 0 {
		if err := a.addEntries(items...); err != nil {
			failed = append(failed, as.Report{Name: "保存工作区", Status: as.Failed, Detail: err.Error()})
		}
	}
	if len(failed) > 0 {
		a.finish(failed)
	}
}

// pickFiles 调用系统选择器批量选取文件或文件夹，将结果交给与拖放相同的处理流程
func (a *app) pickFiles(folder bool) {
	a.close()
	d.Choose(a.win, mygo.OpenDialogOptions{Title: "添加现场资源", Directory: folder, Multiple: true}, a.addPaths)
}

// bindProject 为发起选择的工作区绑定项目目录，选择器返回时若工作区已切换则丢弃结果
func (a *app) bindProject() {
	id := a.here().ID
	d.Choose(a.win, mygo.OpenDialogOptions{Title: "选择项目目录", Directory: true}, func(paths []string) {
		w := a.here()
		if len(paths) == 0 || w.ID != id || a.dialog.Peek() != nil || a.cancel != nil {
			return
		}
		if err := a.storeWorkspace(w.Name, w.Note, paths[0], false, w.TrackProject); err != nil {
			a.finish([]as.Report{{Name: "绑定开发项目", Status: as.Failed, Detail: err.Error()}})
		}
	})
}

// finish 发布操作报告与最新服务状态，遇到失败、部分完成或取消时切到操作记录页
func (a *app) finish(rows []as.Report) {
	a.report.Set(rows)
	a.metrics.Set(a.procs.All())
	problems := 0
	for _, v := range rows {
		if v.Status == as.Failed || v.Status == as.Partial || v.Status == as.Canceled {
			problems++
		}
	}
	if problems > 0 {
		notify(fmt.Sprintf("%d 项需要检查", problems))
		a.tab.Set(2)
	} else if len(rows) > 0 {
		notify(fmt.Sprintf("已处理 %d 项", len(rows)))
	} else {
		notify("无需操作")
	}
}

// saveResults 保存后台任务产生的工作区快照，将写入错误追加到同一份操作报告
func (a *app) saveResults(l library, i int, rows []as.Report) {
	if err := a.save(l, i, ""); err != nil {
		rows = append(rows, as.Report{Name: "保存工作区", Status: as.Failed, Detail: err.Error()})
	}
	a.finish(rows)
}

// begin 串行调度可取消的后台任务，run 在后台执行并返回一个在 UI 线程调用的收尾函数
//
// 取消后仍执行收尾函数，由任务决定如何保留已完成的操作
func (a *app) begin(label string, run func(context.Context) func()) {
	if a.cancel != nil {
		return
	}
	c := ui.Current()
	a.close()
	c.CloseToast("deskfold")
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.busy.Set(label)
	go func() {
		done := run(ctx)
		c.Post(func() {
			stopped := ctx.Err() != nil
			defer cancel()
			// 先解除任务锁，收尾函数才能通过 save 发布结果
			a.cancel = nil
			a.busy.Set("")
			done()
			if stopped {
				notify("已停止后续操作")
			}
		})
	}()
}

// canCapture 判断当前平台后端是否实现窗口采集接口，不检查具体应用的系统授权
func (a *app) canCapture() bool {
	_, ok := a.backend.(as.Capturer)
	return ok
}

// capture 按用户选择的范围采集窗口，任务未取消时打开候选列表等待用户确认
func (a *app) capture(sc as.Scope) {
	source, ok := a.backend.(as.Capturer)
	if !ok {
		return
	}
	a.begin("正在采集窗口", func(ctx context.Context) func() {
		entries, logs := source.Capture(ctx, sc)
		return func() {
			if ctx.Err() != nil {
				return
			}
			a.dialog.Set(&modal{kind: "captureResults", candidates: entries, logs: logs})
		}
	})
}

// refresh 更新当前工作区允许跟踪的窗口和项目文档，保存可回退的上一份现场
func (a *app) refresh() {
	l := a.book.Peek().clone()
	i := a.selected.Peek()
	a.begin("正在更新跟踪的窗口", func(ctx context.Context) func() {
		w := &l.Work[i]
		live, rows := as.RefreshProject(ctx, a.backend, w.Items, w.trackedProject())
		if len(rows) > 0 {
			w.snapshot(live)
		}
		return func() {
			if len(rows) == 0 {
				notify("请先选择需要跟踪的窗口")
				return
			}
			a.saveResults(l, i, rows)
		}
	})
}

// enter 切换到侧栏选中的工作区，先保存旧现场并休眠可停服务，再启动目标服务和恢复资源
//
// 切换可以部分完成，只有目标现场满足启用条件且未取消时才记录为当前工作区
func (a *app) enter() {
	if a.cancel != nil || a.dialog.Peek() != nil {
		return
	}
	l := a.book.Peek().clone()
	i := a.selected.Peek()
	if len(l.Work[i].Items)+len(l.Work[i].Services) == 0 && l.Work[i].Note == "" {
		notify("先添加资源、服务或接续笔记")
		return
	}
	a.begin("正在打开「"+l.Work[i].Name+"」", func(ctx context.Context) func() {
		w := &l.Work[i]
		var rows []as.Report
		from := l.find(l.Active)
		if from >= 0 && from != i {
			old := &l.Work[from]
			current, log := as.RefreshProject(ctx, a.backend, old.Items, old.trackedProject())
			if ctx.Err() != nil {
				return func() {}
			}
			if len(log) > 0 {
				old.snapshot(current)
				rows = append(rows, log...)
			}
			// 先确保持久化成功，再停止旧工作区的服务，避免因保存失败丢失可恢复的现场
			if err := l.save(a.file); err != nil {
				return func() {
					a.finish([]as.Report{{Name: "未切换工作区", Status: as.Failed, Detail: "保存失败：" + err.Error()}})
				}
			}
			sleep := a.procs.Sleep(ctx, l.Catalog, old.Services, l.references(), false)
			rows = append(rows, sleep...)
			if slices.ContainsFunc(sleep, func(row as.Report) bool { return row.Status == as.Stopped }) {
				l.Active = ""
			}
		}
		targetStart := len(rows)
		if ctx.Err() == nil {
			rows = append(rows, a.procs.Launch(ctx, l.Catalog, w.Services, true)...)
		}
		if ctx.Err() == nil {
			items, result := a.backend.Restore(ctx, w.Items)
			w.Items = items
			rows = append(rows, result...)
			// 只看目标工作区的报告，避免把旧工作区的成功记录误算成恢复成功
			restored := len(rows) == targetStart || w.Note != "" || slices.ContainsFunc(rows[targetStart:], func(row as.Report) bool {
				return row.Status == as.Opened || row.Status == as.Restored || row.Status == as.Reused || row.Status == as.Partial && len(w.Items) > 0
			})
			if ctx.Err() == nil && restored {
				w.LastUsed = time.Now()
				l.Active = w.ID
				if len(w.Items)+len(w.Services) == 0 {
					rows = append(rows, as.Report{Name: w.Name, Status: as.Opened, Detail: "已打开接续笔记"})
				}
				if len(w.Items) == 0 && len(w.Services) > 0 && !slices.ContainsFunc(w.Services, func(id string) bool { return l.Catalog[id].Auto }) {
					rows = append(rows, as.Report{Name: w.Name, Status: as.Skipped, Detail: "请在「本地服务」中手动启动"})
				}
			}
		}
		if ctx.Err() != nil && !slices.ContainsFunc(rows, func(r as.Report) bool { return r.Status == as.Canceled }) {
			rows = append(rows, as.Report{Name: w.Name, Status: as.Canceled, Detail: "已停止切换，之前完成的操作保留。"})
		}
		return func() { a.saveResults(l, i, rows) }
	})
}

// reopen 只恢复选中的一个条目，并将平台返回的最新窗口标识写回原位置
func (a *app) reopen(index int) {
	l := a.book.Peek().clone()
	i := a.selected.Peek()
	w := &l.Work[i]
	v := w.Items[index]
	a.begin("正在恢复 "+v.Name, func(ctx context.Context) func() {
		items, reports := a.backend.Restore(ctx, []as.Entry{v})
		if len(items) == 1 {
			w.Items[index] = items[0]
		}
		return func() { a.saveResults(l, i, reports) }
	})
}

// manage 按指定模式管理服务，退出时尝试停止全部关联服务，确认没有受管进程后才退出
func (a *app) manage(mode string, ids []string) {
	l := a.book.Peek()
	ids = slices.Clone(ids)
	if mode == "quit" {
		ids = nil
		for id := range l.Catalog {
			ids = append(ids, id)
		}
	}
	label := "正在停止服务"
	if mode == "launch" {
		label = "正在启动服务"
	} else if mode == "sleep" {
		label = "正在休眠服务"
	}
	a.begin(label, func(ctx context.Context) func() {
		var rows []as.Report
		switch mode {
		case "launch":
			rows = a.procs.Launch(ctx, l.Catalog, ids, false)
		case "sleep", "stop", "quit":
			rows = a.procs.Sleep(ctx, l.Catalog, ids, l.references(), mode != "sleep")
		}
		return func() {
			a.finish(rows)
			if mode == "quit" && !a.procs.Live() {
				mygo.App.Quit()
			}
		}
	})
}

// poll 按需在后台采集受管进程的资源用量，上一轮结果返回后再安排下一轮采样
func (a *app) poll() {
	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	var next func()
	next = func() {
		if ctx.Err() != nil {
			return
		}
		if !a.procs.Live() {
			for _, st := range a.metrics.Peek() {
				if st.Live() {
					a.metrics.Set(a.procs.All())
					break
				}
			}
			c.After(2*time.Second, next)
			return
		}
		go func() {
			sample := a.procs.Sample()
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				a.metrics.Set(sample)
				c.After(2500*time.Millisecond, next)
			})
		}()
	}
	c.After(time.Second, next)
	ui.OnCleanup(cancel)
}

// remove 解除工作区的服务关联，id 为空时移除整个工作区
//
// 删除最后一个引用前必须停止对应服务，其他工作区仍在引用的服务继续保留
func (a *app) remove(work int, id string) error {
	l := a.book.Peek().clone()
	count := l.references()
	if id != "" {
		if a.procs.Status(id).Live() && count[id] <= 1 {
			return fmt.Errorf("请先停止此服务")
		}
		if err := l.detach(work, id); err != nil {
			return err
		}
	} else {
		w := l.Work[work]
		for _, sid := range w.Services {
			if count[sid] <= 1 && a.procs.Status(sid).Live() {
				return fmt.Errorf("请先停止该工作区独占的服务")
			}
			if count[sid] <= 1 {
				delete(l.Catalog, sid)
			}
		}
		l.Work = slices.Delete(l.Work, work, work+1)
		if len(l.Work) == 0 {
			l.Work = []workspace{{ID: key(), Name: "我的工作区"}}
		}
		if l.Active == w.ID {
			l.Active = ""
		}
		work = max(0, work-1)
	}
	return a.save(l, work, "已移除")
}

// storeWorkspace 新建或更新工作区，校验名称唯一性，并将新绑定的项目目录合并到资源列表
func (a *app) storeWorkspace(name, note, project string, create, track bool) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("请输入工作区名称")
	}
	l := a.book.Peek().clone()
	i := a.selected.Peek()
	if create {
		l.Work = append(l.Work, workspace{ID: key()})
		i = len(l.Work) - 1
	}
	w := &l.Work[i]
	project = strings.TrimSpace(project)
	if project != "" && project != w.Project {
		v, err := entryFor(project)
		if err != nil {
			return err
		}
		if v.Kind != as.Directory {
			return fmt.Errorf("请选择项目目录")
		}
		project = v.Target
		w.Items = as.Merge(w.Items, v)
	}
	w.Name, w.Note, w.Project = name, strings.TrimSpace(note), project
	w.TrackProject = track
	for j, other := range l.Work {
		if j != i && strings.EqualFold(other.Name, w.Name) {
			return fmt.Errorf("此名称已被其他工作区使用")
		}
	}
	return a.save(l, i, "已保存工作区")
}

// openServiceURL 通过平台的链接恢复流程打开服务地址，将结果写入操作记录
func (a *app) openServiceURL(url string) {
	a.begin("正在打开本地网址", func(ctx context.Context) func() {
		_, rows := a.backend.Restore(ctx, []as.Entry{{Kind: as.Link, Name: url, Target: url}})
		return func() { a.finish(rows) }
	})
}
