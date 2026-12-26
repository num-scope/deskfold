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

const Shell = "cmd.exe /D"

type processGroup struct {
	mu       sync.Mutex
	job      windows.Handle
	lastTime time.Time
	cpuTicks int64
}

var kernel = windows.NewLazySystemDLL("kernel32.dll")

// A GUI process has no console by default. The console must be shared
// with each new process group for targeted CTRL_BREAK delivery.
var serviceConsole = sync.OnceValue(func() error {
	var owner uint32
	if count, _, _ := kernel.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&owner)), 1); count != 0 {
		return nil
	}
	current := kernel.NewProc("GetConsoleWindow")
	if ok, _, err := kernel.NewProc("AllocConsole").Call(); ok == 0 {
		// An existing console can be attached without a visible window.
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

	// cmd waits on the pipe. No service command can run until the shell
	// and all future children are accounted for in this instance's job.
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

func (g *processGroup) members() ([]uintptr, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.job == 0 {
		return nil, nil
	}
	for count := 32; count <= 65536; count *= 2 {
		// JOBOBJECT_BASIC_PROCESS_ID_LIST starts with two DWORDs.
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
		// A job snapshot can retain an exited process until other handles
		// are closed. Count only running members, even if the PID still exists.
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

func (g *processGroup) signal(pid int) error {
	if !g.alive(pid) {
		return nil
	}
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(pid))
}
