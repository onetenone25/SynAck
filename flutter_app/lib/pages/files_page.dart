import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/android_native.dart';
import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_theme.dart';

class FilesPage extends StatelessWidget {
  const FilesPage({super.key, required this.ctrl, required this.s});

  final AppController ctrl;
  final S s;

  Future<void> _openLocal(
    BuildContext context,
    String path, {
    String id = '',
    String fileName = '',
    String contentUri = '',
    bool revealFolder = false,
  }) async {
    if (path.isEmpty && contentUri.isEmpty && !revealFolder) return;
    try {
      if (Platform.isWindows) {
        if (revealFolder) {
          await Process.start('explorer.exe', ['/select,', path]);
        } else {
          await Process.start('cmd', ['/c', 'start', '', path]);
        }
      } else if (Platform.isLinux) {
        final target = revealFolder ? File(path).parent.path : path;
        await Process.start('xdg-open', [target]);
      } else if (Platform.isAndroid) {
        if (revealFolder) {
          await AndroidNative.openDownloadsFolder();
          return;
        }
        String uri = contentUri;
        if (uri.isEmpty && path.isNotEmpty) {
          // Auto-migrate legacy private-storage files from v0.2.0/v0.2.1 into public Download/SynAck.
          final migrated = await ctrl.migrateHistoryFileToDownloads(id, path, fileName);
          if (migrated != null && migrated.contentUri.isNotEmpty) {
            uri = migrated.contentUri;
          }
        }
        if (uri.isNotEmpty) {
          await AndroidNative.openContentUri(uri, fileName.isNotEmpty ? fileName : path);
        } else {
          await AndroidNative.openDownloadsFolder();
          if (context.mounted) {
            ScaffoldMessenger.of(context).showSnackBar(
              const SnackBar(content: Text('已打开系统下载目录，请在 Download/SynAck 中查看')),
            );
          }
        }
      } else {
        await Clipboard.setData(ClipboardData(text: path));
        if (context.mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(content: Text('路径已复制：$path')),
          );
        }
      }
    } catch (e) {
      if (context.mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('无法打开：$e')),
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final isWide = MediaQuery.sizeOf(context).width >= 880;
    final pad = isWide ? 24.0 : 16.0;
    final theme = Theme.of(context);
    final pal = context.palette;
    final active = ctrl.activeProgress;

    return SingleChildScrollView(
      padding: EdgeInsets.all(pad),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (active != null && active.state != 'completed') ...[
            Card(
              child: Padding(
                padding: const EdgeInsets.all(18),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text(
                          s.t('files.active'),
                          style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
                        ),
                        const Spacer(),
                        Text(
                          '${active.percent.toStringAsFixed(1)}%',
                          style: SynAckTheme.mono(
                            context,
                            fontSize: 14,
                            fontWeight: FontWeight.w700,
                            color: theme.colorScheme.primary,
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 10),
                    Text(
                      active.fileName,
                      style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w500),
                    ),
                    const SizedBox(height: 8),
                    ClipRRect(
                      borderRadius: BorderRadius.circular(999),
                      child: LinearProgressIndicator(
                        value: (active.percent / 100.0).clamp(0.0, 1.0),
                        minHeight: 6,
                        backgroundColor: pal.surfaceContainer,
                      ),
                    ),
                    const SizedBox(height: 10),
                    Wrap(
                      spacing: 12,
                      runSpacing: 8,
                      alignment: WrapAlignment.spaceBetween,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        Text(
                          '${active.speedMbps.toStringAsFixed(1)} MB/s · ${active.activeConns} 连接 · ${formatBytes(active.bytesTransferred)} / ${formatBytes(active.totalBytes)}',
                          style: SynAckTheme.mono(
                            context,
                            fontSize: 12,
                            color: pal.onSurfaceVariant,
                          ),
                        ),
                        Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            OutlinedButton(
                              onPressed: ctrl.togglePause,
                              child: Text(ctrl.isPaused ? s.t('files.resume') : s.t('files.pause')),
                            ),
                            const SizedBox(width: 8),
                            OutlinedButton(
                              onPressed: ctrl.cancelTransfer,
                              style: OutlinedButton.styleFrom(
                                foregroundColor: theme.colorScheme.error,
                              ),
                              child: Text(s.t('files.cancel')),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ),
            const SizedBox(height: 16),
          ],
          Card(
            child: Padding(
              padding: const EdgeInsets.all(18),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Expanded(
                        child: Text(
                          s.t('files.history'),
                          style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
                        ),
                      ),
                      TextButton.icon(
                        onPressed: ctrl.refreshAll,
                        icon: const Icon(Icons.refresh_rounded, size: 16),
                        label: Text(s.t('files.refresh')),
                      ),
                    ],
                  ),
                  const SizedBox(height: 12),
                  if (ctrl.history.isEmpty)
                    Container(
                      width: double.infinity,
                      padding: const EdgeInsets.symmetric(vertical: 28, horizontal: 12),
                      decoration: BoxDecoration(
                        color: pal.surfaceLow,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Text(
                        s.t('files.empty'),
                        style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                        textAlign: TextAlign.center,
                      ),
                    )
                  else
                    Column(
                      children: ctrl.history.map((rec) => _buildHistoryItem(context, rec)).toList(),
                    ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildHistoryItem(BuildContext context, Map<String, dynamic> rec) {
    final theme = Theme.of(context);
    final pal = context.palette;

    final id = (rec['id'] ?? '').toString();
    final dir = (rec['direction'] ?? 'receive').toString();
    final isSend = dir == 'send';
    final status = (rec['status'] ?? '').toString();
    final fileName = (rec['file_name'] ?? '未命名').toString();
    final peer = (rec['peer_name'] ?? '').toString();
    final localPath = (rec['local_path'] ?? '').toString();
    final contentUri = (rec['content_uri'] ?? '').toString();
    final size = ((rec['size'] ?? 0) as num).toInt();
    final isOk = status == 'completed';

    return Container(
      margin: const EdgeInsets.only(bottom: 10),
      padding: const EdgeInsets.all(14),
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
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                decoration: BoxDecoration(
                  color: isOk ? pal.successContainer : pal.errorContainer,
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Text(
                  isSend ? '↑ 发送' : '↓ 接收',
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: isOk ? pal.success : theme.colorScheme.error,
                    fontWeight: FontWeight.w600,
                  ),
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  fileName,
                  style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: 8),
              Text(
                formatBytes(size),
                style: SynAckTheme.mono(context, fontSize: 12, color: pal.onSurfaceVariant),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            '对方：$peer · 状态：$status',
            style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
          ),
          if (localPath.isNotEmpty) ...[
            const SizedBox(height: 2),
            Text(
              localPath,
              style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.onSurfaceVariant),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ],
          const SizedBox(height: 10),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              if (localPath.isNotEmpty || contentUri.isNotEmpty)
                OutlinedButton(
                  onPressed: () => _openLocal(
                    context,
                    localPath,
                    id: id,
                    fileName: fileName,
                    contentUri: contentUri,
                  ),
                  child: Text(s.t('files.open')),
                ),
              if (localPath.isNotEmpty || Platform.isAndroid)
                OutlinedButton(
                  onPressed: () => _openLocal(
                    context,
                    localPath,
                    revealFolder: true,
                  ),
                  child: Text(s.t('files.locate')),
                ),
              if (localPath.isNotEmpty)
                OutlinedButton(
                  onPressed: () {
                    Clipboard.setData(ClipboardData(text: localPath));
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(content: Text(s.t('devices.copied'))),
                    );
                  },
                  child: Text(s.t('files.copy_path')),
                ),
              TextButton(
                onPressed: () => ctrl.removeHistory(id),
                style: TextButton.styleFrom(foregroundColor: theme.colorScheme.error),
                child: Text(s.t('files.delete_record')),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
