//go:build darwin || linux

package services

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// processGroup 封装 macOS 和 Linux 的进程组操作，使用启动进程的 PID 作为组标识
type processGroup struct{}

// start 按平台规则创建并启动服务命令，将标准输出和标准错误写入同一日志，调用方负责等待进程退出
func (*processGroup) start(spec Spec, log io.Writer) (*exec.Cmd, error) {
	cmd := serviceCommand(spec.Command)
	cmd.Dir = spec.Dir
	cmd.Env = append(cmd.Environ(), "NO_COLOR=1")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 2 * time.Second
	return cmd, cmd.Start()
}

// alive 通过零号信号探测进程组，只有系统明确报告组不存在时才视为已退出
func (*processGroup) alive(pid int) bool { return syscall.Kill(-pid, 0) != syscall.ESRCH }

// signal 向指定进程组发送 SIGTERM，组已退出时按成功处理
func (*processGroup) signal(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGTERM)
	if err == syscall.ESRCH {
		return nil
	}
	return err
}

// groups 将受管进程组编号拼成 ps 和 lsof 接受的逗号分隔参数
func groups(list map[int]*processGroup) string {
	fields := make([]string, 0, len(list))
	for pid := range list {
		fields = append(fields, strconv.Itoa(pid))
	}
	return strings.Join(fields, ",")
}

// ports 按进程组查询 TCP 监听端口，将每组端口去重并按数字排序
func ports(ctx context.Context, pids map[int]*processGroup) map[int][]int {
	out := map[int][]int{}
	if len(pids) == 0 {
		return out
	}
	cmd := exec.CommandContext(ctx, lsofPath, "-w", "-nP", "-a", "-g", groups(pids), "-iTCP", "-sTCP:LISTEN", "-Fgn")
	data, _ := cmd.Output()
	group := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			group = 0
		case 'g':
			group, _ = strconv.Atoi(line[1:])
		case 'n':
			i := strings.LastIndexByte(line, ':')
			if group == 0 || i < 0 {
				continue
			}
			port, err := strconv.Atoi(line[i+1:])
			if err == nil && !slices.Contains(out[group], port) {
				out[group] = append(out[group], port)
			}
		}
	}
	for id := range out {
		slices.Sort(out[id])
	}
	return out
}

// hasListener 检查指定 TCP 端口是否已被监听，区分没有匹配项与工具缺失、查询失败等情况
func hasListener(ctx context.Context, port int) (bool, error) {
	if _, err := exec.LookPath(lsofPath); err != nil {
		return false, errors.New("端口检查需要安装 lsof")
	}
	cmd := exec.CommandContext(ctx, lsofPath, "-w", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fp")
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// lsof 在没有匹配项时也返回 1，只有同时没有错误输出才按空结果处理
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0) {
		return false, errors.New("无法检查监听端口")
	}
	return len(b) > 0, nil
}

// sampleUsage 批量查询进程用量，仅将所属进程组与受管记录匹配的 CPU 和常驻内存计入服务
func sampleUsage(ctx context.Context, pids map[int]*processGroup, byGroup map[int]string, states map[string]Status) {
	data, _ := exec.CommandContext(ctx, "/bin/ps", psSelector, groups(pids), "-o", "pgid=,rss=,%cpu=").Output()
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			continue
		}
		group, _ := strconv.Atoi(fields[0])
		id, ok := byGroup[group]
		if !ok {
			continue
		}
		rss, _ := strconv.Atoi(fields[1])
		cpu, _ := strconv.ParseFloat(strings.ReplaceAll(fields[2], ",", "."), 64)
		st := states[id]
		st.RSS += rss
		st.CPU += cpu
		states[id] = st
	}
}
