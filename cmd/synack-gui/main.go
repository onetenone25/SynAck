package main

import (
	"flag"
	"fmt"
	"os"

	"synack/internal/service"
	"synack/internal/ui"
)

func main() {
	dataDir := flag.String("data-dir", "", "自定义数据目录（便携/测试用）")
	flag.Parse()

	svc, err := service.NewApp(*dataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化握手 SynAck 失败: %v\n", err)
		os.Exit(1)
	}
	defer svc.Close()

	if err := ui.Run(svc); err != nil {
		fmt.Fprintf(os.Stderr, "运行界面失败: %v\n", err)
		os.Exit(1)
	}
}
