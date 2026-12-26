package services

import (
	"context"
	"slices"
	"time"
)

// Sample 采集受管进程组的内存、CPU 和监听端口，并重新确认待检查服务是否已就绪或退出
func (m *Manager) Sample() map[string]Status {
	states := map[string]Status{}
	owned := map[int]*processGroup{}
	m.mu.Lock()
	byGroup := map[int]string{}
	for id, p := range m.owned {
		s := p.snapshot()
		states[id] = s
		if s.Live() {
			owned[s.PID] = &p.group
			byGroup[s.PID] = id
		}
	}
	m.mu.Unlock()
	if len(owned) == 0 {
		return states
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sampleUsage(ctx, owned, byGroup, states)
	all := ports(ctx, owned)
	for pid := range owned {
		id := byGroup[pid]
		st := states[id]
		st.Ports = all[pid]
		if st.State == Pending {
			m.mu.Lock()
			if p := m.owned[id]; p != nil {
				p.mu.Lock()
				// 系统采样期间已释放管理器锁，写回前需确认服务没有重启或切换状态
				if p.status.PID == pid && p.status.State == Pending {
					if !p.group.alive(pid) {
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
