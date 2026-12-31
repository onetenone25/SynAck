package i18n

// Lang identifies supported UI languages (Section 10: Chinese & English bilingual).
type Lang string

const (
	LangZH Lang = "zh"
	LangEN Lang = "en"
)

// T returns the localized string for key in lang, falling back to Chinese then key.
func T(lang Lang, key string) string {
	if lang == LangEN {
		if v, ok := enDict[key]; ok {
			return v
		}
	}
	if v, ok := zhDict[key]; ok {
		return v
	}
	return key
}

var zhDict = map[string]string{
	"app.title":               "握手 SynAck",
	"tab.devices":             "设备",
	"tab.files":               "文件",
	"tab.settings":            "设置",
	"devices.discoverable":    "可被发现（局域网接收）",
	"devices.remote_code":     "生成异地连接码",
	"devices.scan_lan":        "扫描附近设备",
	"devices.nearby":          "附近设备",
	"devices.manual_connect":  "输入连接码 / 手动地址连接",
	"devices.trusted":         "已信任设备",
	"devices.send_file":       "选择文件发送",
	"devices.send_folder":     "选择文件夹发送",
	"devices.browser_share":   "浏览器接收链接",
	"devices.stop_receive":    "停止接收",
	"devices.copy_code":       "复制连接码",
	"verify.title":            "握手安全验证",
	"verify.prompt":           "请核对双方屏幕显示的 12 位验证码完全一致：",
	"verify.key_changed":      "警告：该设备公钥已变更，请务必当面或电话核对！",
	"verify.accept":           "确认 / 接受",
	"verify.reject":           "拒绝",
	"offer.title":             "收到文件传输请求",
	"offer.accept":            "接收",
	"offer.reject":            "拒绝",
	"files.empty":             "暂无传输记录",
	"files.open":              "打开",
	"files.locate":            "打开所在文件夹",
	"files.copy_path":         "复制路径",
	"files.delete_record":     "删除记录",
	"settings.device_name":    "设备名称",
	"settings.save_dir":       "默认保存目录",
	"settings.concurrency":    "并发连接数 (2-8)",
	"settings.conflict":       "重名文件处理",
	"settings.conflict_ren":   "自动改名",
	"settings.conflict_ovr":   "覆盖原文件",
	"settings.encrypt_name":   "文件名加密（默认开启）",
	"settings.browser_recv":   "启用浏览器接收入口",
	"settings.sanitize_logs":  "敏感日志脱敏（隐藏文件名与 IP）",
	"settings.language":       "界面语言",
	"settings.save":           "保存设置",
	"settings.auto_update":    "启动时自动检查 GitHub 更新",
	"settings.check_update":   "检查更新",
	"settings.export_diag":    "一键导出诊断包",
	"settings.mark_repro":     "标记「开始复现」",
	"settings.clear_history":  "清空传输记录",
	"status.idle":             "空闲（零后台外联）",
}

var enDict = map[string]string{
	"app.title":               "SynAck",
	"tab.devices":             "Devices",
	"tab.files":               "Files",
	"tab.settings":            "Settings",
	"devices.discoverable":    "Discoverable (LAN Receive)",
	"devices.remote_code":     "Generate Remote Connect Code",
	"devices.scan_lan":        "Scan Nearby Devices",
	"devices.nearby":          "Nearby Devices",
	"devices.manual_connect":  "Connect via Code / Manual Address",
	"devices.trusted":         "Trusted Devices",
	"devices.send_file":       "Send File",
	"devices.send_folder":     "Send Folder",
	"devices.browser_share":   "Browser Receive Link",
	"devices.stop_receive":    "Stop Receiving",
	"devices.copy_code":       "Copy Connect Code",
	"verify.title":            "SynAck Security Verification",
	"verify.prompt":           "Verify the 12-digit code matches on both screens:",
	"verify.key_changed":      "WARNING: Peer public key changed! Verify out-of-band!",
	"verify.accept":           "Confirm / Accept",
	"verify.reject":           "Reject",
	"offer.title":             "Incoming File Transfer",
	"offer.accept":            "Accept",
	"offer.reject":            "Reject",
	"files.empty":             "No transfer history yet",
	"files.open":              "Open",
	"files.locate":            "Show in Folder",
	"files.copy_path":         "Copy Path",
	"files.delete_record":     "Remove Record",
	"settings.device_name":    "Device Name",
	"settings.save_dir":       "Save Directory",
	"settings.concurrency":    "Parallel Connections (2-8)",
	"settings.conflict":       "Duplicate File Handling",
	"settings.conflict_ren":   "Auto Rename",
	"settings.conflict_ovr":   "Overwrite",
	"settings.encrypt_name":   "Encrypt Filenames (Default ON)",
	"settings.browser_recv":   "Enable Browser Receive",
	"settings.sanitize_logs":  "Sanitize Sensitive Logs (Mask Names & IPs)",
	"settings.language":       "Language",
	"settings.save":           "Save Settings",
	"settings.auto_update":    "Auto-check GitHub updates on startup",
	"settings.check_update":   "Check for Updates",
	"settings.export_diag":    "Export Diagnostics Bundle",
	"settings.mark_repro":     "Mark Repro Point",
	"settings.clear_history":  "Clear Transfer History",
	"status.idle":             "Idle (Zero background network traffic)",
}
