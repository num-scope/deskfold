package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	as "github.com/num-scope/deskfold/appstate"
)

// Catalog 按服务编号索引可由多个工作区共用的服务配置
type Catalog map[string]Spec

// Order 按依赖关系展开目标服务，每项只出现一次且前置服务在先，遇到缺失配置或循环依赖时返回错误
func (c Catalog) Order(ids []string) ([]string, error) {
	// 未访问的编号默认为 0，1 表示还在当前递归路径上，2 表示已完成排序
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

// Launch 按依赖顺序启动目标并复用已就绪的服务，前置服务未就绪时跳过依赖它的服务
//
// 自动启动时保留手动启动策略，即使该服务是其他目标的前置依赖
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

// Sleep 按依赖顺序的逆序停止目标，始终保留范围外运行服务及其依赖
//
// 自动休眠还会保留共享、未启用休眠或未就绪的服务，手动停止可明确指定这些目标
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
	// 保留集合需要包含全部间接依赖，否则休眠底层服务会中断仍在运行的上层服务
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
			// 停止失败时该服务可能仍在运行，后续不能继续停止它依赖的服务
			chain, _ := c.Order([]string{id})
			keep = append(keep, chain...)
		} else if states[id].RSS > 0 {
			r.Detail = fmt.Sprintf("停止前常驻内存约 %.1f MB", float64(states[id].RSS)/1024)
		}
		logs = append(logs, r)
	}
	return logs
}
