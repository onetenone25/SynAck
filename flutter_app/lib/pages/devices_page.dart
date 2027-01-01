import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_theme.dart';

class DevicesPage extends StatefulWidget {
  const DevicesPage({super.key, required this.ctrl, required this.s});

  final AppController ctrl;
  final S s;

  @override
  State<DevicesPage> createState() => _DevicesPageState();
}

class _DevicesPageState extends State<DevicesPage> {
  late final TextEditingController _targetController;
  bool _bypassStun = false;

  @override
  void initState() {
    super.initState();
    _targetController = TextEditingController(text: widget.ctrl.manualTarget);
  }

  @override
  void dispose() {
    _targetController.dispose();
    super.dispose();
  }

  Future<List<String>?> _pickFilesCommon() async {
    try {
      final res = await FilePicker.platform.pickFiles(allowMultiple: true);
      if (res == null || res.files.isEmpty) return null;
      final paths = res.paths.whereType<String>().where((p) => p.isNotEmpty).toList();
      if (paths.isEmpty) {
        widget.ctrl.onErrorNotice?.call(
          '无法读取所选文件',
          '系统文件选择器未返回可用的本地文件路径（可能是云盘虚拟文件或受限 URI）。',
          '请先将文件保存到手机本地存储或「下载」目录后重新选择。',
        );
        return null;
      }
      return paths;
    } catch (e) {
      widget.ctrl.onErrorNotice?.call(
        '选择文件失败',
        e.toString(),
        '请尝试重新选择本地文件',
      );
      return null;
    }
  }

  Future<String?> _pickFolderCommon() async {
    try {
      final dir = await FilePicker.platform.getDirectoryPath();
      if (dir == null || dir.isEmpty) return null;
      if (Platform.isAndroid && !await Directory(dir).exists()) {
        widget.ctrl.onErrorNotice?.call(
          'Android 限制直接读取该文件夹',
          '受 Android 分区存储（Scoped Storage）限制，系统未授予该目录的直接路径读取权限：$dir',
          '建议改用「发送文件」（支持一次多选多个文件）进行传输。',
        );
        return null;
      }
      return dir;
    } catch (e) {
      widget.ctrl.onErrorNotice?.call(
        '选择文件夹失败',
        e.toString(),
        Platform.isAndroid ? 'Android 系统限制目录直读时，可改用「发送文件」一次多选文件。' : null,
      );
      return null;
    }
  }

