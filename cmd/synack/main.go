package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"synack/internal/handshake"
	"synack/internal/manifest"
	"synack/internal/platform"
	"synack/internal/service"
	"synack/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	// Global context cancelled on Ctrl+C / SIGTERM so no background processes remain (Section 14).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch sub {
	case "info":
		runInfo(args)
	case "receive", "recv":
		runReceive(ctx, args)
	case "send":
		runSend(ctx, args)
	case "scan":
		runScan(ctx, args)
	case "trust":
		runTrust(args)
	case "version", "-v", "--version":
		fmt.Printf("%s %s (协议 %s)\n", version.AppName, version.AppVersion, version.ProtocolVersion)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", sub)
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`握手 SynAck %s（阶段 1 · 局域网 MVP）
跨平台加密直连文件传输工具（GPL-3.0 · 零自建服务器 · 永不跳过验证）

用法:
  synack info                              查看本机身份、局域网/IPv6 地址与数据目录（不联网）
  synack receive [选项]                    开启接收模式，等待对方握手并传输文件/文件夹
      --discoverable                       开启局域网可被发现广播（默认关闭）
      --port <端口>                        指定监听端口（默认 0 = 在 49152-65535 自动选取）
      --concurrency <2-8>                  并发连接数（默认 4）
      --limit-mb <MB/s>                    限速（默认 0 = 不限速）
      --save-dir <目录>                    文件保存目录（默认使用 config.json 配置）
      --data-dir <目录>                    指定独立数据目录（便携/同机双实例测试用）
  synack scan [选项]                       扫描局域网内已开启「可被发现」的设备
      --timeout <时长>                     扫描时长（默认 4s）
  synack send <文件或文件夹...> [选项]     发送单个/多个文件或整个文件夹给局域网设备
      --to <IP:端口>                       直接指定接收端地址（如 192.168.1.20:49152）
      --scan                               先扫描局域网设备再选择发送目标
      --concurrency <2-8>                  并发连接数（默认 4）
      --limit-mb <MB/s>                    限速（默认 0 = 不限速）
      --data-dir <目录>                    指定独立数据目录（便携/同机双实例测试用）
  synack trust list                        查看已信任设备列表（TOFU）
  synack trust rename <设备ID> <新名称>    重命名已信任设备
  synack trust remove <设备ID>             移除已信任设备（撤销信任）
`, version.AppVersion)
}

func runInfo(args []string) {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args)

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	fmt.Printf("=== 握手 SynAck %s (协议 %s) ===\n", version.AppVersion, version.ProtocolVersion)
	fmt.Printf("设备名称: %s\n", app.Config.DeviceName)
	fmt.Printf("设备 ID : %s\n", app.Identity.DeviceID())
	fmt.Printf("公钥指纹: %s\n", app.Identity.Fingerprint())
	fmt.Printf("配置目录: %s (便携模式: %v)\n", app.Paths.ConfigDir, app.Paths.Portable)
	fmt.Printf("日志目录: %s\n", app.Paths.LogDir)
	fmt.Printf("保存目录: %s\n", app.Config.SaveDir)
	fmt.Printf("已信任数: %d\n", len(app.TrustStore.List()))

	addrs, err := platform.EnumerateLocalAddresses()
	if err == nil && len(addrs) > 0 {
		fmt.Println("本机可用地址（本地枚举，未联网）:")
		for _, a := range addrs {
			kind := "IPv4"
			if a.IsIPv6 {
				kind = "IPv6"
			}
			scope := "局域网"
			if a.IsGlobal {
				scope = "公网"
			}
			fmt.Printf("  - [%s/%s] %s (%s)\n", kind, scope, a.IP.String(), a.Interface)
		}
	}
}

