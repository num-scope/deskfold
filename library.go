package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	as "github.com/num-scope/deskfold/appstate"
	d "github.com/num-scope/deskfold/internal/desktop"
	svc "github.com/num-scope/deskfold/internal/services"
)

// key 生成与路径和名称无关的随机标识，供工作区和服务在改名后继续被引用
func key() string {
	var b [12]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// workspace 记录一组可恢复资源、服务引用、项目目录和接续笔记，Previous 保留上一份资源列表
type workspace struct {
	ID, Name, Note, Project string
	TrackProject            bool
	Items                   []as.Entry
	Services                []string
	LastUsed                time.Time
	Previous                []as.Entry
}

// trackedProject 仅在用户启用项目文档跟踪后提供项目目录，否则返回空路径
func (w *workspace) trackedProject() string {
	if w.TrackProject {
		return w.Project
	}
	return ""
}

// snapshot 保留当前条目列表供回退，再用传入的列表替换当前现场
func (w *workspace) snapshot(items []as.Entry) {
	w.Previous = append([]as.Entry{}, w.Items...)
	w.Items = items
}

// library 保存所有工作区和共享的服务配置，Active 标识实际启用的工作区
type library struct {
	Active  string
	Work    []workspace
	Catalog svc.Catalog
}

// find 按工作区标识查找列表下标，找不到时返回 -1
func (l library) find(id string) int {
	return slices.IndexFunc(l.Work, func(w workspace) bool { return w.ID == id })
}

// clone 复制工作区、当前条目列表、服务引用和服务目录，供编辑或后台任务使用
//
// 历史快照和条目内的标签页等嵌套切片仍共享底层数据，修改前需另行复制
func (l library) clone() library {
	b := library{Active: l.Active, Work: slices.Clone(l.Work), Catalog: maps.Clone(l.Catalog)}
	for i, w := range b.Work {
		b.Work[i].Items = slices.Clone(w.Items)
		b.Work[i].Services = slices.Clone(w.Services)
	}
	return b
}

// references 统计每个服务被工作区关联的次数，供休眠和解除关联时判断是否共享
func (l library) references() map[string]int {
	n := map[string]int{}
	for _, w := range l.Work {
		for _, id := range w.Services {
			n[id]++
		}
	}
	return n
}

// check 校验工作区和服务标识、字段限制及依赖关系，确保每个工作区已关联所需的前置服务
func (l library) check() error {
	if len(l.Work) == 0 || l.Catalog == nil {
		return errors.New("工作区索引不完整")
	}
	ids := map[string]bool{}
	for id, v := range l.Catalog {
		if id == "" || id != v.ID {
			return errors.New("服务编号无效")
		}
	}
	for _, w := range l.Work {
		if w.ID == "" || ids[w.ID] {
			return errors.New("工作区编号丢失或重复")
		}
		ids[w.ID] = true
		if w.TrackProject && !filepath.IsAbs(w.Project) {
			return errors.New("请选择项目目录或关闭文档跟踪")
		}
		if strings.TrimSpace(w.Name) == "" || len([]rune(w.Name)) > 50 {
			return errors.New("工作区名称应为 1–50 个字符")
		}
		if len([]rune(w.Note)) > 1500 {
			return errors.New("接续笔记最多 1500 字")
		}
		if len(w.Items) > 400 {
			return errors.New("单个工作区最多 400 个条目")
		}
		order, err := l.Catalog.Order(w.Services)
		if err != nil {
			return err
		}
		for _, id := range order {
			if !slices.Contains(w.Services, id) {
				return errors.New("请先关联全部前置服务")
			}
		}
	}
	return nil
}

// readLibrary 读取并校验不超过 16 MiB 的工作区文件，仅在文件不存在时返回新的默认工作区
func readLibrary(file string) (library, error) {
	var l library
	data, err := d.Read(file, 16<<20)
	if errors.Is(err, os.ErrNotExist) {
		w := workspace{ID: key(), Name: "我的工作区"}
		return library{Work: []workspace{w}, Catalog: svc.Catalog{}}, nil
	}
	if err != nil {
		return l, err
	}
	if err := json.Unmarshal(data, &l); err != nil {
		return l, err
	}
	return l, l.check()
}

// save 校验并编码工作区数据，在大小限制内用临时文件替换原索引
func (l library) save(file string) error {
	if err := l.check(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > 16<<20 {
		return errors.New("现场记录大于 16 MB，请移除不需要的资源")
	}
	return d.Atomic(file, data)
}

// entryFor 将本地路径规范化为绝对路径并按平台规则分类，拒绝将已识别的脚本或可执行文件作为普通文档添加
func entryFor(path string) (as.Entry, error) {
	full, err := filepath.Abs(path)
	if err != nil {
		return as.Entry{}, err
	}
	info, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return as.Entry{}, fmt.Errorf("找不到「%s」，请检查路径", filepath.Base(full))
		}
		if errors.Is(err, os.ErrPermission) {
			return as.Entry{}, fmt.Errorf("无法访问「%s」，请检查读取权限", filepath.Base(full))
		}
		return as.Entry{}, err
	}
	item := as.Entry{Name: filepath.Base(full), Target: full, Kind: as.File}
	if as.IsApplication(full, info) {
		item.Kind = as.Application
	} else if info.IsDir() {
		item.Kind = as.Directory
	} else {
		if !as.IsDocument(full, info) {
			return item, fmt.Errorf("请在「本地服务」中配置脚本或可执行文件")
		}
	}
	return item, item.Validate()
}

// detach 解除工作区与指定服务的关联，拒绝移除仍被依赖的服务，最后一个引用消失时清理配置
func (l *library) detach(i int, id string) error {
	for _, v := range l.Work[i].Services {
		if l.Catalog[v].After == id {
			return fmt.Errorf("请先移除 %s 的依赖", l.Catalog[v].Name)
		}
	}
	l.Work[i].Services = slices.DeleteFunc(l.Work[i].Services, func(v string) bool { return v == id })
	if l.references()[id] == 0 {
		delete(l.Catalog, id)
	}
	return nil
}