  Future<void> _pickAndSendFile(String target) async {
    final paths = await _pickFilesCommon();
    if (paths == null) return;
    widget.ctrl.sendPaths(target, paths, bypassStun: _bypassStun);
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text('正在快传 ${paths.length} 个文件...')),
      );
    }
  }

  Future<void> _pickAndSendFolder(String target) async {
    final dir = await _pickFolderCommon();
    if (dir == null) return;
    widget.ctrl.sendPaths(target, [dir], bypassStun: _bypassStun);
    if (mounted) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('正在快传文件夹...')),
      );
    }
  }

  Future<void> _pickAndSendInSession({required bool folder}) async {
    if (folder) {
      final dir = await _pickFolderCommon();
      if (dir == null) return;
      widget.ctrl.sendInSession([dir]);
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          const SnackBar(content: Text('正在通过持久连接发送文件夹...')),
        );
      }
    } else {
      final paths = await _pickFilesCommon();
      if (paths == null) return;
      widget.ctrl.sendInSession(paths);
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('正在通过持久连接发送 ${paths.length} 个文件...')),
        );
      }
    }
  }

  void _connectWithInput() {
    final target = _targetController.text.trim();
    widget.ctrl.manualTarget = target;
    if (target.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(widget.s.t('devices.manual_hint'))),
      );
      return;
    }
    widget.ctrl.connectSession(target, bypassStun: _bypassStun);
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(content: Text('正在建立持久加密连接...')),
    );
  }

  void _sendWithInput({required bool folder}) {
    final target = _targetController.text.trim();
    widget.ctrl.manualTarget = target;
    if (target.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(widget.s.t('devices.manual_hint'))),
      );
      return;
    }
    if (folder) {
      _pickAndSendFolder(target);
    } else {
      _pickAndSendFile(target);
    }
  }

  @override
  Widget build(BuildContext context) {
    final isWide = MediaQuery.sizeOf(context).width >= 880;
    final pad = isWide ? 24.0 : 16.0;

    final paired = widget.ctrl.pairedSession;
    final hasPending = widget.ctrl.pendingFiles.isNotEmpty;
    final primaryColumn = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (hasPending) ...[
          _buildPendingQueueCard(context),
          const SizedBox(height: 16),
        ],
        if (paired != null) ...[
          _buildPairedSessionCard(context, paired),
          const SizedBox(height: 16),
        ],
        _buildReceiveCard(context, isWide),
        const SizedBox(height: 16),
        _buildSendCard(context, isWide),
      ],
    );

    final secondaryColumn = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _buildNearbyCard(context),
        const SizedBox(height: 16),
        _buildTrustedCard(context),
      ],
    );

    return SingleChildScrollView(
      padding: EdgeInsets.all(pad),
      child: isWide
          ? Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(flex: 3, child: primaryColumn),
                const SizedBox(width: 20),
                Expanded(flex: 2, child: secondaryColumn),
              ],
            )
          : Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                primaryColumn,
                const SizedBox(height: 16),
                secondaryColumn,
              ],
            ),
    );
  }

  Widget _buildPendingQueueCard(BuildContext context) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;
    final files = ctrl.pendingFiles;
    final title = ctrl.pendingSource == 'share' ? s.t('pending.title_share') : s.t('pending.title_drop');
    final previewNames = files
        .take(3)
        .map((p) => p.split(RegExp(r'[/\\]')).where((x) => x.isNotEmpty).lastOrNull ?? p)
        .toList();
    final extraCount = files.length - previewNames.length;
    final targetInput = _targetController.text.trim();

    return Card(
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: theme.colorScheme.primary.withValues(alpha: 0.55), width: 1.2),
      ),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(
                  ctrl.pendingSource == 'share' ? Icons.share_rounded : Icons.file_present_rounded,
                  size: 18,
                  color: theme.colorScheme.primary,
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    '$title（${files.length} 项）',
                    style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                  ),
                ),
                TextButton(
                  onPressed: ctrl.sending ? null : ctrl.clearPendingFiles,
                  style: TextButton.styleFrom(visualDensity: VisualDensity.compact),
                  child: Text(s.t('pending.clear')),
                ),
              ],
            ),
            const SizedBox(height: 8),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: pal.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: pal.outlineVariant),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  for (final name in previewNames)
                    Padding(
                      padding: const EdgeInsets.symmetric(vertical: 2),
                      child: Text(
                        '• $name',
                        style: SynAckTheme.mono(context, fontSize: 12.5),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  if (extraCount > 0)
                    Padding(
                      padding: const EdgeInsets.only(top: 2),
                      child: Text(
                        '…等共 ${files.length} 个文件/文件夹',
                        style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                      ),
                    ),
                ],
              ),
            ),
            const SizedBox(height: 12),
            if (ctrl.pairedSession != null)
              SizedBox(
                width: double.infinity,
                child: FilledButton.icon(
                  onPressed: ctrl.sending ? null : ctrl.sendPendingInSession,
                  icon: const Icon(Icons.send_rounded, size: 17),
                  label: Text('${s.t('pending.send_now')} ${ctrl.pairedSession!.peerName}'),
                ),
              )
            else ...[
              if (targetInput.isNotEmpty)
                SizedBox(
                  width: double.infinity,
                  child: OutlinedButton.icon(
                    onPressed: ctrl.sending
                        ? null
                        : () => ctrl.sendPendingQuick(targetInput, bypassStun: _bypassStun),
                    icon: const Icon(Icons.bolt_rounded, size: 17),
                    label: Text(s.t('pending.quick_send')),
                  ),
                ),
              if (targetInput.isNotEmpty) const SizedBox(height: 6),
              Text(
                s.t('pending.hint_unpaired'),
                style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
              ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildPairedSessionCard(BuildContext context, PairedSessionInfo sess) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Card(
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: pal.success.withValues(alpha: 0.55), width: 1.2),
      ),
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Container(
                  width: 9,
                  height: 9,
                  decoration: BoxDecoration(
                    color: pal.success,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    s.t('session.title'),
                    style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                  ),
                ),
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                  decoration: BoxDecoration(
                    color: pal.successContainer,
                    borderRadius: BorderRadius.circular(999),
                  ),
                  child: Text(
                    '${sess.connectionTier} · TLS 1.3',
                    style: theme.textTheme.labelSmall?.copyWith(
                      color: pal.success,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 12),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: pal.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: pal.outlineVariant),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          sess.peerName,
                          style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
                          overflow: TextOverflow.ellipsis,
                        ),
                      ),
                      Text(
                        '指纹 ${sess.peerFingerprint}',
                        style: SynAckTheme.mono(context, fontSize: 12, color: pal.onSurfaceVariant),
                      ),
                    ],
                  ),
                  const SizedBox(height: 4),
                  Text(
                    s.t('session.subtitle'),
                    style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 14),
            if (ctrl.sending)
              Row(
                children: [
                  Expanded(
                    child: FilledButton.icon(
                      onPressed: null,
                      icon: const SizedBox(
                        width: 16,
                        height: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      ),
                      label: Text(
                        ctrl.statusMessage.isNotEmpty ? ctrl.statusMessage : '正在发送...',
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  ),
                  const SizedBox(width: 10),
                  OutlinedButton(
                    onPressed: ctrl.cancelTransfer,
                    style: OutlinedButton.styleFrom(foregroundColor: theme.colorScheme.error),
                    child: Text(s.t('files.cancel')),
                  ),
                ],
              )
            else
              Wrap(
                spacing: 10,
                runSpacing: 10,
                children: [
                  FilledButton.icon(
                    onPressed: () => _pickAndSendInSession(folder: false),
                    icon: const Icon(Icons.upload_file_rounded, size: 18),
                    label: Text(s.t('session.send_file')),
                  ),
                  OutlinedButton.icon(
                    onPressed: () => _pickAndSendInSession(folder: true),
                    icon: const Icon(Icons.folder_open_rounded, size: 18),
                    label: Text(s.t('session.send_folder')),
                  ),
                  OutlinedButton.icon(
                    onPressed: ctrl.disconnectSession,
                    style: OutlinedButton.styleFrom(foregroundColor: theme.colorScheme.error),
                    icon: const Icon(Icons.link_off_rounded, size: 18),
                    label: Text(s.t('session.disconnect')),
                  ),
                ],
              ),
          ],
        ),
      ),
    );
  }

  Widget _buildReceiveCard(BuildContext context, bool isWide) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;
    final rx = ctrl.receiveInfo;
    final isReceiving = ctrl.discoverable || ctrl.receivingRemote;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Text(
                  s.t('devices.receive_title'),
                  style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
                ),
                const Spacer(),
                if (isReceiving)
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                    decoration: BoxDecoration(
                      color: pal.successContainer,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Text(
                      ctrl.receivingRemote ? s.t('devices.valid_5min') : '监听中',
                      style: theme.textTheme.labelSmall?.copyWith(
                        color: pal.success,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 14),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
              decoration: BoxDecoration(
                color: pal.surfaceLow,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: pal.outlineVariant),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          s.t('devices.discoverable'),
                          style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w500),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          s.t('devices.discoverable_desc'),
                          style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  Switch(
                    value: ctrl.discoverable,
                    onChanged: ctrl.setDiscoverable,
                  ),
                ],
              ),
            ),
            const SizedBox(height: 12),
            Wrap(
              spacing: 10,
              runSpacing: 10,
              children: [
                FilledButton.icon(
                  onPressed: ctrl.startRemoteReceive,
                  icon: const Icon(Icons.qr_code_2_rounded, size: 18),
                  label: Text(s.t('devices.remote_code')),
                ),
                if (isReceiving)
                  OutlinedButton.icon(
                    onPressed: ctrl.stopReceive,
                    icon: const Icon(Icons.stop_circle_outlined, size: 18),
                    label: Text(s.t('devices.stop_receive')),
                  ),
              ],
            ),
            if (ctrl.generatingCode && rx == null) ...[
              const SizedBox(height: 14),
              const Divider(),
              const SizedBox(height: 14),
              Row(
                children: [
                  SizedBox(
                    width: 16,
                    height: 16,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: theme.colorScheme.primary,
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Text(
                      ctrl.listeningPort != null
                          ? '端口 ${ctrl.listeningPort} 已就绪，正在检测公网地址并生成异地连接码...'
                          : '正在启动监听并生成异地连接码...',
                      style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                    ),
                  ),
                ],
              ),
            ] else if (rx != null) ...[
              const SizedBox(height: 14),
              const Divider(),
              const SizedBox(height: 14),
              if (rx.codeError.isNotEmpty)
                Text(
                  '端口 ${rx.tcpPort} 已就绪，连接码生成失败：${rx.codeError}',
                  style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.error),
                )
              else
                _buildConnectCodeBox(context, rx, isWide),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildConnectCodeBox(BuildContext context, ReceiveSessionInfo rx, bool isWide) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final s = widget.s;

    final details = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          '12 位短码 · 端口 ${rx.tcpPort}',
          style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
        ),
        const SizedBox(height: 4),
        SelectableText(
          rx.shortCode12.isEmpty ? '—' : rx.shortCode12,
          style: SynAckTheme.mono(
            context,
            fontSize: 20,
            fontWeight: FontWeight.w700,
            letterSpacing: 1.0,
            color: theme.colorScheme.primary,
          ),
        ),
        const SizedBox(height: 6),
        Text(
          '候选地址 ${rx.candidateCount} 个（公网 IPv6: ${rx.ipv6Count}）${rx.nat.isNotEmpty ? " · NAT: ${rx.nat}" : ""}${rx.rendezvousEnabled ? " · 已启用光猫穿透打洞" : ""}',
          style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
        ),
        if (rx.base32Code.isNotEmpty) ...[
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: pal.surfaceLow,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: SelectableText(
              rx.base32Code,
              style: SynAckTheme.mono(context, fontSize: 11.5),
            ),
          ),
          const SizedBox(height: 10),
          OutlinedButton.icon(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: rx.base32Code));
              ScaffoldMessenger.of(context).showSnackBar(
                SnackBar(content: Text(s.t('devices.copied'))),
              );
            },
            icon: const Icon(Icons.copy_rounded, size: 16),
            label: Text(s.t('devices.copy_code')),
          ),
        ],
      ],
    );

    if (!rx.remote || rx.base32Code.isEmpty) {
      return details;
    }

    final qr = Container(
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: pal.outlineVariant),
      ),
      child: QrImageView(
        data: rx.base32Code,
        size: 136,
        backgroundColor: Colors.white,
      ),
    );

    if (isWide) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(child: details),
          const SizedBox(width: 16),
          qr,
        ],
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        details,
        const SizedBox(height: 12),
        Center(child: qr),
      ],
    );
  }

  Widget _buildSendCard(BuildContext context, bool isWide) {
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              s.t('devices.manual_connect'),
              style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
            ),
            const SizedBox(height: 4),
            Text(
              s.t('devices.drop_hint'),
              style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
            ),
            const SizedBox(height: 12),
            TextField(
              controller: _targetController,
              maxLines: 2,
              minLines: 1,
              onChanged: (v) => widget.ctrl.manualTarget = v.trim(),
              style: SynAckTheme.mono(context, fontSize: 13),
              decoration: InputDecoration(
                hintText: s.t('devices.manual_hint'),
                suffixIcon: IconButton(
                  tooltip: '粘贴',
                  icon: const Icon(Icons.content_paste_rounded, size: 18),
                  onPressed: () async {
                    final data = await Clipboard.getData(Clipboard.kTextPlain);
                    if (data?.text != null) {
                      final pasted = data!.text!.trim();
                      _targetController.text = pasted;
                      widget.ctrl.manualTarget = pasted;
                    }
                  },
                ),
              ),
            ),
            const SizedBox(height: 8),
            InkWell(
              borderRadius: BorderRadius.circular(6),
              onTap: () => setState(() => _bypassStun = !_bypassStun),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 4),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    SizedBox(
                      width: 20,
                      height: 20,
                      child: Checkbox(
                        value: _bypassStun,
                        onChanged: (v) => setState(() => _bypassStun = v == true),
                      ),
                    ),
                    const SizedBox(width: 8),
                    Text(
                      s.t('devices.bypass_stun'),
                      style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                    ),
                  ],
                ),
              ),
            ),
            const SizedBox(height: 12),
            if (widget.ctrl.connectingSession || widget.ctrl.sending)
              Row(
                children: [
                  Expanded(
                    child: FilledButton.icon(
                      onPressed: null,
                      icon: const SizedBox(
                        width: 16,
                        height: 16,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      ),
                      label: Text(
                        widget.ctrl.statusMessage.isNotEmpty
                            ? widget.ctrl.statusMessage
                            : '正在建立连接...',
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  ),
                  const SizedBox(width: 10),
                  OutlinedButton(
                    onPressed: widget.ctrl.cancelTransfer,
                    style: OutlinedButton.styleFrom(
                      foregroundColor: theme.colorScheme.error,
                    ),
                    child: Text(s.t('files.cancel')),
                  ),
                ],
              )
            else ...[
              SizedBox(
                width: double.infinity,
                child: FilledButton.icon(
                  onPressed: _connectWithInput,
                  icon: const Icon(Icons.link_rounded, size: 18),
                  label: Text(s.t('devices.connect_session')),
                ),
              ),
              const SizedBox(height: 14),
              const Divider(height: 1),
              const SizedBox(height: 10),
              Text(
                s.t('devices.quick_send_label'),
                style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    child: OutlinedButton.icon(
                      onPressed: () => _sendWithInput(folder: false),
                      icon: const Icon(Icons.bolt_rounded, size: 17),
                      label: Text(s.t('devices.quick_file')),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: OutlinedButton.icon(
                      onPressed: () => _sendWithInput(folder: true),
                      icon: const Icon(Icons.folder_open_rounded, size: 17),
                      label: Text(s.t('devices.quick_folder')),
                    ),
                  ),
                ],
              ),
            ],
          ],
        ),
      ),
    );
  }

  Widget _buildNearbyCard(BuildContext context) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    s.t('devices.nearby'),
                    style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
                  ),
                ),
                OutlinedButton.icon(
                  onPressed: ctrl.scanning ? null : ctrl.scanLAN,
                  icon: ctrl.scanning
                      ? const SizedBox(
                          width: 14,
                          height: 14,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        )
                      : const Icon(Icons.radar_rounded, size: 16),
                  label: Text(ctrl.scanning ? s.t('devices.scanning') : s.t('devices.scan_lan')),
                ),
              ],
            ),
            const SizedBox(height: 12),
            if (ctrl.nearbyPeers.isEmpty)
              Container(
                width: double.infinity,
                padding: const EdgeInsets.symmetric(vertical: 20, horizontal: 12),
                decoration: BoxDecoration(
                  color: pal.surfaceLow,
                  borderRadius: BorderRadius.circular(8),
                ),
                child: Text(
                  s.t('devices.nearby_empty'),
                  style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                  textAlign: TextAlign.center,
                ),
              )
            else
              Column(
                children: ctrl.nearbyPeers.map((p) {
                  final name = (p['device_name'] ?? p['DeviceName'] ?? 'Unknown').toString();
                  final fp = (p['pub_key_fp'] ?? p['PubKeyFP'] ?? '').toString();
                  final ip = (p['ip'] ?? p['IP'] ?? '').toString();
                  final port = (p['tcp_port'] ?? p['TCPPort'] ?? p['port'] ?? p['Port'] ?? 0).toString();
                  final rawAddr = (p['addr'] ?? p['Addr'] ?? '').toString();
                  final addr = rawAddr.isNotEmpty ? rawAddr : '$ip:$port';
                  return Container(
                    margin: const EdgeInsets.only(bottom: 8),
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: pal.surfaceLow,
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(color: pal.outlineVariant),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                name,
                                style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                                overflow: TextOverflow.ellipsis,
                              ),
                              const SizedBox(height: 2),
                              Text(
                                '$addr · $fp',
                                style: SynAckTheme.mono(
                                  context,
                                  fontSize: 11.5,
                                  color: pal.onSurfaceVariant,
                                ),
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        const SizedBox(width: 8),
                        FilledButton(
                          onPressed: ctrl.connectingSession
                              ? null
                              : () {
                                  ctrl.connectSession(addr, bypassStun: true);
                                  ScaffoldMessenger.of(context).showSnackBar(
                                    SnackBar(content: Text('正在与 $name 建立持久连接...')),
                                  );
                                },
                          child: Text(s.t('devices.connect_short')),
                        ),
                        const SizedBox(width: 6),
                        OutlinedButton(
                          onPressed: ctrl.sending
                              ? null
                              : () {
                                  if (ctrl.pendingFiles.isNotEmpty) {
                                    ctrl.sendPendingQuick(addr, bypassStun: true);
                                  } else {
                                    _pickAndSendFile(addr);
                                  }
                                },
                          child: Text(s.t('devices.quick_short')),
                        ),
                      ],
                    ),
                  );
                }).toList(),
              ),
          ],
        ),
      ),
    );
  }

  Widget _buildTrustedCard(BuildContext context) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(18),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              s.t('devices.trusted'),
              style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
            ),
            const SizedBox(height: 12),
            if (ctrl.trustedDevices.isEmpty)
              Container(
                width: double.infinity,
                padding: const EdgeInsets.symmetric(vertical: 16, horizontal: 12),
                decoration: BoxDecoration(
                  color: pal.surfaceLow,
                  borderRadius: BorderRadius.circular(8),
                ),
                child: Text(
                  s.t('devices.trusted_empty'),
                  style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                  textAlign: TextAlign.center,
                ),
              )
            else
              Column(
                children: ctrl.trustedDevices.map((d) {
                  final id = (d['device_id'] ?? d['DeviceID'] ?? '').toString();
                  final name = (d['name'] ?? d['Name'] ?? '').toString();
                  final fp = (d['fingerprint'] ?? d['Fingerprint'] ?? '').toString();
                  return Container(
                    margin: const EdgeInsets.only(bottom: 8),
                    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                    decoration: BoxDecoration(
                      color: pal.surfaceLow,
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(color: pal.outlineVariant),
                    ),
                    child: Row(
                      children: [
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                name,
                                style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w500),
                                overflow: TextOverflow.ellipsis,
                              ),
                              Text(
                                fp,
                                style: SynAckTheme.mono(
                                  context,
                                  fontSize: 11.5,
                                  color: pal.onSurfaceVariant,
                                ),
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        IconButton(
                          tooltip: s.t('devices.rename'),
                          icon: const Icon(Icons.edit_outlined, size: 18),
                          onPressed: () => _showRenameDialog(id, name),
                        ),
                        IconButton(
                          tooltip: s.t('devices.remove'),
                          icon: Icon(Icons.delete_outline_rounded, size: 18, color: theme.colorScheme.error),
                          onPressed: () => ctrl.removeTrusted(id),
                        ),
                      ],
                    ),
                  );
                }).toList(),
              ),
          ],
        ),
      ),
    );
  }

  Future<void> _showRenameDialog(String deviceId, String currentName) async {
    final edit = TextEditingController(text: currentName);
    final ok = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(widget.s.t('devices.rename')),
        content: TextField(controller: edit, autofocus: true),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('取消')),
          FilledButton(onPressed: () => Navigator.pop(ctx, true), child: const Text('保存')),
        ],
      ),
    );
    if (ok == true && edit.text.trim().isNotEmpty) {
      widget.ctrl.renameTrusted(deviceId, edit.text.trim());
    }
    edit.dispose();
  }
}
