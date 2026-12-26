package services

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestListener 在指定测试端口启动只监听回环地址的辅助进程，常规运行未指定端口时直接返回
func TestListener(t *testing.T) {
	p := os.Getenv("DESKFOLD_TEST_PORT")
	if p == "" {
		return
	}
	listener, err := net.Listen("tcp", "127.0.0.1:"+p)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt)
	defer stop()
	fmt.Println("helper ready")
	select {
	case <-ctx.Done():
	case <-time.After(time.Minute):
	}
}

// TestManagedGroup 验证端口冲突不会接管外部进程，受管服务可以采样，并在解除共享后正常休眠
func TestManagedGroup(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	defer l.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := New()
	spec := Spec{ID: "worker", Name: "worker", Command: "exec env DESKFOLD_TEST_PORT=" + strconv.Itoa(port) + " '" + strings.ReplaceAll(exe, "'", "'\\''") + "' -test.run '^TestListener$'", Port: port, Dir: t.TempDir(), Auto: true, Sleep: true}
	if runtime.GOOS == "windows" {
		t.Setenv("DESKFOLD_TEST_PORT", strconv.Itoa(port))
		spec.Command = "\"" + exe + "\" -test.run TestListener"
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if err := m.Start(ctx, spec); err == nil || m.Live() {
		t.Fatal("external port was not protected")
	}
	l.Close()
	defer m.Stop(spec.ID)
	if err := m.Start(ctx, spec); err != nil {
		t.Fatalf("start: %s %s", err, m.Logs(spec.ID))
	}
	state := m.Sample()[spec.ID]
	if state.RSS == 0 || len(state.Ports) == 0 || state.Ports[0] != port || state.State != Ready {
		t.Fatalf("sample: %+v", state)
	}
	c := Catalog{spec.ID: spec}
	ids := []string{spec.ID}
	m.Sleep(ctx, c, ids, map[string]int{spec.ID: 2}, false)
	if !m.Live() {
		t.Fatal("shared worker stopped")
	}
	reports := m.Sleep(ctx, c, ids, map[string]int{spec.ID: 1}, false)
	if m.Live() {
		t.Fatalf("worker did not stop: %+v / %+v", reports, m.Status(spec.ID))
	}
}

// TestOrdering 验证前置依赖优先、重复目标去重和循环依赖拒绝逻辑
func TestOrdering(t *testing.T) {
	c := Catalog{"app": {After: "service"}, "service": {After: "db"}, "db": {}}
	order, err := c.Order([]string{"app", "db"})
	if err != nil || strings.Join(order, ",") != "db,service,app" {
		t.Fatal(order, err)
	}
	c["db"] = Spec{After: "app"}
	if _, err := c.Order([]string{"db"}); err == nil {
		t.Fatal("cycle ignored")
	}
}
