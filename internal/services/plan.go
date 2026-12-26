package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	as "github.com/num-scope/deskfold/appstate"
)

type Catalog map[string]Spec

// Order makes a stable dependency ordering, refusing cycles or missing services.
func (c Catalog) Order(ids []string) ([]string, error) {
	state := map[string]int{}
	var order []string
	var add func(string) error
	add = func(id string) error {
		if state[id] == 2 {
			return nil
		}
		if state[id] == 1 {
			return fmt.Errorf("服务依赖成环，请重新选择前置服务")
		}
		spec, ok := c[id]
		if !ok {
			return fmt.Errorf("缺少服务定义")
		}
		state[id] = 1
		if spec.After != "" {
			if err := add(spec.After); err != nil {
				return err
			}
		}
		state[id] = 2
		order = append(order, id)
		return nil
	}
	for _, id := range ids {
		if err := add(id); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func (m *Manager) Launch(ctx context.Context, c Catalog, ids []string, automatic bool) []as.Report {
	var targets []string
	for _, id := range ids {
		if !automatic || c[id].Auto {
			targets = append(targets, id)
		}
	}
	order, err := c.Order(targets)
	if err != nil {
		return []as.Report{{Name: "服务", Status: as.Failed, Detail: err.Error()}}
	}
	var logs []as.Report
	for _, id := range order {
		spec := c[id]
		if ctx.Err() != nil {
			break
		}
		r := as.Report{Name: spec.Name, Status: as.Opened}
		started := time.Now()
		if automatic && !spec.Auto && m.Status(id).State != Ready {
			r.Status = as.Skipped
			r.Detail = "前置服务需手动启动"
		} else if spec.After != "" && m.Status(spec.After).State != Ready {
			r.Status = as.Partial
			r.Detail = "前置服务未就绪：" + c[spec.After].Name
		} else if m.Status(id).State == Ready {
			r.Status = as.Reused
			r.Detail = "服务正在运行"
		} else if err := m.Start(ctx, spec); err != nil {
			if errors.Is(err, context.Canceled) {
				r.Status = as.Canceled
				r.Detail = "已取消启动"
				if m.Status(id).Live() {
					r.Detail = "进程仍在运行，可在「本地服务」中停止。"
				}
			} else {
				r.Status = as.Failed
				r.Detail = err.Error()
			}
		} else if spec.Port > 0 {
			r.Detail = fmt.Sprintf("已确认监听端口 %d", spec.Port)
		} else {
			r.Detail = "未设置端口检查"
		}
		if r.Status == as.Opened {
			r.Detail += fmt.Sprintf(" · 耗时 %.2f 秒", time.Since(started).Seconds())
		}
		logs = append(logs, r)
	}
	return logs
}

// Sleep skips all resources shared between workspaces, and the dependency
// closure of every process that should keep running.
func (m *Manager) Sleep(ctx context.Context, c Catalog, ids []string, references map[string]int, manual bool) []as.Report {
	if len(ids) == 0 || ctx.Err() != nil {
		return nil
	}
	queue, err := c.Order(ids)
	if err != nil {
		return []as.Report{{Name: "服务", Status: as.Failed, Detail: err.Error()}}
	}
	var keep []string
	states := m.Sample()
	for id, st := range states {
		if !st.Live() {
			continue
		}
		if !slices.Contains(ids, id) || (!manual && (!c[id].Sleep || references[id] > 1 || st.State != Ready)) {
			keep = append(keep, id)
		}
	}
	keep, err = c.Order(keep)
	if err != nil {
		return []as.Report{{Name: "服务", Status: as.Failed, Detail: err.Error()}}
	}
	var logs []as.Report
	slices.Reverse(queue)
	for _, id := range queue {
		if ctx.Err() != nil {
			break
		}
		if !states[id].Live() || !slices.Contains(ids, id) {
			continue
		}
		spec := c[id]
		r := as.Report{Name: spec.Name, Status: as.Stopped}
		if slices.Contains(keep, id) {
			r.Status = as.Skipped
			switch {
			case !manual && references[id] > 1:
				r.Detail = "多个工作区共用此服务"
			case !manual && !spec.Sleep:
				r.Detail = "未开启休眠"
			case !manual && states[id].State != Ready:
				r.Detail = "服务未就绪，请检查日志"
			default:
				r.Detail = "仍有其他服务依赖此服务"
			}
		} else if err := m.Stop(id); err != nil {
			r.Status = as.Failed
			r.Detail = err.Error()
			chain, _ := c.Order([]string{id})
			keep = append(keep, chain...)
		} else if states[id].RSS > 0 {
			r.Detail = fmt.Sprintf("停止前常驻内存约 %.1f MB", float64(states[id].RSS)/1024)
		}
		logs = append(logs, r)
	}
	return logs
}