func runReceive(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("receive", flag.ExitOnError)
	port := fs.Int("port", 0, "TCP 监听端口（0=自动选取 49152-65535）")
	discoverable := fs.Bool("discoverable", false, "是否开启局域网可被发现广播（默认关闭）")
	concurrency := fs.Int("concurrency", 0, "并发连接数（2-8，0=使用配置默认值4）")
	limitMB := fs.Float64("limit-mb", 0, "限速 MB/s（0=不限速）")
	saveDir := fs.String("save-dir", "", "保存目录")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	once := fs.Bool("once", false, "接收完一次传输后退出")
	_ = fs.Parse(args)

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	stdin := bufio.NewReader(os.Stdin)
	evCh, unsub := app.Subscribe()
	defer unsub()
	go renderEvents(evCh)

	_, err = app.ListenAndReceive(ctx, service.ReceiveConfig{
		ListenPort:       *port,
		Discoverable:     *discoverable,
		SaveDir:          *saveDir,
		Concurrency:      *concurrency,
		RateLimitBPS:     int64(*limitMB * 1024 * 1024),
		StopAfterOneFile: *once,
		OnListening: func(_ string, tcpPort int) {
			fmt.Printf("\n[接收就绪] 本机: %s (指纹 %s)\n", app.Config.DeviceName, app.Identity.Fingerprint())
			fmt.Printf("监听 TCP 端口: %d | 局域网广播: %v\n", tcpPort, *discoverable)
			if addrs, err := platform.EnumerateLocalAddresses(); err == nil {
				for _, a := range addrs {
					if !a.IsIPv6 {
						fmt.Printf("局域网直连地址: %s:%d\n", a.IP.String(), tcpPort)
					}
				}
			}
			fmt.Printf("同机测试地址  : 127.0.0.1:%d\n", tcpPort)
			fmt.Println("按 Ctrl+C 停止接收并退出...")
		},
		Verify: func(_ context.Context, req handshake.VerifyRequest) (bool, error) {
			return promptVerify(stdin, req)
		},
		AcceptManifest: func(_ context.Context, peerName string, m manifest.Manifest) (bool, error) {
			return promptAcceptManifest(stdin, peerName, m)
		},
	})
	if err != nil {
		fatal(err)
	}
}

func runScan(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	timeout := fs.Duration("timeout", 4*time.Second, "扫描时长")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args)

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	fmt.Printf("正在扫描局域网内已开启「可被发现」的握手设备（%s）...\n", *timeout)
	peers, err := app.ScanLAN(ctx, 0, *timeout)
	if err != nil {
		fatal(err)
	}
	if len(peers) == 0 {
		fmt.Println("未发现附近设备。请确认接收端已运行 `synack receive --discoverable` 且在同一 Wi-Fi/局域网。")
		return
	}
	fmt.Printf("发现 %d 台设备:\n", len(peers))
	for i, p := range peers {
		fmt.Printf("  [%d] %s (指纹 %s)  地址: %s  协议: %s\n", i+1, p.DeviceName, p.PubKeyFP, p.Addr(), p.ProtocolVersion)
	}
}

func runSend(ctx context.Context, args []string) {
	var paths []string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flagArgs = args[i:]
			break
		}
		paths = append(paths, args[i])
	}
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "用法: synack send <文件或文件夹...> --to <IP:端口>  或  --scan")
		os.Exit(1)
	}

	fs := flag.NewFlagSet("send", flag.ExitOnError)
	target := fs.String("to", "", "目标接收端地址，例如 192.168.1.20:49152")
	scanFirst := fs.Bool("scan", false, "扫描局域网设备并交互选择")
	concurrency := fs.Int("concurrency", 0, "并发连接数（2-8，0=使用配置默认值4）")
	limitMB := fs.Float64("limit-mb", 0, "限速 MB/s（0=不限速）")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(flagArgs)

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	stdin := bufio.NewReader(os.Stdin)
	targetAddr := strings.TrimSpace(*target)

	if targetAddr == "" && *scanFirst {
		fmt.Println("正在扫描局域网设备（4 秒）...")
		peers, err := app.ScanLAN(ctx, 0, 4*time.Second)
		if err != nil {
			fatal(err)
		}
		if len(peers) == 0 {
			fatal(fmt.Errorf("未发现局域网设备，请改用 --to <IP:端口>"))
		}
		for i, p := range peers {
			fmt.Printf("  [%d] %s (指纹 %s)  %s\n", i+1, p.DeviceName, p.PubKeyFP, p.Addr())
		}
		fmt.Print("请输入目标编号: ")
		line, _ := stdin.ReadString('\n')
		idx, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil || idx < 1 || idx > len(peers) {
			fatal(fmt.Errorf("编号无效"))
		}
		targetAddr = peers[idx-1].Addr()
	}

	if targetAddr == "" {
		fatal(fmt.Errorf("请指定目标地址：--to <IP:端口> 或使用 --scan"))
	}

	evCh, unsub := app.Subscribe()
	defer unsub()
	go renderEvents(evCh)

	m, err := app.SendPaths(ctx, targetAddr, paths, service.SendConfig{
		Concurrency:  *concurrency,
		RateLimitBPS: int64(*limitMB * 1024 * 1024),
	}, func(_ context.Context, req handshake.VerifyRequest) (bool, error) {
		return promptVerify(stdin, req)
	})
	if err != nil {
		fatal(err)
	}
	fmt.Printf("\n[发送成功] 共 %d 个文件（总大小 %s）\n", len(m.Files), formatBytes(m.TotalSize()))
}

