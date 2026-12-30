// 构建时从插件清单读取版本，避免版本缺失时误发开发版。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
)

func version(data []byte) (string, error) {
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", err
	}
	if !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]+)?$`).MatchString(manifest.Version) {
		return "", fmt.Errorf("invalid plugin version %q", manifest.Version)
	}
	return manifest.Version, nil
}

// 次版本和补丁位逢六进一。主版本是无上限的十进制计数器。
func nextVersion(current string) (string, error) {
	if current == "0.10.0" {
		return "1.0.0", nil
	}
	parts := regexp.MustCompile(`^(0|[1-9][0-9]*)\.([0-5])\.([0-5])$`).FindStringSubmatch(current)
	if parts == nil {
		return "", fmt.Errorf("无法递增 %q，需要三段正式版本号，后两段取 0 到 5", current)
	}
	major, _ := new(big.Int).SetString(parts[1], 10)
	step := int(parts[2][0]-'0')*6 + int(parts[3][0]-'0') + 1
	if step == 36 {
		major.Add(major, big.NewInt(1))
		step = 0
	}
	return fmt.Sprintf("%s.%d.%d", major, step/6, step%6), nil
}

func readVersion(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return version(data)
}

// 上一次递增还没有对应的发行包时，要求重试构建，避免失败重跑跳号。
func bump(path, release string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	current, err := version(data)
	if err != nil {
		return "", err
	}
	last, err := readVersion(release)
	if err != nil {
		return "", err
	}
	if last != current {
		return "", fmt.Errorf("清单 %s 与发行包 %s 不一致，请核对并完成当前构建，未递增版本", current, last)
	}
	next, err := nextVersion(current)
	if err != nil {
		return "", err
	}
	// 只替换版本值，保留其余字段、顺序和格式。
	pattern := regexp.MustCompile(`("version"\s*:\s*")` + regexp.QuoteMeta(current) + `"`)
	if len(pattern.FindAllIndex(data, -1)) != 1 {
		return "", fmt.Errorf("无法唯一定位 version 字段")
	}
	updated := pattern.ReplaceAll(data, []byte("${1}"+next+"\""))
	if v, err := version(updated); err != nil || v != next {
		return "", fmt.Errorf("更新后版本校验失败")
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".version-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(updated); err == nil {
		err = f.Chmod(0644)
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	return next, nil
}

func main() {
	advance := flag.Bool("bump", false, "正式发布前按逢六进一规则递增版本")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	const plugin = ".claude-plugin/plugin.json"
	var v string
	var err error
	if *advance {
		v, err = bump(plugin, "dist/autoloop/release.json")
	} else {
		v, err = readVersion(plugin)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(v)
}
