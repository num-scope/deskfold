// Package services 管理 Deskfold 当前实例启动的本地服务，按依赖关系协调启停并采集受管进程的状态
package services

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Spec 定义服务命令、工作目录和启停策略，After 指向前置服务，Port 为零时跳过端口等待
type Spec struct {
	ID, Name, Dir, Command string
	Port                   int
	After                  string
	Auto, Sleep            bool
}

// Validate 检查服务标识、单行命令、端口范围及工作目录，依赖关系由 Catalog.Order 校验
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

// State 标识服务所处的生命周期阶段，Pending 表示仍需核查进程或端口状态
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

// Status 汇总服务状态、进程组标识、监听端口和采样结果，RSS 以 KiB 计，CPU 以百分比计
type Status struct {
	State   State
	PID     int
	RSS     int
	CPU     float64
	Ports   []int
	Message string
}

// Live 判断管理器是否仍持有该进程组，返回 true 时服务可能仍在启动或等待检查
func (s Status) Live() bool { return s.PID > 0 }

// process 保存单次启动的进程组、状态和输出，mu 保护并发读写，done 在启动命令返回后关闭
type process struct {
	group   processGroup
	mu      sync.Mutex
	status  Status
	port    int
	waiting bool
	done    chan struct{}
	log     []byte
}

// Manager 按服务编号保存本实例创建的进程记录，管理器锁保护映射，进程锁保护各自状态
type Manager struct {
	mu    sync.Mutex
	owned map[string]*process
}

// New 创建一个没有受管进程的服务管理器
func New() *Manager { return &Manager{owned: map[string]*process{}} }

// maxLog 限定每个服务保留的最近输出字节数，避免长时间运行耗尽内存
const maxLog = 96 * 1024

// Write 接收标准输出和标准错误，超出容量时丢弃最早的字节并报告本次输入已全部接收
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

// Logs 读取指定服务的最近输出，去除常见 ANSI 控制序列并替换截断造成的无效 UTF-8 字节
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

// snapshot 在进程锁内复制状态，调用方应将其中的端口切片视为只读数据
func (p *process) snapshot() Status { p.mu.Lock(); defer p.mu.Unlock(); return p.status }

// Status 查询单个服务的当前状态，尚无受管记录时返回 Idle
func (m *Manager) Status(id string) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.owned[id]; p != nil {
		return p.snapshot()
	}
	return Status{State: Idle}
}

// All 按服务编号收集所有已登记进程的状态快照，包括已停止但仍保留日志的服务
func (m *Manager) All() map[string]Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	states := map[string]Status{}
	for id, p := range m.owned {
		states[id] = p.snapshot()
	}
	return states
}

// Live 检查当前管理器是否仍持有任何运行中的进程组，用于决定退出前是否需要处理服务
func (m *Manager) Live() bool {
	for _, s := range m.All() {
		if s.Live() {
			return true
		}
	}
	return false
}

// Start 校验服务并检查端口冲突，创建独立进程组后等待就绪，已就绪的同编号服务直接复用
//
// 等待被取消或超时时可能仍有受管进程，调用方应检查状态后决定是否停止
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
	if spec.Port > 0 {
		busy, err := hasListener(ctx, spec.Port)
		if err != nil {
			m.mu.Unlock()
			return err
		}
		if busy {
			m.mu.Unlock()
			return fmt.Errorf("端口 %d 已有监听，未触碰已有进程", spec.Port)
		}
	}
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	p := &process{done: make(chan struct{}), port: spec.Port}
	cmd, err := p.group.start(spec, p)
	if err != nil {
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
		// 启动命令可能早于子进程退出，组内仍有成员时保留进程组标识，便于后续检查和停止
		if p.group.alive(pid) {
			p.status = Status{PID: pid, State: Pending, Message: "主进程已退出，进程组仍有子进程"}
		}
		close(p.done)
	}()
	return p.waitReady(ctx, spec.Port)
}

// waitReady 等待进程稳定运行，配置端口时只接受本组进程持有的监听端口
//
// 等待超时或取消时将启动中的服务标为待检查，便于后续采样重新确认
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
			if port > 0 && !slices.Contains(ports(ctx, map[int]*processGroup{curr.PID: &p.group})[curr.PID], port) {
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

// Stop 向本实例启动的原进程组请求正常退出，等待超时则保留待检查状态，避免强制终止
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
	e := p.group.signal(pid)
	if e != nil {
		p.status.State = Pending
		p.status.Message = "请求终止失败：" + e.Error()
	}
	p.mu.Unlock()
	if e != nil {
		return e
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if !p.group.alive(pid) {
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

// Forget 释放已停止服务的管理记录和日志缓存，仍在运行的进程组继续保留
func (m *Manager) Forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.owned[id]; p != nil && !p.snapshot().Live() {
		delete(m.owned, id)
	}
}
