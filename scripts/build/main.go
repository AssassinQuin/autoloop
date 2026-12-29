// 在仓库根目录运行 go run ./scripts/build。只打包清单中的文件，不递归复制项目现场。
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const root = "dist/autoloop"

var platforms = []struct{ os, arch, name string }{
	{"darwin", "arm64", "autoloop"},
	{"darwin", "amd64", "autoloop-darwin-amd64"},
	{"windows", "amd64", "autoloop.exe"},
	{"linux", "amd64", "autoloop-linux-amd64"},
	{"linux", "arm64", "autoloop-linux-arm64"},
}

var files = []string{
	".claude-plugin/plugin.json", ".claude-plugin/marketplace.json",
	"skills/autoloop/SKILL.md", "templates/agents/autoloop-coder.md", "templates/agents/autoloop-reviewer.md",
	"docs/design.md", "docs/binding-template.md", "docs/binding-autoloop.md", "rules.md", "README.md", "LICENSE",
}

type manifest struct {
	Version  string            `json:"version"`
	Source   string            `json:"source"`
	Binaries map[string]string `json:"binaries"`
}

// 使用同目录临时文件替换，正在跑的驱动器继续用旧 inode。
func publish(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".release-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func sourceID() (string, error) {
	h := sha256.New()
	for _, pattern := range []string{"go.mod", "assets.go", "src/*.go", "scripts/build/*.go", "scripts/version/*.go", "rules.md", "docs/binding-template.md", "templates/agents/*.md"} {
		paths, err := filepath.Glob(pattern)
		if err != nil || len(paths) == 0 {
			return "", fmt.Errorf("missing inputs for %s", pattern)
		}
		sort.Strings(paths)
		for _, p := range paths {
			if strings.HasSuffix(p, "_test.go") {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(h, "%s %x\n", filepath.ToSlash(p), sha256.Sum256(b))
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func release(check bool) error {
	version, err := exec.Command("go", "run", "./scripts/version").Output()
	if err != nil {
		return fmt.Errorf("read version: %w", err)
	}
	id, err := sourceID()
	if err != nil {
		return err
	}
	m := manifest{strings.TrimSpace(string(version)), id, map[string]string{}}
	var hash string
	if !check {
		out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
		if err != nil {
			return err
		}
		hash = strings.TrimSpace(string(out))
		dirty, err := exec.Command("git", "status", "--porcelain", "--", "go.mod", "assets.go", "src", "scripts", "rules.md", "templates", "docs/binding-template.md", ".claude-plugin/plugin.json").Output()
		if err != nil {
			return err
		}
		if len(dirty) > 0 {
			hash += "-dirty"
		}
	}
	for _, p := range platforms {
		if !check {
			buildPath := filepath.Join("dist-bin", p.os+"-"+p.arch, "autoloop"+filepath.Ext(p.name))
			if err := os.MkdirAll(filepath.Dir(buildPath), 0755); err != nil {
				return err
			}
			cmd := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-ldflags", "-s -w -X main.driverVersion="+m.Version+" -X main.driverHash="+hash, "-o", buildPath, "./src")
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+p.os, "GOARCH="+p.arch)
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return err
			}
			fmt.Println("built", p.os, p.arch)
		}
	}
	for _, p := range platforms {
		path := filepath.Join(root, "bin", p.name)
		input := path
		if !check {
			input = filepath.Join("dist-bin", p.os+"-"+p.arch, "autoloop"+filepath.Ext(p.name))
		}
		data, err := os.ReadFile(input)
		if err != nil {
			return err
		}
		if !check {
			if err := publish(path, data, 0755); err != nil {
				return err
			}
			// 本仓库的开发入口与当前平台发行物一致，项目私有副本不在这里更新。
			if p.os == runtime.GOOS && p.arch == runtime.GOARCH {
				if err := publish(filepath.Join("bin", "autoloop"+filepath.Ext(p.name)), data, 0755); err != nil {
					return err
				}
			}
		} else if runtime.GOOS != "windows" && p.os != "windows" {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0111 == 0 {
				return fmt.Errorf("not executable: %s", path)
			}
		}
		m.Binaries[p.name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		path := filepath.Join(root, f)
		if check {
			existing, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(existing, b) {
				return fmt.Errorf("stale plugin file %s", path)
			}
		} else if err := publish(path, b, 0644); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	path := filepath.Join(root, "release.json")
	if check {
		current, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(b, current) {
			return fmt.Errorf("release does not match current source, version or binaries")
		}
	} else if err := publish(path, b, 0644); err != nil {
		return err
	}
	fmt.Println("autoloop", m.Version, "source", m.Source[:12])
	return nil
}

func main() {
	check := flag.Bool("check", false, "核对源文件、版本、二进制和插件资源")
	flag.Parse()
	if err := release(*check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
