package main

import (
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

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
		showStartupError(err)
		os.Exit(1)
	}
	defer svc.Close()

	// Clean up any leftover .old binary or temporary staging files from a completed self-update.
	svc.CleanupStaleUpdates()

	if err := ui.RunWithOptions(svc, ui.RunOptions{MemProbeAfter: *memProbe}); err != nil {
		fmt.Fprintf(os.Stderr, "运行界面失败: %v\n", err)
		showStartupError(err)
		os.Exit(1)
	}
}

// showStartupError renders an on-screen error window instead of freezing on a
// blank splash screen (especially important on Android where stderr is hidden).
func showStartupError(err error) {
	fapp := app.NewWithID("org.synack.transfer")
	w := fapp.NewWindow("SynAck Startup Error")
	msg := widget.NewLabel(fmt.Sprintf("初始化握手 SynAck 失败 / Startup Failed:\n\n%v", err))
	msg.Wrapping = fyne.TextWrapWord
	w.SetContent(container.NewVScroll(msg))
	w.Resize(fyne.NewSize(420, 260))
	w.ShowAndRun()
}
