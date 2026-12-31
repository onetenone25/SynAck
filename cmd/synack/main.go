package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"synack/internal/handshake"
	"synack/internal/logx"
	"synack/internal/manifest"
	"synack/internal/netconnect"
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
	case "stun-check":
		runStunCheck(ctx, args)
	case "trust":
		runTrust(args)
	case "history":
		runHistory(args)
	case "diag":
		runDiag(args)
	case "check-update", "update":
		runCheckUpdate(ctx, args, sub == "update")
	case "share":
		runBrowserShare(ctx, args)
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
	fmt.Printf(`握手 SynAck %s
跨平台加密直连文件传输工具（GPL-3.0 · 零自建服务器 · 永不跳过验证）

用法:
  synack info                              查看本机身份、局域网/IPv6 地址与数据目录（不联网）
  synack receive [选项]                    开启接收模式，等待对方握手并传输文件/文件夹
      --discoverable                       开启局域网可被发现广播（默认关闭）
      --remote                             异地接收模式：生成连接码并强制每次人工 12 位验证
      --bypass-stun                        完全禁用 STUN（零 STUN 报文）
      --stun <host:port>                   指定 STUN 服务器（逗号分隔多个）
      --port <端口>                        指定监听端口（默认 0 = 在 49152-65535 自动选取）
      --concurrency <2-8>                  并发连接数（默认 4）
      --limit-mb <MB/s>                    限速（默认 0 = 不限速）
      --save-dir <目录>                    文件保存目录（默认使用 config.json 配置）
      --data-dir <目录>                    指定独立数据目录（便携/同机双实例测试用）
  synack scan [选项]                       扫描局域网内已开启「可被发现」的设备
      --timeout <时长>                     扫描时长（默认 4s）
  synack stun-check [选项]                 显式触发一次 STUN/NAT 探测（绝不自动运行）
      --stun <host:port>                   指定 STUN 服务器（逗号分隔多个）
      --data-dir <目录>                    指定独立数据目录
  synack send <文件或文件夹...> [选项]     发送单个/多个文件或整个文件夹给设备
      --to <IP:端口>                       直接指定接收端地址（如 192.168.1.20:49152）
      --code <Base32连接码>                异地连接码（IPv6 优先阶梯 + 降级兜底）
      --manual <IP:端口>                   手动地址+端口（第 4 级兜底，配合 --code）
      --bypass-stun                        完全禁用 STUN（零 STUN 报文）
      --scan                               先扫描局域网设备再选择发送目标
      --concurrency <2-8>                  并发连接数（默认 4）
      --limit-mb <MB/s>                    限速（默认 0 = 不限速）
      --data-dir <目录>                    指定独立数据目录（便携/同机双实例测试用）
  synack trust list                        查看已信任设备列表（TOFU）
  synack trust rename <设备ID> <新名称>    重命名已信任设备
  synack trust remove <设备ID>             移除已信任设备（撤销信任）
  synack history list | clear              查看或清空传输记录
  synack diag export [--out <zip路径>]     一键导出诊断包（含日志/IPv6/配置，绝不含私钥）
  synack diag mark "<备注>"                在日志中插入「开始复现」时间戳标记
  synack check-update [--apply]            检查 GitHub Releases 最新版本（加 --apply 自动下载校验并干净升级）
  synack update                            从 GitHub Releases 自动拉取最新版校验并干净升级
  synack share <文件路径> [--port <端口>]  浏览器接收备选入口（一次性随机口令链接，Ctrl+C 即停）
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

	st := platform.InspectIPv6Status()
	fmt.Printf("IPv6 就绪: %s\n", st.Summary)
	if len(st.GlobalIPv6Addrs) > 0 {
		fmt.Printf("  公网 IPv6: %s\n", strings.Join(st.GlobalIPv6Addrs, ", "))
	}
	if len(st.LANIPv4Addrs) > 0 {
		fmt.Printf("  局域网 IPv4: %s\n", strings.Join(st.LANIPv4Addrs, ", "))
	}

	addrs, err := platform.EnumerateLocalAddresses()
	if err == nil && len(addrs) > 0 {
		fmt.Println("本机可用地址（本地枚举，未联网）:")
		for _, a := range addrs {
			kind := "IPv4"
			if a.IsIPv6 {
				kind = "IPv6"
			}
			scope := "局域网"
			switch {
			case a.IsVirtual:
				scope = "虚拟网卡"
			case a.IsGlobal:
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
	remote := fs.Bool("remote", false, "异地接收模式：生成连接码并强制每次人工 12 位验证")
	bypassSTUN := fs.Bool("bypass-stun", false, "完全禁用 STUN（零 STUN 报文）")
	stun := fs.String("stun", "", "指定 STUN 服务器 host:port（逗号分隔多个）")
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
		ListenPort:        *port,
		Discoverable:      *discoverable,
		SaveDir:           *saveDir,
		Concurrency:       *concurrency,
		RateLimitBPS:      int64(*limitMB * 1024 * 1024),
		StopAfterOneFile:  *once,
		ForceRemoteVerify: *remote,
		OnListening: func(_ string, tcpPort int) {
			fmt.Printf("\n[接收就绪] 本机: %s (指纹 %s)\n", app.Config.DeviceName, app.Identity.Fingerprint())
			fmt.Printf("监听 TCP 端口: %d | 局域网广播: %v | 异地模式: %v\n", tcpPort, *discoverable, *remote)
			if *remote {
				printConnectCode(app, tcpPort, *stun, *bypassSTUN)
			} else if addrs, err := platform.EnumerateLocalAddresses(); err == nil {
				for _, a := range addrs {
					if a.IsVirtual {
						continue // Hide virtual TUN/reserved NICs from direct-LAN candidates.
					}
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
	codeText := fs.String("code", "", "异地连接码（Base32），IPv6 优先阶梯 + 降级兜底")
	manualAddr := fs.String("manual", "", "手动地址 IP:端口（第 4 级兜底，配合 --code）")
	bypassSTUN := fs.Bool("bypass-stun", false, "完全禁用 STUN（零 STUN 报文）")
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
	evCh, unsub := app.Subscribe()
	defer unsub()
	go renderEvents(evCh)

	verifyFn := func(_ context.Context, req handshake.VerifyRequest) (bool, error) {
		return promptVerify(stdin, req)
	}

	// Connect Code path: strict IPv6 -> LAN -> STUN -> Manual ladder + fallback.
	if c := strings.TrimSpace(*codeText); c != "" {
		m, report, err := app.SendWithConnectCode(ctx, c, paths, service.RemoteSendConfig{
			Concurrency:  *concurrency,
			RateLimitBPS: int64(*limitMB * 1024 * 1024),
			ManualAddr:   strings.TrimSpace(*manualAddr),
			BypassSTUN:   *bypassSTUN,
		}, verifyFn)
		if err != nil {
			fatal(err)
		}
		printDialReport(report)
		fmt.Printf("\n[发送成功] 共 %d 个文件（总大小 %s）\n", len(m.Files), formatBytes(m.TotalSize()))
		return
	}

	targetAddr := strings.TrimSpace(*target)

	if targetAddr == "" && *scanFirst {
		fmt.Println("正在扫描局域网设备（4 秒）...")
		peers, err := app.ScanLAN(ctx, 0, 4*time.Second)
		if err != nil {
			fatal(err)
		}
		if len(peers) == 0 {
			fatal(fmt.Errorf("未发现局域网设备，请改用 --to <IP:端口> 或 --code <连接码>"))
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
		targetAddr = strings.TrimSpace(*manualAddr)
	}
	if targetAddr == "" {
		fatal(fmt.Errorf("请指定目标：--code <连接码>、--to <IP:端口> 或 --scan"))
	}

	m, err := app.SendPaths(ctx, targetAddr, paths, service.SendConfig{
		Concurrency:  *concurrency,
		RateLimitBPS: int64(*limitMB * 1024 * 1024),
	}, verifyFn)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("\n[发送成功] 共 %d 个文件（总大小 %s）\n", len(m.Files), formatBytes(m.TotalSize()))
}

func runStunCheck(ctx context.Context, args []string) {
	fs := flag.NewFlagSet("stun-check", flag.ExitOnError)
	stun := fs.String("stun", "", "指定 STUN 服务器 host:port（逗号分隔多个）")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args)

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	var servers []string
	if *stun != "" {
		for _, s := range strings.Split(*stun, ",") {
			if t := strings.TrimSpace(s); t != "" {
				servers = append(servers, t)
			}
		}
	}
	if len(servers) == 0 {
		if len(app.Config.STUNServers) > 0 {
			servers = app.Config.STUNServers
		} else {
			servers = netconnect.DefaultSTUNServers
		}
	}

	fmt.Printf("正在探测 NAT 类型与公网出口（STUN 服务器: %s）...\n", strings.Join(servers, ", "))
	res, err := app.STUNCheck(ctx, servers)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("NAT 分类: %s\n", res.Classification)
	if res.PublicAddr != "" {
		fmt.Printf("公网地址: %s\n", res.PublicAddr)
	}
	fmt.Printf("说明: %s\n", res.Explanation)
	if len(res.ProbedServers) > 0 {
		fmt.Printf("可用服务器: %s\n", strings.Join(res.ProbedServers, ", "))
	}
}

// printConnectCode generates and prints the signed Connect Code (Base32 text,
// 12-digit short code, expiry) plus IPv6/NAT readiness tips for `receive --remote`.
func printConnectCode(app *service.App, tcpPort int, stunFlag string, bypassSTUN bool) {
	var stunServers []string
	if stunFlag != "" {
		for _, s := range strings.Split(stunFlag, ",") {
			if t := strings.TrimSpace(s); t != "" {
				stunServers = append(stunServers, t)
			}
		}
	}
	enableSTUN := !bypassSTUN
	code, cands, nat, err := app.GenerateConnectCode(tcpPort, service.RemoteCodeOptions{
		EnableSTUN: enableSTUN,
		BypassSTUN: bypassSTUN,
		STUNServers: stunServers,
	})
	if err != nil {
		fmt.Printf("[警告] 生成连接码失败: %v\n", err)
		return
	}
	b32, _ := code.EncodeBase32()

	fmt.Println("\n========== 异地连接码（5 分钟有效）==========")
	fmt.Println(b32)
	fmt.Println("---------------------------------------------")
	fmt.Printf("12 位短码: %s\n", code.ShortCode12())
	fmt.Printf("过期时间: %s\n", code.ExpiresAt.Local().Format("15:04:05"))
	fmt.Println("候选地址阶梯:")
	for _, c := range cands {
		fmt.Printf("  - [%s] %s\n", c.Tier, c.Addr)
	}
	switch {
	case nat != nil:
		fmt.Printf("STUN/NAT: %s — %s\n", nat.Classification, nat.Explanation)
	case enableSTUN:
		fmt.Println("STUN/NAT: 未探测")
	default:
		fmt.Println("STUN/NAT: 已绕过（--bypass-stun）")
	}
	if st := platform.InspectIPv6Status(); st.Summary != "" {
		fmt.Printf("IPv6 就绪: %s\n", st.Summary)
	}
	fmt.Println("提示: 请把上方 Base32 连接码（或 12 位短码）发给发送方；异地连接每次都必须双方人工核对 12 位验证码。")
	fmt.Println("=============================================")
}

func printDialReport(report *netconnect.DialReport) {
	if report == nil {
		return
	}
	if report.PublicAddr != "" {
		fmt.Printf("[连接报告] 公网地址: %s | NAT: %s (%s)\n", report.PublicAddr, report.NAT, report.NATExplain)
	}
	for _, a := range report.Attempts {
		status := "失败"
		if a.Err == nil {
			status = "成功"
		}
		fmt.Printf("[连接报告] [%s] %s %s (%s)\n", a.Tier, a.Addr, status, a.Duration.Round(time.Millisecond))
	}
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

func runHistory(args []string) {
	if len(args) == 0 {
		fmt.Println("用法: synack history list | clear")
		return
	}
	action := args[0]
	fs := flag.NewFlagSet("history", flag.ExitOnError)
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args[1:])

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	switch action {
	case "list":
		recs := app.HistoryStore.List()
		if len(recs) == 0 {
			fmt.Println("暂无传输记录。")
			return
		}
		fmt.Printf("传输记录 (%d 条):\n", len(recs))
		for _, r := range recs {
			dirLabel := "接收"
			if r.Direction == "send" {
				dirLabel = "发送"
			}
			fmt.Printf("  - [%s][%s] %s | 对方: %s | %s (%s) | %s\n",
				r.Timestamp.Local().Format("2006-01-02 15:04:05"),
				dirLabel, r.Status, r.PeerName, r.FileName, formatBytes(r.Size), r.LocalPath)
		}
	case "clear":
		if err := app.HistoryStore.Clear(); err != nil {
			fatal(err)
		}
		fmt.Println("已清空所有传输记录。")
	default:
		fatal(fmt.Errorf("未知 history 子命令: %s", action))
	}
}

func runDiag(args []string) {
	if len(args) == 0 {
		fmt.Println("用法: synack diag export [--out <路径.zip>]  |  synack diag mark \"<备注>\"")
		return
	}
	action := args[0]
	fs := flag.NewFlagSet("diag", flag.ExitOnError)
	outPath := fs.String("out", "", "输出诊断包 zip 路径")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args[1:])

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	switch action {
	case "export":
		p, err := app.ExportDiagnostics(*outPath)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("诊断包已导出（不含私钥与文件内容）:\n  %s\n", p)
	case "mark":
		note := strings.Join(fs.Args(), " ")
		if note == "" {
			note = "user repro mark"
		}
		app.MarkRepro(note)
		fmt.Printf("已在日志中写入「开始复现」标记: %s\n", note)
	default:
		fatal(fmt.Errorf("未知 diag 子命令: %s", action))
	}
}

func runCheckUpdate(ctx context.Context, args []string, autoApply bool) {
	fs := flag.NewFlagSet("check-update", flag.ExitOnError)
	apiURL := fs.String("api", "", "自定义 Releases API 地址")
	apply := fs.Bool("apply", autoApply, "发现新版本时自动下载、校验 SHA-256 并干净升级")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args)

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()
	app.CleanupStaleUpdates()

	fmt.Println("正在检查 GitHub Releases 最新版本...")
	info, err := app.CheckForUpdateCLI(ctx, *apiURL)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("当前版本: %s\n最新版本: %s\n", info.CurrentVersion, info.LatestVersion)
	if !info.HasUpdate {
		fmt.Println("当前已是最新版本。")
		return
	}
	fmt.Printf("发现新版本！发布页: %s\n", info.DownloadURL)
	if info.MatchedAsset != nil {
		fmt.Printf("匹配升级包: %s (%.2f MB)\n", info.MatchedAsset.Name, float64(info.MatchedAsset.Size)/(1024*1024))
	}
	if info.ReleaseNotes != "" {
		fmt.Printf("更新说明:\n%s\n", info.ReleaseNotes)
	}
	if !*apply {
		fmt.Println("提示：运行 `synack update` 可自动拉取校验并完成干净升级。")
		return
	}
	fmt.Println("正在下载升级包并校验 SHA-256 ...")
	res, err := app.DownloadAndApplyUpdate(ctx, info, true, func(dl, total int64) {
		if total > 0 {
			fmt.Printf("\r下载进度: %.1f%% (%d / %d B)", float64(dl)*100/float64(total), dl, total)
		}
	})
	fmt.Println()
	if err != nil {
		fatal(err)
	}
	fmt.Println(res.ActionHint)
}

func runBrowserShare(ctx context.Context, args []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		fatal(fmt.Errorf("用法: synack share <文件路径> [--port <端口>]"))
	}
	filePath := args[0]
	fs := flag.NewFlagSet("share", flag.ExitOnError)
	port := fs.Int("port", 0, "监听端口（默认自动选择）")
	dataDir := fs.String("data-dir", "", "自定义数据目录")
	_ = fs.Parse(args[1:])

	app, err := service.NewApp(*dataDir)
	if err != nil {
		fatal(err)
	}
	defer app.Close()

	if !app.Config.BrowserReceive {
		fatal(fmt.Errorf("设置中已关闭浏览器接收（browser_receive=false）"))
	}

	srv, err := app.StartBrowserShare(filePath, *port)
	if err != nil {
		fatal(err)
	}
	fmt.Println("=== 浏览器接收备选入口已开启 ===")
	fmt.Printf("本机测试链接: %s\n", srv.ShareURL("127.0.0.1"))
	if addrs, err := platform.EnumerateLocalAddresses(); err == nil {
		for _, a := range addrs {
			if !a.IsVirtual && !a.IsIPv6 {
				fmt.Printf("局域网链接  : %s\n", srv.ShareURL(a.IP.String()))
			}
		}
	}
	fmt.Println("按 Ctrl+C 立即停止分享并使链接失效...")
	<-ctx.Done()
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Stop(stopCtx)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "错误: %v\n", err)
	var ae *logx.AppError
	if errors.As(err, &ae) && strings.TrimSpace(ae.Suggestion) != "" {
		fmt.Fprintf(os.Stderr, "建议: %s\n", ae.Suggestion)
	}
	os.Exit(1)
}
