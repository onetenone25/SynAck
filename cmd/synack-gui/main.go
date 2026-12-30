package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"synack/internal/service"
	"synack/internal/ui"
)

func main() {
	dataDir := flag.String("data-dir", "", "自定义数据目录（便携/测试用）")
	memProbe := flag.Duration("mem-probe", 0, "诊断模式：空闲指定时长后打印 Go 内存统计并自动退出（如 5s）")
	flag.Parse()

	// Apply conservative memory tuning unless the user explicitly configured Go env vars.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(128 << 20)
	}

	svc, err := service.NewApp(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化握手 SynAck 失败: %v\n", err)
		os.Exit(1)
	}
	defer svc.Close()

	if err := ui.RunWithOptions(svc, ui.RunOptions{MemProbeAfter: *memProbe}); err != nil {
		fmt.Fprintf(os.Stderr, "运行界面失败: %v\n", err)
		os.Exit(1)
	}
}
