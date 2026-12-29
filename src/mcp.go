// MCP 白名单解析与临时配置生成（驱动器一等机制，平台无关）：
// 格子会话只挂 agent.mcp_allow 名单里的 server，定义由驱动器自己解析——
// 1) user 级 ~/.claude.json 顶层 mcpServers；2) 插件缓存
// ~/.claude/plugins/cache/<org>/<plugin>/<版本>/.claude-plugin/plugin.json 的
// mcpServers（版本 glob 取最高，${CLAUDE_PLUGIN_ROOT} 展开为该版本目录）。
// 路径一律 os.UserHomeDir 展开，不写死任何机器路径。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// home 路径取数走函数变量：生产展开 os.UserHomeDir，测试注入临时目录。
var (
	userClaudeJSONPath = func() string {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(h, ".claude.json")
	}
	pluginsCachePath = func() string {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(h, ".claude", "plugins", "cache")
	}
)

// resolveMCPAllow 按名单逐名解析 server 定义；缺的名字进 missing 并返回错误——
// 调用方必须显性失败（validate 拦下、格子报 infra），绝不静默降级。
func resolveMCPAllow(names []string) (map[string]any, []string, error) {
	if len(names) == 0 {
		return map[string]any{}, nil, nil
	}
	user := readUserMCPServers(userClaudeJSONPath())
	plugins := readPluginMCPServers(pluginsCachePath())
	defs := map[string]any{}
	var missing []string
	for _, n := range names {
		if def, ok := user[n]; ok {
			defs[n] = def
			continue
		}
		if def, ok := plugins[n]; ok {
			defs[n] = def
			continue
		}
		missing = append(missing, n)
	}
	if len(missing) > 0 {
		return defs, missing, fmt.Errorf("mcp_allow: %d server(s) unresolved: %s", len(missing), strings.Join(missing, ", "))
	}
	return defs, nil, nil
}

// readUserMCPServers 读 ~/.claude.json 顶层 mcpServers；文件缺/坏 → 空（让名单走插件层或报缺）。
func readUserMCPServers(path string) map[string]any {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var root struct {
		MCPServers map[string]any `json:"mcpServers"`
	}
	if json.Unmarshal(data, &root) != nil {
		return nil
	}
	return root.MCPServers
}

// readPluginMCPServers 扫缓存里每个插件最高版本的清单并聚合 mcpServers。
// 同名 server 先到先得（插件目录按名排序保证确定性；user 级在 resolveMCPAllow 里更优先）。
func readPluginMCPServers(cacheDir string) map[string]any {
	out := map[string]any{}
	pluginDirs, _ := filepath.Glob(filepath.Join(cacheDir, "*", "*"))
	sort.Strings(pluginDirs)
	for _, pd := range pluginDirs {
		ver := highestVersionDir(pd)
		if ver == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(pd, ver, ".claude-plugin", "plugin.json"))
		if err != nil {
			continue
		}
		var manifest struct {
			MCPServers map[string]any `json:"mcpServers"`
		}
		if json.Unmarshal(data, &manifest) != nil {
			continue
		}
		root := filepath.Join(pd, ver)
		for name, def := range manifest.MCPServers {
			if _, taken := out[name]; !taken {
				out[name] = expandPluginRoot(def, root)
			}
		}
	}
	return out
}

// highestVersionDir 取插件目录下最高的版本子目录名；没有版本目录返回空。
func highestVersionDir(pluginDir string) string {
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		if e.IsDir() && (best == "" || versionLess(best, e.Name())) {
			best = e.Name()
		}
	}
	return best
}

// versionLess 点分段数值比较（2.9.0 < 2.10.0）；遇到非数值段退字典序。
func versionLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		av, bv := 0, 0
		aok, bok := false, false
		if i < len(as) {
			n, err := strconv.Atoi(as[i])
			av, aok = n, err == nil
		}
		if i < len(bs) {
			n, err := strconv.Atoi(bs[i])
			bv, bok = n, err == nil
		}
		if aok && bok {
			if av != bv {
				return av < bv
			}
			continue
		}
		return a < b
	}
	return false
}

// expandPluginRoot 把定义里所有字符串值中的 ${CLAUDE_PLUGIN_ROOT} 换成插件版本目录。
func expandPluginRoot(v any, root string) any {
	switch t := v.(type) {
	case string:
		return strings.ReplaceAll(t, "${CLAUDE_PLUGIN_ROOT}", root)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = expandPluginRoot(e, root)
		}
		return out
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, e := range t {
			m[k] = expandPluginRoot(e, root)
		}
		return m
	default:
		return v
	}
}

// writeTempJSON 在 workdir 下用 os.CreateTemp 写 0600 临时 JSON（平台无关），返回路径。
func writeTempJSON(workdir, pattern string, v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return writeTempData(workdir, pattern, data)
}

func writeTempData(workdir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(workdir, pattern)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}
