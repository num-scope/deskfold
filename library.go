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

func key() string {
	var b [12]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type workspace struct {
	ID, Name, Note, Project string
	TrackProject            bool
	Items                   []as.Entry
	Services                []string
	LastUsed                time.Time
	Previous                []as.Entry
}

func (w *workspace) trackedProject() string {
	if w.TrackProject {
		return w.Project
	}
	return ""
}
func (w *workspace) snapshot(items []as.Entry) {
	w.Previous = append([]as.Entry{}, w.Items...)
	w.Items = items
}

type library struct {
	Active  string
	Work    []workspace
	Catalog svc.Catalog
}

func (l library) find(id string) int {
	return slices.IndexFunc(l.Work, func(w workspace) bool { return w.ID == id })
}
func (l library) clone() library {
	b := library{Active: l.Active, Work: slices.Clone(l.Work), Catalog: maps.Clone(l.Catalog)}
	for i, w := range b.Work {
		b.Work[i].Items = slices.Clone(w.Items)
		b.Work[i].Services = slices.Clone(w.Services)
	}
	return b
}
func (l library) references() map[string]int {
	n := map[string]int{}
	for _, w := range l.Work {
		for _, id := range w.Services {
			n[id]++
		}
	}
	return n
}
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
	if info.IsDir() {
		item.Kind = as.Directory
		if strings.EqualFold(filepath.Ext(full), ".app") {
			item.Kind = as.Application
		}
	} else {
		if !as.IsDocument(full, info) {
			return item, fmt.Errorf("请在「本地服务」中配置脚本或可执行文件")
		}
	}
	return item, item.Validate()
}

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
