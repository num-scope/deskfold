// Package desktop holds small file and display utilities for this application.
package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func Support(name string) (string, error) {
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "NumScope", name)
	return dir, os.MkdirAll(dir, 0700)
}

// Atomic writes next to the destination so an interrupted save leaves the old copy intact.
func Atomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".numscope-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func Save(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return Atomic(path, append(data, '\n'))
}

func Read(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if int64(len(b)) > maxBytes {
		return nil, errors.New("文件超过大小限制")
	}
	return b, err
}

func Choose(win *mygo.Window, options mygo.OpenDialogOptions, use func([]string)) {
	c := ui.Current()
	options.Parent = win
	go func() {
		paths, err := mygo.Dialog.Open(options)
		if err != nil {
			mygo.Dialog.Error("打开失败", err.Error())
			return
		}
		if len(paths) > 0 {
			c.Post(func() { use(paths) })
		}
	}()
}

func Export(win *mygo.Window, title, filename string, data []byte, done func(string)) {
	c := ui.Current()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: win, Title: title, DefaultPath: filename})
		if err == nil && path == "" {
			return
		}
		if err == nil {
			err = Atomic(path, data)
		}
		if err != nil {
			mygo.Dialog.Error("导出失败", err.Error())
			return
		}
		c.Post(func() { done(fmt.Sprintf("已保存到 %s", path)) })
	}()
}
