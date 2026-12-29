// 构建时从插件清单读取版本，避免版本缺失时误发开发版。
package main

import (
	"encoding/json"
	"fmt"
	"os"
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

func main() {
	data, err := os.ReadFile(".claude-plugin/plugin.json")
	if err == nil {
		var v string
		v, err = version(data)
		if err == nil {
			fmt.Println(v)
			return
		}
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
