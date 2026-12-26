package services

import (
	"context"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func groups(list []int) string {
	fields := make([]string, len(list))
	for i, pid := range list {
		fields[i] = strconv.Itoa(pid)
	}
	return strings.Join(fields, ",")
}

func ports(ctx context.Context, pids []int) map[int][]int {
	out := map[int][]int{}
	if len(pids) == 0 {
		return out
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-a", "-g", groups(pids), "-iTCP", "-sTCP:LISTEN", "-Fgn")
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

// Sample makes one bounded ps and lsof query for all owned groups.
func (m *Manager) Sample() map[string]Status {
	states := m.All()
	pids := []int{}
	byGroup := map[int]string{}
	for id, s := range states {
		if s.Live() {
			pids = append(pids, s.PID)
			byGroup[s.PID] = id
		}
	}
	if len(pids) == 0 {
		return states
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	data, _ := exec.CommandContext(ctx, "/bin/ps", "-g", groups(pids), "-o", "pgid=,rss=,%cpu=").Output()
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
	all := ports(ctx, pids)
	for _, pid := range pids {
		id := byGroup[pid]
		st := states[id]
		st.Ports = all[pid]
		if st.State == Pending {
			m.mu.Lock()
			if p := m.owned[id]; p != nil {
				p.mu.Lock()
				if p.status.PID == pid && p.status.State == Pending {
					if syscall.Kill(-pid, 0) == syscall.ESRCH {
						p.status = Status{State: Stopped}
					} else if p.waiting && slices.Contains(st.Ports, p.port) {
						p.status.State = Ready
						p.status.Message = ""
						p.status.Ports = st.Ports
						p.waiting = false
					}
				}
				if !p.status.Live() || p.status.PID != pid {
					st = p.status
				} else {
					st.Message, st.State = p.status.Message, p.status.State
				}
				p.mu.Unlock()
			}
			m.mu.Unlock()
		}
		states[id] = st
	}
	return states
}
