package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	as "github.com/num-scope/deskfold/appstate"
	svc "github.com/num-scope/deskfold/internal/services"
)

// testDesktop 用预设条目模拟窗口采集和恢复，避免测试触及用户的实际桌面
type testDesktop struct{ live []as.Entry }

// Capture 仅在请求采集通用窗口时返回测试预先设置的现场
func (m testDesktop) Capture(ctx context.Context, sc as.Scope) ([]as.Entry, []as.Report) {
	if !sc.Windows {
		return nil, nil
	}
	return m.live, nil
}

// Restore 复制待恢复条目并生成复用报告，省去启动外部应用的副作用
func (m testDesktop) Restore(ctx context.Context, items []as.Entry) ([]as.Entry, []as.Report) {
	out := make([]as.Report, len(items))
	for i, item := range items {
		out[i] = as.Report{Name: item.Name, Status: as.Reused, Detail: item.Target}
	}
	return slices.Clone(items), out
}

// TestWorkspaceRoundTrip 通过真实的临时前台进程验证工作区切换时的休眠与重启，并检查项目文档范围、持久化和撤销操作
func TestWorkspaceRoundTrip(t *testing.T) {
	root := t.TempDir()
	doc := func(dir, name string) as.Entry {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		return as.Entry{Kind: as.File, Name: name, Target: path, Bundle: "org.test.editor"}
	}
	file := filepath.Join(t.TempDir(), "workspaces.json")
	a, err := start(file)
	if err != nil {
		t.Fatal(err)
	}
	live := doc(root, "notes.md")
	outside := doc(t.TempDir(), "outside.md")
	a.backend = testDesktop{[]as.Entry{live, outside}}
	window := ui.NewTester(a.view, 990, 655)
	defer window.Close()
	tick := func() {
		window.Advance(350 * time.Millisecond)
		until := time.Now().Add(10 * time.Second)
		for a.cancel != nil && time.Now().Before(until) {
			time.Sleep(10 * time.Millisecond)
			window.Advance(20 * time.Millisecond)
		}
		if a.cancel != nil {
			t.Fatal("job did not complete")
		}
		window.Advance(350 * time.Millisecond)
	}
	click := func(name string) {
		t.Helper()
		if err := window.Click(name); err != nil {
			t.Fatalf("click %s: %v / %v", name, err, window.Texts())
		}
		tick()
	}
	typeIn := func(name, value string) {
		t.Helper()
		if err := window.Focus(name); err != nil {
			t.Fatal(err)
		}
		window.Type(value)
	}
	click("新建工作区")
	typeIn("工作区名称", "A")
	typeIn("输入项目目录", root)
	click("切出时收录此目录中打开的文档（需辅助功能权限）")
	click("创建")
	click("本地服务")
	click("添加服务")
	click("手动配置")
	typeIn("输入服务名称", "worker")
	command := "exec /bin/sleep 60"
	if runtime.GOOS == "windows" {
		command = "ping.exe -n 61 127.0.0.1"
	}
	typeIn("输入启动命令", command)
	click("切出时休眠，切回时重启")
	click("保存")
	if len(a.here().Services) != 1 {
		t.Fatal(window.Texts())
	}
	id := a.here().Services[0]
	defer a.procs.Stop(id)
	click("进入工作区")
	if status := a.procs.Status(id); status.State != svc.Ready {
		t.Fatalf("enter: %+v / %v", status, window.Texts())
	}
	click("查看 我的工作区")
	click("添加资源")
	typeIn("网页地址", "https://example.org/notes")
	click("添加网页")
	click("切换到这里")
	if a.procs.Live() {
		t.Fatal("inactive service should sleep")
	}
	click("查看 A")
	if !window.HasExactText("notes.md") || window.HasExactText("outside.md") {
		t.Fatal(window.Texts())
	}
	click("切换到这里")
	if a.procs.Status(id).State != svc.Ready {
		t.Fatal("return did not restart the service")
	}
	stored, err := readLibrary(file)
	if err != nil {
		t.Fatal(err)
	}
	index := stored.find(stored.Active)
	if index != 1 || len(stored.Work[index].Items) != 2 || stored.Work[index].Items[1].Target != live.Target {
		t.Fatalf("reload: %+v", stored)
	}
	info, err := os.Stat(file)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		t.Fatal("private state file permissions")
	}

	window.SetSystemMenus(true)
	click("更多操作 notes.md")
	if err := window.ChooseMenuItem("从工作区移除"); err != nil {
		t.Fatal(err)
	}
	tick()
	if len(a.here().Items) != 1 {
		t.Fatal("removal should affect one resource")
	}
	click("撤销")
	stored, err = readLibrary(file)
	if err != nil || len(stored.Work[index].Items) != 2 || stored.Work[index].Items[1].Target != live.Target {
		t.Fatal("undo did not restore the saved resource")
	}
}

// TestProjectDiscoveryAndPermissions 验证自动识别只生成服务建议，自动启动也不会代替用户启动设为手动的前置服务
func TestProjectDiscoveryAndPermissions(t *testing.T) {
	root := t.TempDir()
	data := []byte(`{"packageManager":"pnpm@9","scripts":{"dev":"echo placeholder","start":"echo start"}}`)
	if err := os.WriteFile(filepath.Join(root, "package.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	options := svc.Discover(root)
	if len(options) != 1 || options[0].Command != "pnpm run dev" || options[0].Auto || options[0].Sleep {
		t.Fatalf("discovery: %+v", options)
	}
	c := svc.Catalog{"worker": {ID: "worker", After: "db", Auto: true}, "db": {ID: "db", Auto: false}}
	m := svc.New()
	reports := m.Launch(t.Context(), c, []string{"worker"}, true)
	if len(reports) != 2 || reports[0].Status != as.Skipped || !strings.Contains(reports[1].Detail, "未就绪") || m.Live() {
		t.Fatalf("unauthorized prerequisite: %+v", reports)
	}
}
