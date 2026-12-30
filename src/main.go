// autoloop 驱动器入口：子命令分发与全局 -c 配置旗标。
// 子命令集：init | review | confirm | validate | preflight | queue | run | status | stop | wx | notify-test | version。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// driverVersion / driverHash 由 Go 发布工具从 plugin.json 与 git commit 注入；
// go build 直编时为 dev / none——版本分析以运行二进制自报为准，不凭路径猜。
var (
	driverVersion = "dev"
	driverHash    = "none"
)

// cfgPath 是全局配置路径，由 -c 指定，仅使用工作树内的隐藏配置。
var cfgPath = localConfig

func main() {
	args := os.Args[1:]
	// 逐个扫描前置旗标，只认 -c <path>；其余留给子命令自己解析
	for len(args) > 0 {
		if args[0] == "-c" {
			if len(args) < 2 {
				fmt.Fprintln(os.Stderr, "flag -c requires a path")
				os.Exit(2)
			}
			cfgPath = args[1]
			args = args[2:]
			continue
		}
		break
	}
	if len(args) == 0 {
		usage()
		os.Exit(2)
	}
	var err error
	switch args[0] {
	case "init":
		err = cmdInit(args[1:])
	case "review", "confirm":
		err = cmdApproval(args[0], args[1:])
	case "validate":
		err = cmdValidate(args[1:])
	case "preflight":
		err = cmdPreflight(args[1:])
	case "queue":
		err = cmdQueue(args[1:])
	case "run":
		err = cmdRun(args[1:])
	case "status":
		err = cmdStatus(args[1:])
	case "stop":
		err = cmdStop(args[1:])
	case "wx":
		err = cmdWX(args[1:])
	case "notify-test":
		err = cmdNotifyTest(args[1:])
	case "version", "--version":
		fmt.Printf("autoloop %s (commit %s)\n", driverVersion, driverHash)
		fmt.Printf("platform %s/%s\n", runtime.GOOS, runtime.GOARCH)
		if exe, e := os.Executable(); e == nil {
			fmt.Println(exe)
			if data, e := os.ReadFile(filepath.Join(filepath.Dir(exe), "..", ".claude-plugin", "plugin.json")); e == nil {
				var plugin struct{ Name, Version string }
				if json.Unmarshal(data, &plugin) == nil && plugin.Name == "autoloop" && plugin.Version != driverVersion {
					err = fmt.Errorf("plugin version %s differs from driver %s", plugin.Version, driverVersion)
				}
			}
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		usage()
		os.Exit(2)
	}
	if err == errDecisionRequired {
		os.Exit(3)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: autoloop [-c <config>] init|review|confirm|validate|preflight|queue|run|status|stop|wx|notify-test|version")
}
