import 'dart:io';

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_motion.dart';
import '../theme/synack_theme.dart';
import '../widgets/synack_components.dart';

/// Direction A — Swiss Precision Instrument Devices Workspace.
///
/// Desktop (>= 860px): Asymmetric architectural drafting split (main stage ~62%
/// | hairline rule | quiet peer & trust inspector ~38%), zero nested card soup.
/// Mobile (< 860px): Crisp single-column vertical flow with 48dp+ touch targets.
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
      widget.ctrl.logUI('INFO', 'opening file picker');
      final res = await FilePicker.platform.pickFiles(allowMultiple: true);
      if (res == null || res.files.isEmpty) {
        widget.ctrl.logUI('INFO', 'file picker cancelled or empty');
        return null;
      }
      final paths = res.paths.whereType<String>().where((p) => p.isNotEmpty).toList();
      widget.ctrl.logUI('INFO', 'file picker returned', {'count': paths.length});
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
      widget.ctrl.logUI('ERROR', 'file picker exception: $e');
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
    HapticFeedback.lightImpact();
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
    final isWide = MediaQuery.sizeOf(context).width >= 860;
    final pal = context.palette;

    if (isWide) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Left Main Stage (~62%)
          Expanded(
            flex: 13,
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(28, 24, 28, 28),
              child: _buildMainStage(context, isWide: true),
            ),
          ),
          VerticalDivider(width: 1, thickness: 1, color: pal.outlineVariant),
          // Right Architectural Inspector (~38%) on subtle sheet contrast
          Expanded(
            flex: 8,
            child: Container(
              color: pal.surfaceLowest.withValues(alpha: 0.65),
              child: SingleChildScrollView(
                padding: const EdgeInsets.fromLTRB(22, 24, 22, 28),
                child: _buildRightInspector(context),
              ),
            ),
          ),
        ],
      );
    }

    // Mobile & Narrow Window (Android / Compact Linux / Windows)
    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildMainStage(context, isWide: false),
          const SizedBox(height: 24),
          Divider(height: 1, thickness: 1, color: pal.outlineVariant),
          const SizedBox(height: 20),
          _buildRightInspector(context),
        ],
      ),
    );
  }

  Widget _buildMainStage(BuildContext context, {required bool isWide}) {
    final ctrl = widget.ctrl;
    final paired = ctrl.pairedSession;
    final hasPending = ctrl.pendingFiles.isNotEmpty;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Queued dropped/shared files bar
        SynAckAnimatedExpand(
          visible: hasPending,
          child: hasPending
              ? Padding(
                  padding: const EdgeInsets.only(bottom: 18),
                  child: _buildPendingQueueSheet(context),
                )
              : const SizedBox.shrink(),
        ),

        // Active Persistent Encrypted Session Hero
        SynAckAnimatedExpand(
          visible: paired != null,
          child: paired != null
              ? Padding(
                  padding: const EdgeInsets.only(bottom: 22),
                  child: _buildPairedSessionStage(context, paired),
                )
              : const SizedBox.shrink(),
        ),

        // Manual Connect & Quick Send workspace
        _buildConnectAndSendSection(context, isWide: isWide),
        const SizedBox(height: 24),

        // Receive & Remote Connect Code workspace
        _buildReceiveSection(context, isWide: isWide),
      ],
    );
  }

  Widget _buildPendingQueueSheet(BuildContext context) {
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

    return SynAckSheet(
      borderColor: theme.colorScheme.primary.withValues(alpha: 0.6),
      borderWidth: 1.2,
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                ctrl.pendingSource == 'share' ? Icons.share_outlined : Icons.inventory_2_outlined,
                size: 17,
                color: theme.colorScheme.primary,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  '$title · ${files.length} 项',
                  style: theme.textTheme.titleSmall,
                ),
              ),
              TextButton(
                onPressed: ctrl.sending ? null : ctrl.clearPendingFiles,
                style: TextButton.styleFrom(visualDensity: VisualDensity.compact),
                child: Text(s.t('pending.clear')),
              ),
            ],
          ),
          const SizedBox(height: 10),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
            decoration: BoxDecoration(
              color: pal.surfaceLow,
              borderRadius: BorderRadius.circular(6),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                for (final name in previewNames)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 2),
                    child: Text(
                      name,
                      style: SynAckTheme.mono(context, fontSize: 12),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                if (extraCount > 0)
                  Padding(
                    padding: const EdgeInsets.only(top: 4),
                    child: Text(
                      '+ 其余 $extraCount 个文件/文件夹',
                      style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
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
                icon: const Icon(Icons.arrow_upward_rounded, size: 17),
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
    );
  }

  /// Active Persistent Session Stage (Direction A Hero Bridge).
  Widget _buildPairedSessionStage(BuildContext context, PairedSessionInfo sess) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    return SynAckSheet(
      borderColor: pal.success.withValues(alpha: 0.55),
      borderWidth: 1.2,
      padding: const EdgeInsets.all(20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SynAckSectionHeader(
            code: 'LINK',
            title: s.t('session.title'),
            trailing: SynAckStatusPill(
              label: '双向加密通道',
              dotColor: pal.success,
              backgroundColor: pal.successContainer,
              foregroundColor: pal.success,
              pulsing: ctrl.sending,
            ),
          ),
          const SizedBox(height: 14),
          SynAckEncryptedBridge(
            localName: ctrl.info?.deviceName ?? '本机',
            peerName: sess.peerName,
            peerFingerprint: sess.peerFingerprint,
            connectionTier: sess.connectionTier,
            isActiveTransfer: ctrl.sending,
          ),
          const SizedBox(height: 12),
          Text(
            Platform.isWindows || Platform.isLinux || Platform.isMacOS
                ? '可直接把文件/文件夹拖入窗口，或点击下方按钮双向互发；仅手动断开或关闭软件时结束。'
                : s.t('session.subtitle'),
            style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
          ),
          const SizedBox(height: 16),
          if (ctrl.sending)
            Row(
              children: [
                Expanded(
                  child: FilledButton.icon(
                    onPressed: null,
                    icon: const SizedBox(
                      width: 15,
                      height: 15,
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
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                FilledButton.icon(
                  onPressed: () => _pickAndSendInSession(folder: false),
                  icon: const Icon(Icons.upload_file_outlined, size: 17),
                  label: Text(s.t('session.send_file')),
                ),
                OutlinedButton.icon(
                  onPressed: () => _pickAndSendInSession(folder: true),
                  icon: const Icon(Icons.folder_outlined, size: 17),
                  label: Text(s.t('session.send_folder')),
                ),
                TextButton.icon(
                  onPressed: ctrl.disconnectSession,
                  style: TextButton.styleFrom(foregroundColor: theme.colorScheme.error),
                  icon: const Icon(Icons.link_off_rounded, size: 16),
                  label: Text(s.t('session.disconnect')),
                ),
              ],
            ),
        ],
      ),
    );
  }

  Widget _buildConnectAndSendSection(BuildContext context, {required bool isWide}) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;
    final busy = ctrl.connectingSession || ctrl.sending;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SynAckSectionHeader(
          code: '01',
          title: s.t('devices.manual_connect'),
        ),
        const SizedBox(height: 10),
        SynAckSheet(
          padding: const EdgeInsets.all(18),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              TextField(
                controller: _targetController,
                maxLines: 2,
                minLines: 1,
                onChanged: (v) => ctrl.manualTarget = v.trim(),
                style: SynAckTheme.mono(context, fontSize: 13),
                decoration: InputDecoration(
                  labelText: s.t('devices.manual_connect'),
                  hintText: s.t('devices.manual_hint'),
                  suffixIcon: IconButton(
                    tooltip: '粘贴',
                    icon: const Icon(Icons.content_paste_rounded, size: 18),
                    onPressed: () async {
                      final data = await Clipboard.getData(Clipboard.kTextPlain);
                      if (data?.text != null) {
                        final pasted = data!.text!.trim();
                        _targetController.text = pasted;
                        ctrl.manualTarget = pasted;
                      }
                    },
                  ),
                ),
              ),
              const SizedBox(height: 10),
              CheckboxListTile(
                value: _bypassStun,
                onChanged: (v) => setState(() => _bypassStun = v == true),
                controlAffinity: ListTileControlAffinity.leading,
                contentPadding: EdgeInsets.zero,
                dense: true,
                title: Text(
                  s.t('devices.bypass_stun'),
                  style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                ),
              ),
              const SizedBox(height: 14),
              if (busy)
                _buildDialingStepFeedback(context, ctrl, s)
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
                Divider(height: 1, color: pal.outlineVariant),
                const SizedBox(height: 12),
                Row(
                  children: [
                    Text(
                      s.t('devices.quick_send_label'),
                      style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                Row(
                  children: [
                    Expanded(
                      child: OutlinedButton.icon(
                        onPressed: () => _sendWithInput(folder: false),
                        icon: const Icon(Icons.bolt_rounded, size: 16),
                        label: Text(s.t('devices.quick_file')),
                      ),
                    ),
                    const SizedBox(width: 10),
                    Expanded(
                      child: OutlinedButton.icon(
                        onPressed: () => _sendWithInput(folder: true),
                        icon: const Icon(Icons.folder_outlined, size: 16),
                        label: Text(s.t('devices.quick_folder')),
                      ),
                    ),
                  ],
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }

  /// Deterministic step-indicator shown during cross-network connect/holepunch.
  Widget _buildDialingStepFeedback(BuildContext context, AppController ctrl, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final msg = ctrl.statusMessage;
    final step = msg.contains('穿透') || msg.contains('QUIC') || msg.contains('打洞')
        ? 2
        : (msg.contains('信令') ? 1 : 0);

    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: pal.surfaceLow,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: pal.outlineVariant),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              SynAckPulseDot(color: pal.success, size: 7, pulsing: true),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  msg.isNotEmpty ? msg : '正在建立加密连接...',
                  style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: 8),
              OutlinedButton(
                onPressed: ctrl.cancelTransfer,
                style: OutlinedButton.styleFrom(
                  foregroundColor: theme.colorScheme.error,
                  minimumSize: const Size(0, 34),
                  padding: const EdgeInsets.symmetric(horizontal: 10),
                ),
                child: Text(s.t('files.cancel')),
              ),
            ],
          ),
          const SizedBox(height: 10),
          Row(
            children: [
              _stepTag(context, '1. 直连探测', active: step == 0, done: step > 0),
              const SizedBox(width: 6),
              _stepTag(context, '2. 加密信令', active: step == 1, done: step > 1),
              const SizedBox(width: 6),
              _stepTag(context, '3. 光猫打洞', active: step == 2, done: false),
            ],
          ),
        ],
      ),
    );
  }

  Widget _stepTag(BuildContext context, String label, {required bool active, required bool done}) {
    final pal = context.palette;
    final theme = Theme.of(context);
    final bg = active
        ? theme.colorScheme.primary
        : (done ? pal.successContainer : pal.surfaceLowest);
    final fg = active
        ? theme.colorScheme.onPrimary
        : (done ? pal.success : pal.onSurfaceVariant);

    return Expanded(
      child: AnimatedContainer(
        duration: SynAckMotion.duration(context, SynAckMotion.micro),
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
        decoration: BoxDecoration(
          color: bg,
          borderRadius: BorderRadius.circular(4),
          border: Border.all(
            color: active ? Colors.transparent : pal.outlineVariant,
          ),
        ),
        child: Text(
          label,
          textAlign: TextAlign.center,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: SynAckTheme.mono(context, fontSize: 10.5, fontWeight: FontWeight.w600, color: fg),
        ),
      ),
    );
  }

  Widget _buildReceiveSection(BuildContext context, {required bool isWide}) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;
    final rx = ctrl.receiveInfo;
    final isReceiving = ctrl.discoverable || ctrl.receivingRemote;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SynAckSectionHeader(
          code: '02',
          title: s.t('devices.receive_title'),
          trailing: isReceiving
              ? SynAckStatusPill(
                  label: ctrl.receivingRemote ? s.t('devices.valid_5min') : '监听中',
                  dotColor: pal.success,
                  backgroundColor: pal.successContainer,
                  foregroundColor: pal.success,
                  pulsing: true,
                )
              : null,
        ),
        const SizedBox(height: 10),
        SynAckSheet(
          padding: const EdgeInsets.all(18),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          s.t('devices.discoverable'),
                          style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          s.t('devices.discoverable_desc'),
                          style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 12),
                  Switch(
                    value: ctrl.discoverable,
                    onChanged: (v) {
                      HapticFeedback.selectionClick();
                      ctrl.setDiscoverable(v);
                    },
                  ),
                ],
              ),
              const SizedBox(height: 14),
              Wrap(
                spacing: 10,
                runSpacing: 10,
                children: [
                  OutlinedButton.icon(
                    onPressed: ctrl.startRemoteReceive,
                    icon: const Icon(Icons.qr_code_2_rounded, size: 18),
                    label: Text(s.t('devices.remote_code')),
                  ),
                  if (isReceiving)
                    TextButton.icon(
                      onPressed: ctrl.stopReceive,
                      style: TextButton.styleFrom(foregroundColor: theme.colorScheme.error),
                      icon: const Icon(Icons.stop_circle_outlined, size: 17),
                      label: Text(s.t('devices.stop_receive')),
                    ),
                ],
              ),
              SynAckAnimatedExpand(
                visible: ctrl.generatingCode && rx == null,
                child: Padding(
                  padding: const EdgeInsets.only(top: 14),
                  child: Column(
                    children: [
                      Divider(height: 1, color: pal.outlineVariant),
                      const SizedBox(height: 14),
                      Row(
                        children: [
                          SizedBox(
                            width: 15,
                            height: 15,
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
                    ],
                  ),
                ),
              ),
              SynAckAnimatedExpand(
                visible: rx != null,
                child: rx != null
                    ? Padding(
                        padding: const EdgeInsets.only(top: 16),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Divider(height: 1, color: pal.outlineVariant),
                            const SizedBox(height: 16),
                            if (rx.codeError.isNotEmpty)
                              Text(
                                '端口 ${rx.tcpPort} 已就绪，连接码生成失败：${rx.codeError}',
                                style: theme.textTheme.bodySmall?.copyWith(color: theme.colorScheme.error),
                              )
                            else
                              _buildConnectCodeBox(context, rx, isWide),
                          ],
                        ),
                      )
                    : const SizedBox.shrink(),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildConnectCodeBox(BuildContext context, ReceiveSessionInfo rx, bool isWide) {
    final pal = context.palette;
    final s = widget.s;

    final details = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          '12 位短码 · TCP ${rx.tcpPort}',
          style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
        ),
        const SizedBox(height: 4),
        SelectableText(
          rx.shortCode12.isEmpty ? '—' : rx.shortCode12,
          style: SynAckTheme.mono(
            context,
            fontSize: 22,
            fontWeight: FontWeight.w700,
            letterSpacing: 1.4,
          ),
        ),
        const SizedBox(height: 6),
        Text(
          '候选地址 ${rx.candidateCount} 个 · IPv6 ${rx.ipv6Count}${rx.nat.isNotEmpty ? " · NAT ${rx.nat}" : ""}${rx.rendezvousEnabled ? " · 光猫穿透就绪" : ""}',
          style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
        ),
        if (rx.base32Code.isNotEmpty) ...[
          const SizedBox(height: 12),
          Container(
            width: double.infinity,
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: pal.surfaceLow,
              borderRadius: BorderRadius.circular(6),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: SelectableText(
              rx.base32Code,
              style: SynAckTheme.mono(context, fontSize: 11.5),
            ),
          ),
          const SizedBox(height: 10),
          FilledButton.icon(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: rx.base32Code));
              HapticFeedback.lightImpact();
              ScaffoldMessenger.of(context).showSnackBar(
                SnackBar(content: Text(s.t('devices.copied'))),
              );
            },
            icon: const Icon(Icons.copy_rounded, size: 15),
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
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: pal.outlineVariant),
      ),
      child: QrImageView(
        data: rx.base32Code,
        size: 132,
        backgroundColor: Colors.white,
        semanticsLabel: '异地连接码二维码',
      ),
    );

    if (isWide) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(child: details),
          const SizedBox(width: 18),
          qr,
        ],
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        details,
        const SizedBox(height: 14),
        Center(child: qr),
      ],
    );
  }

  /// Right Architectural Inspector (Nearby LAN + Trusted Devices, hairline rows).
  Widget _buildRightInspector(BuildContext context) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // 03 · Nearby LAN Devices
        SynAckSectionHeader(
          code: '03',
          title: s.t('devices.nearby'),
          trailing: OutlinedButton.icon(
            onPressed: ctrl.scanning ? null : ctrl.scanLAN,
            style: OutlinedButton.styleFrom(
              minimumSize: const Size(0, 34),
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
              textStyle: const TextStyle(fontSize: 12, fontWeight: FontWeight.w500),
            ),
            icon: ctrl.scanning
                ? const SizedBox(
                    width: 13,
                    height: 13,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : const Icon(Icons.radar_rounded, size: 15),
            label: Text(ctrl.scanning ? s.t('devices.scanning') : s.t('devices.scan_lan')),
          ),
        ),
        const SizedBox(height: 12),
        if (ctrl.nearbyPeers.isEmpty)
          Container(
            padding: const EdgeInsets.symmetric(vertical: 22, horizontal: 14),
            decoration: BoxDecoration(
              color: pal.surfaceLow.withValues(alpha: 0.7),
              borderRadius: BorderRadius.circular(6),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: Text(
              s.t('devices.nearby_empty'),
              style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
              textAlign: TextAlign.center,
            ),
          )
        else
          Column(
            children: [
              for (var i = 0; i < ctrl.nearbyPeers.length; i++) ...[
                if (i > 0) Divider(height: 1, color: pal.outlineVariant),
                _buildNearbyPeerRow(context, ctrl.nearbyPeers[i]),
              ],
            ],
          ),

        const SizedBox(height: 26),
        Divider(height: 1, color: pal.outlineVariant),
        const SizedBox(height: 22),

        // 04 · Trusted Devices
        SynAckSectionHeader(
          code: '04',
          title: s.t('devices.trusted'),
          trailing: ctrl.trustedDevices.isNotEmpty
              ? Text(
                  '${ctrl.trustedDevices.length}',
                  style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.onSurfaceVariant),
                )
              : null,
        ),
        const SizedBox(height: 12),
        if (ctrl.trustedDevices.isEmpty)
          Container(
            padding: const EdgeInsets.symmetric(vertical: 18, horizontal: 14),
            decoration: BoxDecoration(
              color: pal.surfaceLow.withValues(alpha: 0.7),
              borderRadius: BorderRadius.circular(6),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: Text(
              s.t('devices.trusted_empty'),
              style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
              textAlign: TextAlign.center,
            ),
          )
        else
          Column(
            children: [
              for (var i = 0; i < ctrl.trustedDevices.length; i++) ...[
                if (i > 0) Divider(height: 1, color: pal.outlineVariant),
                _buildTrustedRow(context, ctrl.trustedDevices[i]),
              ],
            ],
          ),
      ],
    );
  }

  Widget _buildNearbyPeerRow(BuildContext context, Map<String, dynamic> p) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    final name = (p['device_name'] ?? p['DeviceName'] ?? 'Unknown').toString();
    final fp = (p['pub_key_fp'] ?? p['PubKeyFP'] ?? '').toString();
    final ip = (p['ip'] ?? p['IP'] ?? '').toString();
    final port = (p['tcp_port'] ?? p['TCPPort'] ?? p['port'] ?? p['Port'] ?? 0).toString();
    final rawAddr = (p['addr'] ?? p['Addr'] ?? '').toString();
    final addr = rawAddr.isNotEmpty ? rawAddr : '$ip:$port';

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 12),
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
                  fp.isNotEmpty ? '$addr · $fp' : addr,
                  style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
                  overflow: TextOverflow.ellipsis,
                ),
              ],
            ),
          ),
          const SizedBox(width: 10),
          FilledButton(
            onPressed: ctrl.connectingSession
                ? null
                : () {
                    ctrl.connectSession(addr, bypassStun: true);
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(content: Text('正在与 $name 建立持久连接...')),
                    );
                  },
            style: FilledButton.styleFrom(
              minimumSize: const Size(0, 34),
              padding: const EdgeInsets.symmetric(horizontal: 12),
              textStyle: const TextStyle(fontSize: 12, fontWeight: FontWeight.w600),
            ),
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
            style: OutlinedButton.styleFrom(
              minimumSize: const Size(0, 34),
              padding: const EdgeInsets.symmetric(horizontal: 10),
              textStyle: const TextStyle(fontSize: 12, fontWeight: FontWeight.w500),
            ),
            child: Text(s.t('devices.quick_short')),
          ),
        ],
      ),
    );
  }

  Widget _buildTrustedRow(BuildContext context, Map<String, dynamic> d) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final theme = Theme.of(context);
    final pal = context.palette;

    final id = (d['device_id'] ?? d['DeviceID'] ?? '').toString();
    final name = (d['name'] ?? d['Name'] ?? '').toString();
    final fp = (d['fingerprint'] ?? d['Fingerprint'] ?? '').toString();

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 10),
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
                const SizedBox(height: 2),
                Text(
                  fp,
                  style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
                  overflow: TextOverflow.ellipsis,
                ),
              ],
            ),
          ),
          IconButton(
            tooltip: s.t('devices.rename'),
            icon: const Icon(Icons.edit_outlined, size: 17),
            onPressed: () => _showRenameDialog(id, name),
          ),
          IconButton(
            tooltip: s.t('devices.remove'),
            icon: Icon(Icons.delete_outline_rounded, size: 17, color: theme.colorScheme.error),
            onPressed: () => ctrl.removeTrusted(id),
          ),
        ],
      ),
    );
  }

  Future<void> _showRenameDialog(String deviceId, String currentName) async {
    final edit = TextEditingController(text: currentName);
    final ok = await showSynAckDialog<bool>(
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
