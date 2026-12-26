// Package services owns only process groups created by this instance.
package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Spec struct {
	ID, Name, Dir, Command string
	Port                   int
	After                  string
	Auto, Sleep            bool
}

func (s Spec) Validate() error {
	if s.ID == "" || strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Command) == "" {
		return errors.New("请填写名称和启动命令")
	}
	if strings.ContainsAny(s.Command, "\n\r\x00") || len(s.Command) > 4000 {
		return errors.New("仅支持一行前台命令，最多 4000 字节")
	}
	if len([]rune(s.Name)) > 60 {
		return errors.New("名称最多 60 字")
	}
	if s.Port < 0 || s.Port > 65535 {
		return errors.New("端口范围为 1 至 65535，留空表示不等待端口")
	}
	stat, err := os.Stat(s.Dir)
	if err != nil || !stat.IsDir() {
		return errors.New("请选择存在的工作目录")
	}
	return nil
}

type State string

const (
	Idle     State = "未启动"
	Starting State = "启动中"
	Ready    State = "运行中"
	Stopping State = "停止中"
	Stopped  State = "已停止"
	Fault    State = "异常退出"
	Pending  State = "待检查"
)

type Status struct {
	State   State
	PID     int
	RSS     int
	CPU     float64
	Ports   []int
	Message string
}

func (s Status) Live() bool { return s.PID > 0 }

type process struct {
	mu      sync.Mutex
	status  Status
	port    int
	waiting bool
	done    chan struct{}
	log     []byte
}
type Manager struct {
	mu    sync.Mutex
	owned map[string]*process
}

func New() *Manager { return &Manager{owned: map[string]*process{}} }

const maxLog = 96 * 1024

func (p *process) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(b)
	if n >= maxLog {
		p.log = append(p.log[:0], b[n-maxLog:]...)
	} else {
		if overflow := len(p.log) + n - maxLog; overflow > 0 {
			p.log = p.log[overflow:]
		}
		p.log = append(p.log, b...)
	}
	return n, nil
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")

func (m *Manager) Logs(id string) string {
	m.mu.Lock()
	p := m.owned[id]
	m.mu.Unlock()
	if p == nil {
		return ""
	}
	p.mu.Lock()
	raw := string(p.log)
	p.mu.Unlock()
	return strings.ToValidUTF8(ansi.ReplaceAllString(raw, ""), "�")
}
func (p *process) snapshot() Status { p.mu.Lock(); defer p.mu.Unlock(); return p.status }
func (m *Manager) Status(id string) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.owned[id]; p != nil {
		return p.snapshot()
	}
	return Status{State: Idle}
}
func (m *Manager) All() map[string]Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	states := map[string]Status{}
	for id, p := range m.owned {
		states[id] = p.snapshot()
	}
	return states
}
func (m *Manager) Live() bool {
	for _, s := range m.All() {
		if s.Live() {
			return true
		}
	}
	return false
}

func (m *Manager) Start(ctx context.Context, spec Spec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	if p := m.owned[spec.ID]; p != nil && p.snapshot().Live() {
		status := p.snapshot()
		m.mu.Unlock()
		if status.State == Ready {
			return nil
		}
		return fmt.Errorf("服务%s：%s", status.State, status.Message)
	}
	if spec.Port > 0 && hasListener(ctx, spec.Port) {
		m.mu.Unlock()
		return fmt.Errorf("端口 %d 已有监听，未触碰已有进程", spec.Port)
	}
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	p := &process{done: make(chan struct{}), port: spec.Port}
	cmd := exec.Command("/bin/zsh", "-lc", spec.Command)
	cmd.Dir = spec.Dir
	cmd.Env = append(cmd.Environ(), "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = p
	cmd.Stderr = p
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		m.mu.Unlock()
		return err
	}
	pid := cmd.Process.Pid
	p.status = Status{PID: pid, State: Starting}
	m.owned[spec.ID] = p
	m.mu.Unlock()
	go func() {
		err := cmd.Wait()
		p.mu.Lock()
		defer p.mu.Unlock()
		wasStopping := p.status.State == Stopping
		p.waiting = false
		p.status = Status{State: Stopped}
		if err != nil && !wasStopping {
			p.status.State = Fault
			p.status.Message = err.Error()
		}
		// A foreground launcher can exit before its children. Retain ownership
		// of that group while any processes are still present.
		if syscall.Kill(-pid, 0) == nil {
			p.status = Status{PID: pid, State: Pending, Message: "主进程已退出，进程组仍有子进程"}
		}
		close(p.done)
	}()
	return p.waitReady(ctx, spec.Port)
}
func (p *process) waitReady(ctx context.Context, port int) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(22 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-p.done:
			msg := p.snapshot().Message
			if msg == "" {
				msg = "进程提前退出"
			}
			return errors.New(msg)
		case <-ctx.Done():
			p.mu.Lock()
			if p.status.State == Starting {
				p.status.State = Pending
				p.status.Message = "已取消等待，保留进程供检查"
				p.waiting = port != 0
			}
			p.mu.Unlock()
			return ctx.Err()
		case <-timeout.C:
			p.mu.Lock()
			if p.status.State == Starting {
				p.status.State = Pending
				p.waiting = true
				p.status.Message = "端口未就绪，请查看日志"
			}
			p.mu.Unlock()
			return fmt.Errorf("未在本进程组检测到端口 %d，保留进程供检查", port)
		case <-ticker.C:
			curr := p.snapshot()
			if !curr.Live() || curr.State == Stopping {
				return errors.New("服务已停止")
			}
			if port > 0 && !slices.Contains(ports(ctx, []int{curr.PID})[curr.PID], port) {
				continue
			}
			p.mu.Lock()
			if p.status.State != Starting {
				p.mu.Unlock()
				return errors.New("服务状态已改变")
			}
			p.status.State = Ready
			if port > 0 {
				p.status.Ports = []int{port}
			}
			p.mu.Unlock()
			return nil
		}
	}
}

// Stop addresses the original process group, never a process found by port or name.
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	p := m.owned[id]
	m.mu.Unlock()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	pid := p.status.PID
	if pid <= 1 {
		p.mu.Unlock()
		return nil
	}
	p.waiting = false
	p.status.State = Stopping
	e := syscall.Kill(-pid, syscall.SIGTERM)
	if e != nil && e != syscall.ESRCH {
		p.status.State = Pending
		p.status.Message = "请求终止失败"
	}
	p.mu.Unlock()
	if e != nil && e != syscall.ESRCH {
		return e
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if syscall.Kill(-pid, 0) == syscall.ESRCH {
			p.mu.Lock()
			p.status = Status{State: Stopped}
			p.mu.Unlock()
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	p.mu.Lock()
	if !p.status.Live() {
		p.mu.Unlock()
		return nil
	}
	p.status.State = Pending
	p.status.Message = "未能正常退出，请查看日志"
	p.mu.Unlock()
	return errors.New("停止超时，未强制终止")
}

func hasListener(ctx context.Context, port int) bool {
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fp")
	b, _ := cmd.Output()
	return len(b) > 0
}

// Forget releases bounded output buffers after the last association is removed.
func (m *Manager) Forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.owned[id]; p != nil && !p.snapshot().Live() {
		delete(m.owned, id)
	}
}