func runTrust(args []string) {
	fs := flag.NewFlagSet("trust", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "自定义数据目录")

	if len(args) == 0 {
		fmt.Println("用法: synack trust list | rename <设备ID> <新名称> | remove <设备ID>")
		return
	}
	action := args[0]
	_ = fs.Parse(args[1:])
	rest := fs.Args()

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	switch action {
	case "list":
		list := app.TrustStore.List()
		if len(list) == 0 {
			fmt.Println("当前没有已信任设备。")
			return
		}
		fmt.Printf("已信任设备 (%d):\n", len(list))
		for _, d := range list {
			fmt.Printf("  - ID: %s | 名称: %s | 指纹: %s | 上次见面: %s\n",
				d.DeviceID, d.Name, d.Fingerprint, d.LastSeen.Local().Format("2006-01-02 15:04:05"))
		}
	case "rename":
		if len(rest) < 2 {
			fatal(fmt.Errorf("用法: synack trust rename <设备ID> <新名称>"))
		}
		if err := app.TrustStore.Rename(rest[0], rest[1]); err != nil {
			fatal(err)
		}
		fmt.Println("已重命名。")
	case "remove":
		if len(rest) < 1 {
			fatal(fmt.Errorf("用法: synack trust remove <设备ID>"))
		}
		if err := app.TrustStore.Remove(rest[0]); err != nil {
			fatal(err)
		}
		fmt.Println("已移除该设备的信任记录。")
	default:
		fatal(fmt.Errorf("未知 trust 子命令: %s", action))
	}
}

func promptVerify(r *bufio.Reader, req handshake.VerifyRequest) (bool, error) {
	fmt.Println("\n========================================")
	fmt.Println("         握手安全验证（请核对双方一致）")
	fmt.Println("========================================")
	if req.KeyChanged {
		fmt.Println("【警告】该设备 ID 的公钥已发生变化！请务必当面/电话核对！")
	}
	fmt.Printf("对方设备  : %s (指纹 %s)\n", req.PeerName, req.PeerFingerprint)
	fmt.Printf("连接地址  : %s (局域网: %v)\n", req.RemoteAddr, req.IsLAN)
	fmt.Printf("12 位验证码:  %s\n", req.VerificationCode)
	fmt.Println("----------------------------------------")
	if req.Role == handshake.RoleListener {
		fmt.Print("核对无误后输入 y【接受】，否则输入 n【拒绝】: ")
	} else {
		fmt.Print("核对无误后输入 y【确认】，否则输入 n【拒绝】: ")
	}
	line, err := r.ReadString('\n')
	if err != nil {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}

func promptAcceptManifest(r *bufio.Reader, peerName string, m manifest.Manifest) (bool, error) {
	fmt.Println("\n----------------------------------------")
	fmt.Printf("收到来自 [%s] 的传输请求:\n", peerName)
	if len(m.Files) == 1 {
		f := m.Files[0]
		fmt.Printf("  文件名: %s\n", f.RelPath)
		fmt.Printf("  大小  : %s (%d 字节)\n", formatBytes(f.Size), f.Size)
	} else {
		fmt.Printf("  文件数: %d 个文件\n", len(m.Files))
		fmt.Printf("  总大小: %s (%d 字节)\n", formatBytes(m.TotalSize()), m.TotalSize())
		limit := len(m.Files)
		if limit > 5 {
			limit = 5
		}
		for i := 0; i < limit; i++ {
			fmt.Printf("    - %s (%s)\n", m.Files[i].RelPath, formatBytes(m.Files[i].Size))
		}
		if len(m.Files) > limit {
			fmt.Printf("    ... 及另外 %d 个文件\n", len(m.Files)-limit)
		}
	}
	fmt.Print("是否接收？输入 y【接收】 / n【拒绝】: ")
	line, err := r.ReadString('\n')
	if err != nil {
		return false, err
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes", nil
}

func renderEvents(ch <-chan service.Event) {
	var lastPrint time.Time
	for ev := range ch {
		switch ev.Kind {
		case service.EventProgress:
			if ev.Progress == nil {
				continue
			}
			p := ev.Progress
			if p.State == "completed" || time.Since(lastPrint) >= 150*time.Millisecond {
				lastPrint = time.Now()
				fmt.Printf("\r[%s] %s  %.1f%%  (%s / %s)  %.1f MB/s  [%d连接]   ",
					p.State, p.FileName, p.Percent,
					formatBytes(p.BytesDone), formatBytes(p.TotalBytes),
					p.SpeedBPS/(1024*1024), p.ActiveConns)
				if p.State == "completed" {
					fmt.Println()
				}
			}
		case service.EventError:
			fmt.Fprintf(os.Stderr, "\n[错误] %s\n", ev.Message)
		}
	}
}

func formatBytes(b int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case b >= gb:
		return fmt.Sprintf("%.2f GB", float64(b)/gb)
	case b >= mb:
		return fmt.Sprintf("%.2f MB", float64(b)/mb)
	case b >= kb:
		return fmt.Sprintf("%.1f KB", float64(b)/kb)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "错误: %v\n", err)
	os.Exit(1)
}
