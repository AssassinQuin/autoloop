package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const localConfig = ".autoloop/config/autoloop.json"

func prepareLocal(root string) error {
	dir := filepath.Join(root, ".autoloop")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, ".gitignore")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		if string(b) != "*\n" {
			return fmt.Errorf("init: keep local files private: expected * as the only rule in %s", path)
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString("*\n")
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

const migration = "请先迁移 AutoLoop：配置放入 .autoloop/config/，运行目录放入 .autoloop/state/，更新绑定和脚本并保留 STOP、锁、队列与预算。不要启动新批次。"

func projectRoot(path string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(path)))
}

func configRoot(path string) (string, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	root := projectRoot(abs)
	if filepath.Dir(abs) != filepath.Join(root, ".autoloop", "config") || filepath.Ext(abs) != ".json" {
		return "", fmt.Errorf("%s (%s)", migration, path)
	}
	if _, err := os.Lstat(abs); os.IsNotExist(err) {
		for _, pattern := range []string{"autoloop*.json", ".autoloop*.local.json", "private/autoloop*/queue.json", "private/autoloop*/RUN.lock", "private/autoloop*/STOP", "workdir/queue.json", "workdir/RUN.lock", "workdir/STOP"} {
			matches, e := fs.Glob(os.DirFS(root), pattern)
			if e != nil {
				return "", e
			}
			if len(matches) > 0 {
				return "", fmt.Errorf("%s (%s)", migration, matches[0])
			}
		}
	}
	return root, nil
}
