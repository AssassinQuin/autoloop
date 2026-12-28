// autoloop 驱动器入口：子命令分发与全局 -c 配置旗标。
// 子命令集：validate | preflight | queue | run | status | stop。
package main

import (
	"context"
	"fmt"
	"os"
)

// cfgPath 是全局配置路径，由 -c 指定，缺省当前目录的 autoloop.json。
var cfgPath = "autoloop.json"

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
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: autoloop [-c <config>] validate|preflight|queue|run|status|stop")
}

// 以下为占位实现，随任务逐个替换（run 已接：e2e 走二进制）。
func cmdValidate(args []string) error  { return errNotImpl("validate") }
func cmdPreflight(args []string) error { return errNotImpl("preflight") }
func cmdQueue(args []string) error     { return errNotImpl("queue") }
func cmdRun(args []string) error       { return Run(context.Background(), cfgPath) }
func cmdStatus(args []string) error    { return errNotImpl("status") }
func cmdStop(args []string) error      { return errNotImpl("stop") }

func errNotImpl(name string) error {
	return fmt.Errorf("%s: not implemented yet", name)
}
