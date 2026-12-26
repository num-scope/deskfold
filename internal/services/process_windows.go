package services

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Shell 标明 Windows 服务使用的命令解释器及禁用自动运行命令的参数
const Shell = "cmd.exe /D"

// processGroup 持有 Windows 作业对象和上次 CPU 采样基准，mu 保护句柄与采样数据
type processGroup struct {
	mu       sync.Mutex
	job      windows.Handle
	lastTime time.Time
	cpuTicks int64
}

var kernel = windows.NewLazySystemDLL("kernel32.dll")

// serviceConsole 只初始化一次共享控制台，以便向指定进程组发送 CTRL_BREAK 事件
var serviceConsole = sync.OnceValue(func() error {
	var owner uint32
	if count, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&owner)), 1); count != 0 {
		return nil
	}
	current := kernel.NewProc("GetConsoleWindow")
	if ok, _, err := kernel.NewProc("AllocConsole").Call(); ok == 0 {
		// 进程可能已关联控制台但没有可见窗口，此时重复分配会被拒绝
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil
		}
		return fmt.Errorf("无法初始化控制台：%w", err)
	}
	if hwnd, _, _ := current.Call(); hwnd != 0 {
		windows.NewLazySystemDLL("user32.dll").NewProc("ShowWindow").Call(hwnd, windows.SW_HIDE)
	}
	return nil
})

// start 创建独立进程组和作业对象，在命令解释器纳入作业后才写入服务命令
func (g *processGroup) start(spec Spec, log io.Writer) (*exec.Cmd, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	if err = serviceConsole(); err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if g.job == 0 {
			windows.CloseHandle(job)
		}
	}()

	// 让 cmd 等待管道输入，避免启动命令在加入作业前派生出不受管理的子进程
	cmd := exec.Command(filepath.Join(system, "cmd.exe"), "/D", "/Q")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
	cmd.Dir = spec.Dir
	cmd.Env = append(cmd.Environ(), "NO_COLOR=1")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 2 * time.Second
	pipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer pipe.Close()
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	if err == nil {
		_, err = io.WriteString(pipe, spec.Command+"\r\n")
	}
	if err != nil {
		pipe.Close()
		cmd.Wait()
		return nil, fmt.Errorf("无法托管服务：%w", err)
	}
	g.job = job
	g.lastTime = time.Now()
	return cmd, nil
}

// members 查询作业对象中仍在运行的进程编号，缓冲区不足时逐次扩容，达到上限后返回错误
func (g *processGroup) members() ([]uintptr, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job == 0 {
		return nil, nil
	}
	for count := 32; count <= 65536; count *= 2 {
		// 进程编号数组前有两个 DWORD 计数字段，按指针宽度换算所需空间
		data := make([]uintptr, count+8/int(unsafe.Sizeof(uintptr(0))))
		ptr := unsafe.Pointer(&data[0])
		err := windows.QueryInformationJobObject(g.job, windows.JobObjectBasicProcessIdList, uintptr(ptr), uint32(len(data))*uint32(unsafe.Sizeof(data[0])), nil)
		if errors.Is(err, windows.ERROR_MORE_DATA) {
			continue
		}
		if err != nil {
			return nil, err
		}
		n := int((*[2]uint32)(ptr)[1])
		if n > count {
			continue
		}
		data = data[8/int(unsafe.Sizeof(uintptr(0))):]
		// 未关闭的句柄可能使已退出的进程仍出现在作业快照中，用零超时等待排除这些记录
		live := data[:0]
		for _, id := range data[:n] {
			h, e := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(id))
			if errors.Is(e, windows.ERROR_INVALID_PARAMETER) {
				continue
			}
			if e == nil {
				state, waitErr := windows.WaitForSingleObject(h, 0)
				windows.CloseHandle(h)
				if waitErr == nil && state == windows.WAIT_OBJECT_0 {
					continue
				}
			}
			live = append(live, id)
		}
		return live, nil
	}
	return nil, errors.New("进程组过大，无法核对")
}

// alive 确认作业中是否仍有活动进程，查询失败时保留句柄，确认已清空后才关闭作业句柄
func (g *processGroup) alive(_ int) bool {
	ids, err := g.members()
	if err != nil || len(ids) > 0 {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job != 0 {
		windows.CloseHandle(g.job)
		g.job = 0
	}
	return false
}

// signal 向仍在运行的指定控制台进程组发送 CTRL_BREAK，请求服务正常退出
func (g *processGroup) signal(pid int) error {
	if !g.alive(pid) {
		return nil
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
}
