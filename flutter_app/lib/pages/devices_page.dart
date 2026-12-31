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
  final _targetController = TextEditingController();
  bool _bypassStun = false;

  @override
  void dispose() {
    _targetController.dispose();
    super.dispose();
  }

  Future<void> _pickAndSendFile(String target) async {
    final res = await FilePicker.platform.pickFiles(allowMultiple: true);
    if (res == null || res.files.isEmpty) return;
    final paths = res.paths.whereType<String>().where((p) => p.isNotEmpty).toList();
    if (paths.isEmpty) return;
    widget.ctrl.sendPaths(target, paths, bypassStun: _bypassStun);
  }

  Future<void> _pickAndSendFolder(String target) async {
    final dir = await FilePicker.platform.getDirectoryPath();
    if (dir == null || dir.isEmpty) return;
    widget.ctrl.sendPaths(target, [dir], bypassStun: _bypassStun);
  }

  void _sendWithInput({required bool folder}) {
    final target = _targetController.text.trim();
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

    final primaryColumn = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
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
            if (rx != null) ...[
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
          '候选地址 ${rx.candidateCount} 个（公网 IPv6: ${rx.ipv6Count}）${rx.nat.isNotEmpty ? " · NAT: ${rx.nat}" : ""}',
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
              style: SynAckTheme.mono(context, fontSize: 13),
              decoration: InputDecoration(
                hintText: s.t('devices.manual_hint'),
                suffixIcon: IconButton(
                  tooltip: '粘贴',
                  icon: const Icon(Icons.content_paste_rounded, size: 18),
                  onPressed: () async {
                    final data = await Clipboard.getData(Clipboard.kTextPlain);
                    if (data?.text != null) {
                      _targetController.text = data!.text!.trim();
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
            Row(
              children: [
                Expanded(
                  child: FilledButton.icon(
                    onPressed: () => _sendWithInput(folder: false),
                    icon: const Icon(Icons.upload_file_rounded, size: 18),
                    label: Text(s.t('devices.send_file')),
                  ),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: OutlinedButton.icon(
                    onPressed: () => _sendWithInput(folder: true),
                    icon: const Icon(Icons.folder_open_rounded, size: 18),
                    label: Text(s.t('devices.send_folder')),
                  ),
                ),
              ],
            ),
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
                          onPressed: () => _pickAndSendFile(addr),
                          child: Text(s.t('devices.send_short')),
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
