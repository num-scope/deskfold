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

type modal struct {
	kind, id   string
	entry      int
	spec       svc.Spec
	candidates []as.Entry
	logs       []as.Report
}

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

func (a *app) pick(i int) {
	ui.Current().CloseToast("deskfold")
	a.selected.Set(i)
	a.tab.Set(0)
}
func (a *app) jump(i int) {
	if a.cancel != nil || a.dialog.Peek() != nil || i < 0 || i >= len(a.book.Peek().Work) {
		return
	}
	a.pick(i)
	a.enter()
}
func (a *app) here() workspace { return a.book.Peek().Work[a.selected.Peek()] }
func (a *app) open(kind string) {
	if a.busy.Peek() == "" {
		a.dialog.Set(&modal{kind: kind})
	}
}
func (a *app) close()       { a.dialog.Set(nil) }
func (a *app) locked() bool { return a.busy.Get() != "" }

func notify(text string) {
	if text != "" {
		ui.Current().AddToast(ui.Toast{ID: "deskfold", Title: text, Timeout: 2400 * time.Millisecond})
	}
}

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
func (a *app) pickFiles(folder bool) {
	a.close()
	d.Choose(a.win, mygo.OpenDialogOptions{Title: "添加现场资源", Directory: folder, Multiple: true}, a.addPaths)
}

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

func (a *app) saveResults(l library, i int, rows []as.Report) {
	if err := a.save(l, i, ""); err != nil {
		rows = append(rows, as.Report{Name: "保存工作区", Status: as.Failed, Detail: err.Error()})
	}
	a.finish(rows)
}

// Jobs take private snapshots and publish their result once on the UI thread.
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
			a.cancel = nil
			a.busy.Set("")
			done()
			if stopped {
				notify("已停止后续操作")
			}
		})
	}()
}

func (a *app) canCapture() bool {
	_, ok := a.backend.(as.Capturer)
	return ok
}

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
			// A failed launch alone does not make the target the current workspace.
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

func (a *app) openServiceURL(url string) {
	a.begin("正在打开本地网址", func(ctx context.Context) func() {
		_, rows := a.backend.Restore(ctx, []as.Entry{{Kind: as.Link, Name: url, Target: url}})
		return func() { a.finish(rows) }
	})
}
