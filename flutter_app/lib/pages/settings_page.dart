import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/android_native.dart';
import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_motion.dart';
import '../theme/synack_theme.dart';
import '../widgets/synack_components.dart';

class SettingsPage extends StatefulWidget {
  const SettingsPage({super.key, required this.ctrl, required this.s});

  final AppController ctrl;
  final S s;

  @override
  State<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends State<SettingsPage> {
  late TextEditingController _nameCtrl;
  late TextEditingController _saveDirCtrl;
  late TextEditingController _listenPortCtrl;
  late TextEditingController _rendezvousCtrl;
  int _concurrency = 4;
  String _conflictPolicy = 'rename';
  String _language = 'zh';
  bool _encryptFilename = true;
  bool _browserReceive = true;
  bool _sanitizeLogs = false;
  bool _autoUpdate = false;
  bool _enableRendezvous = true;
  bool _groupAllowRelay = !Platform.isAndroid;
  bool _exportingDiag = false;

  @override
  void initState() {
    super.initState();
    _syncFromConfig();
  }

  void _syncFromConfig() {
    final cfg = widget.ctrl.config;
    _nameCtrl = TextEditingController(text: (cfg['device_name'] ?? '').toString());
    _saveDirCtrl = TextEditingController(
      text: Platform.isAndroid
          ? '/storage/emulated/0/Download/SynAck'
          : (cfg['save_dir'] ?? '').toString(),
    );
    _concurrency = ((cfg['concurrency'] ?? 4) as num).toInt().clamp(2, 8);
    _conflictPolicy = (cfg['conflict_policy'] ?? 'rename').toString();
    _language = (cfg['language'] ?? 'zh').toString();
    _encryptFilename = cfg['encrypt_filename'] != false;
    _browserReceive = cfg['browser_receive'] != false;
    _sanitizeLogs = cfg['sanitize_logs'] == true;
    _autoUpdate = cfg['auto_check_update'] == true;
    _enableRendezvous = cfg['enable_rendezvous'] != false;
    _groupAllowRelay = cfg.containsKey('group_allow_relay')
        ? cfg['group_allow_relay'] == true
        : !Platform.isAndroid;
    final lp = ((cfg['listen_port'] ?? 0) as num).toInt();
    _listenPortCtrl = TextEditingController(text: lp > 0 ? '$lp' : '');
    final rawRelays = cfg['rendezvous_servers'] is List
        ? (cfg['rendezvous_servers'] as List)
            .map((e) => e.toString())
            .where((e) => e.trim().isNotEmpty)
            .join(', ')
        : '';
    _rendezvousCtrl = TextEditingController(text: rawRelays);
  }

  @override
  void dispose() {
    _nameCtrl.dispose();
    _saveDirCtrl.dispose();
    _listenPortCtrl.dispose();
    _rendezvousCtrl.dispose();
    super.dispose();
  }

  void _save() {
    final portText = _listenPortCtrl.text.trim();
    int listenPort = 0;
    if (portText.isNotEmpty) {
      final parsed = int.tryParse(portText);
      if (parsed == null || parsed < 0 || parsed > 65535) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('监听端口必须是 1–65535 之间的整数（留空或 0 表示自动分配）')),
        );
        return;
      }
      listenPort = parsed;
    }

    final customRelays = _rendezvousCtrl.text
        .split(RegExp(r'[,;\n]+'))
        .map((e) => e.trim())
        .where((e) => e.isNotEmpty)
        .toList();

    final updated = Map<String, dynamic>.from(widget.ctrl.config);
    if (_nameCtrl.text.trim().isNotEmpty) {
      updated['device_name'] = _nameCtrl.text.trim();
    }
    if (!Platform.isAndroid && _saveDirCtrl.text.trim().isNotEmpty) {
      updated['save_dir'] = _saveDirCtrl.text.trim();
    }
    updated['concurrency'] = _concurrency;
    updated['conflict_policy'] = _conflictPolicy;
    updated['language'] = _language;
    updated['encrypt_filename'] = _encryptFilename;
    updated['browser_receive'] = _browserReceive;
    updated['sanitize_logs'] = _sanitizeLogs;
    updated['auto_check_update'] = _autoUpdate;
    updated['listen_port'] = listenPort;
    updated['enable_rendezvous'] = _enableRendezvous;
    updated['group_allow_relay'] = _groupAllowRelay;
    updated['rendezvous_servers'] = customRelays;

    if (widget.ctrl.saveConfig(updated)) {
      HapticFeedback.lightImpact();
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(widget.s.t('settings.saved'))),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;
    final isWide = MediaQuery.sizeOf(context).width >= 860;

    return SingleChildScrollView(
      padding: EdgeInsets.all(isWide ? 28 : 16),
      child: Align(
        alignment: Alignment.topCenter,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 740),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // 01 · Basic Settings
              SynAckSectionHeader(code: '01', title: s.t('settings.basic')),
              const SizedBox(height: 10),
              SynAckSheet(
                padding: const EdgeInsets.all(18),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(s.t('settings.device_name'), style: theme.textTheme.labelMedium),
                    const SizedBox(height: 6),
                    TextField(controller: _nameCtrl),
                    const SizedBox(height: 14),
                    Text(s.t('settings.save_dir'), style: theme.textTheme.labelMedium),
                    const SizedBox(height: 6),
                    Row(
                      children: [
                        Expanded(
                          child: TextField(
                            controller: _saveDirCtrl,
                            readOnly: Platform.isAndroid,
                            style: SynAckTheme.mono(context, fontSize: 12.2),
                          ),
                        ),
                        if (!Platform.isAndroid) ...[
                          const SizedBox(width: 8),
                          OutlinedButton(
                            onPressed: () async {
                              final dir = await FilePicker.platform.getDirectoryPath();
                              if (dir != null && dir.isNotEmpty) {
                                _saveDirCtrl.text = dir;
                              }
                            },
                            child: const Text('浏览'),
                          ),
                        ],
                      ],
                    ),
                    if (Platform.isAndroid) ...[
                      const SizedBox(height: 6),
                      Text(
                        '接收的文件与导出的诊断包都会自动保存至手机公共「Download/SynAck」目录，可在系统文件管理器中直接查看。',
                        style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                      ),
                    ],
                    const SizedBox(height: 14),
                    Text(s.t('settings.language'), style: theme.textTheme.labelMedium),
                    const SizedBox(height: 6),
                    DropdownButtonFormField<String>(
                      initialValue: _language == 'en' ? 'en' : 'zh',
                      items: const [
                        DropdownMenuItem(value: 'zh', child: Text('简体中文')),
                        DropdownMenuItem(value: 'en', child: Text('English')),
                      ],
                      onChanged: (v) => setState(() => _language = v ?? 'zh'),
                    ),
                  ],
                ),
              ),

              const SizedBox(height: 24),

              // 02 · Transfer, Security & Network
              SynAckSectionHeader(code: '02', title: s.t('settings.transfer_security')),
              const SizedBox(height: 10),
              SynAckSheet(
                padding: const EdgeInsets.all(18),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            s.t('settings.concurrency'),
                            style: theme.textTheme.bodyMedium,
                          ),
                        ),
                        DropdownButton<int>(
                          value: _concurrency,
                          underline: const SizedBox.shrink(),
                          items: [2, 3, 4, 5, 6, 7, 8]
                              .map((n) => DropdownMenuItem(
                                    value: n,
                                    child: Text('$n', style: SynAckTheme.mono(context)),
                                  ))
                              .toList(),
                          onChanged: (v) => setState(() => _concurrency = v ?? 4),
                        ),
                      ],
                    ),
                    Divider(height: 20, color: pal.outlineVariant),
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            s.t('settings.conflict'),
                            style: theme.textTheme.bodyMedium,
                          ),
                        ),
                        DropdownButton<String>(
                          value: _conflictPolicy == 'overwrite' ? 'overwrite' : 'rename',
                          underline: const SizedBox.shrink(),
                          items: [
                            DropdownMenuItem(value: 'rename', child: Text(s.t('settings.conflict_ren'))),
                            DropdownMenuItem(value: 'overwrite', child: Text(s.t('settings.conflict_ovr'))),
                          ],
                          onChanged: (v) => setState(() => _conflictPolicy = v ?? 'rename'),
                        ),
                      ],
                    ),
                    Divider(height: 20, color: pal.outlineVariant),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.t('settings.encrypt_name'), style: theme.textTheme.bodyMedium),
                      value: _encryptFilename,
                      onChanged: (v) => setState(() => _encryptFilename = v),
                    ),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.t('settings.browser_recv'), style: theme.textTheme.bodyMedium),
                      value: _browserReceive,
                      onChanged: (v) => setState(() => _browserReceive = v),
                    ),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.t('settings.sanitize_logs'), style: theme.textTheme.bodyMedium),
                      value: _sanitizeLogs,
                      onChanged: (v) => setState(() => _sanitizeLogs = v),
                    ),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.t('settings.auto_update'), style: theme.textTheme.bodyMedium),
                      value: _autoUpdate,
                      onChanged: (v) => setState(() => _autoUpdate = v),
                    ),
                    Divider(height: 22, color: pal.outlineVariant),
                    Text(s.t('settings.listen_port'), style: theme.textTheme.labelMedium),
                    const SizedBox(height: 6),
                    TextField(
                      controller: _listenPortCtrl,
                      keyboardType: TextInputType.number,
                      style: SynAckTheme.mono(context, fontSize: 13),
                      decoration: InputDecoration(
                        hintText: s.t('settings.listen_port_hint'),
                      ),
                    ),
                    const SizedBox(height: 10),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.t('settings.group_allow_relay'), style: theme.textTheme.bodyMedium),
                      subtitle: Text(
                        s.t('settings.group_allow_relay_desc'),
                        style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                      ),
                      value: _groupAllowRelay,
                      onChanged: (v) => setState(() => _groupAllowRelay = v),
                    ),
                    SwitchListTile(
                      contentPadding: EdgeInsets.zero,
                      title: Text(s.t('settings.enable_rendezvous'), style: theme.textTheme.bodyMedium),
                      subtitle: Text(
                        s.t('settings.enable_rendezvous_desc'),
                        style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                      ),
                      value: _enableRendezvous,
                      onChanged: (v) => setState(() => _enableRendezvous = v),
                    ),
                    SynAckAnimatedExpand(
                      visible: _enableRendezvous,
                      child: Padding(
                        padding: const EdgeInsets.only(top: 8),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(s.t('settings.rendezvous_servers'), style: theme.textTheme.labelMedium),
                            const SizedBox(height: 6),
                            TextField(
                              controller: _rendezvousCtrl,
                              style: SynAckTheme.mono(context, fontSize: 12.2),
                              decoration: InputDecoration(
                                hintText: s.t('settings.rendezvous_servers_hint'),
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                    const SizedBox(height: 18),
                    Align(
                      alignment: Alignment.centerRight,
                      child: FilledButton.icon(
                        onPressed: _save,
                        icon: const Icon(Icons.check_rounded, size: 17),
                        label: Text(s.t('settings.save')),
                      ),
                    ),
                  ],
                ),
              ),

              const SizedBox(height: 24),

              // 03 · Diagnostics, Updates & History
              SynAckSectionHeader(code: '03', title: s.t('settings.diag_update')),
              const SizedBox(height: 10),
              SynAckSheet(
                padding: const EdgeInsets.all(18),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      '隐私红线：无遥测、无后台外联；导出诊断包自动排除私钥与文件内容。',
                      style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                    ),
                    const SizedBox(height: 14),
                    Wrap(
                      spacing: 10,
                      runSpacing: 10,
                      children: [
                        OutlinedButton.icon(
                          onPressed: _exportingDiag
                              ? null
                              : () async {
                                  setState(() => _exportingDiag = true);
                                  try {
                                    final p = await widget.ctrl.exportDiagnostics();
                                    if (p != null && context.mounted) {
                                      await Clipboard.setData(ClipboardData(text: p));
                                      if (!context.mounted) return;
                                      ScaffoldMessenger.of(context).showSnackBar(
                                        SnackBar(
                                          content: Text('诊断包已导出至：$p（路径已复制）'),
                                          duration: const Duration(seconds: 6),
                                          action: SnackBarAction(
                                            label: '打开目录',
                                            onPressed: () async {
                                              try {
                                                if (Platform.isAndroid) {
                                                  await AndroidNative.openDownloadsFolder();
                                                } else if (Platform.isWindows) {
                                                  await Process.start('explorer.exe', ['/select,', p]);
                                                } else if (Platform.isLinux) {
                                                  await Process.start('xdg-open', [File(p).parent.path]);
                                                }
                                              } catch (_) {}
                                            },
                                          ),
                                        ),
                                      );
                                    }
                                  } finally {
                                    if (mounted) {
                                      setState(() => _exportingDiag = false);
                                    }
                                  }
                                },
                          icon: _exportingDiag
                              ? const SizedBox(
                                  width: 15,
                                  height: 15,
                                  child: CircularProgressIndicator(strokeWidth: 2),
                                )
                              : const Icon(Icons.archive_outlined, size: 17),
                          label: Text(_exportingDiag ? '正在导出...' : s.t('settings.export_diag')),
                        ),
                        OutlinedButton.icon(
                          onPressed: () {
                            widget.ctrl.markRepro();
                            ScaffoldMessenger.of(context).showSnackBar(
                              const SnackBar(content: Text('已在日志写入「开始复现」时间标记')),
                            );
                          },
                          icon: const Icon(Icons.flag_outlined, size: 17),
                          label: Text(s.t('settings.mark_repro')),
                        ),
                        OutlinedButton.icon(
                          onPressed: () {
                            final info = widget.ctrl.checkUpdate();
                            if (info == null) return;
                            final has = info['HasUpdate'] == true || info['has_update'] == true;
                            final latest = (info['LatestVersion'] ?? info['latest_version'] ?? '').toString();
                            ScaffoldMessenger.of(context).showSnackBar(
                              SnackBar(
                                content: Text(has ? '发现新版本 $latest，请前往 Releases 更新' : '当前已是最新版本'),
                              ),
                            );
                          },
                          icon: const Icon(Icons.system_update_alt_rounded, size: 17),
                          label: Text(s.t('settings.check_update')),
                        ),
                        TextButton.icon(
                          onPressed: () {
                            widget.ctrl.clearHistory();
                            ScaffoldMessenger.of(context).showSnackBar(
                              const SnackBar(content: Text('已清空传输记录')),
                            );
                          },
                          style: TextButton.styleFrom(
                            foregroundColor: theme.colorScheme.error,
                          ),
                          icon: const Icon(Icons.delete_sweep_outlined, size: 17),
                          label: Text(s.t('settings.clear_history')),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
