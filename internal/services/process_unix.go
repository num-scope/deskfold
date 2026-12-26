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

type processGroup struct{}

func (*processGroup) start(spec Spec, log io.Writer) (*exec.Cmd, error) {
	cmd := serviceCommand(spec.Command)
	cmd.Dir = spec.Dir
	cmd.Env = append(cmd.Environ(), "NO_COLOR=1")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 2 * time.Second
	return cmd, cmd.Start()
}

func (*processGroup) alive(pid int) bool { return syscall.Kill(-pid, 0) != syscall.ESRCH }
func (*processGroup) signal(pid int) error {
	err := syscall.Kill(-pid, syscall.SIGTERM)
	if err == syscall.ESRCH {
		return nil
	}
	return err
}

func groups(list map[int]*processGroup) string {
	fields := make([]string, 0, len(list))
	for pid := range list {
		fields = append(fields, strconv.Itoa(pid))
	}
	return strings.Join(fields, ",")
}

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

func hasListener(ctx context.Context, port int) (bool, error) {
	if _, err := exec.LookPath(lsofPath); err != nil {
		return false, errors.New("端口检查需要安装 lsof")
	}
	cmd := exec.CommandContext(ctx, lsofPath, "-w", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fp")
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0) {
		return false, errors.New("无法检查监听端口")
	}
	return len(b) > 0, nil
}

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
