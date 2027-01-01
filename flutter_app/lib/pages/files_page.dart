import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/android_native.dart';
import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_motion.dart';
import '../theme/synack_theme.dart';
import '../widgets/synack_components.dart';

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
    final isWide = MediaQuery.sizeOf(context).width >= 860;
    final pad = isWide ? 28.0 : 16.0;
    final theme = Theme.of(context);
    final pal = context.palette;
    final active = ctrl.activeProgress;
    final hasActive = active != null && active.state != 'completed';

    return SingleChildScrollView(
      padding: EdgeInsets.all(pad),
      child: Align(
        alignment: Alignment.topCenter,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 960),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Active Transfer Telemetry Hero
              SynAckAnimatedExpand(
                visible: hasActive,
                child: hasActive
                    ? Padding(
                        padding: const EdgeInsets.only(bottom: 24),
                        child: _buildActiveTransferSheet(context, active),
                      )
                    : const SizedBox.shrink(),
              ),

              // Transfer History Header + Clean Hairline List
              SynAckSectionHeader(
                code: 'LOG',
                title: '${s.t('files.history')} (${ctrl.history.length})',
                trailing: TextButton.icon(
                  onPressed: ctrl.refreshAll,
                  icon: const Icon(Icons.refresh_rounded, size: 16),
                  label: Text(s.t('files.refresh')),
                ),
              ),
              const SizedBox(height: 10),
              SynAckSheet(
                padding: ctrl.history.isEmpty
                    ? const EdgeInsets.symmetric(vertical: 38, horizontal: 16)
                    : const EdgeInsets.symmetric(horizontal: 18, vertical: 6),
                child: ctrl.history.isEmpty
                    ? Column(
                        children: [
                          Icon(Icons.swap_horiz_rounded, size: 28, color: pal.onSurfaceVariant),
                          const SizedBox(height: 10),
                          Text(
                            s.t('files.empty'),
                            style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                            textAlign: TextAlign.center,
                          ),
                        ],
                      )
                    : Column(
                        children: [
                          for (var i = 0; i < ctrl.history.length; i++) ...[
                            if (i > 0) Divider(height: 1, color: pal.outlineVariant),
                            _buildHistoryRow(context, ctrl.history[i], isWide: isWide),
                          ],
                        ],
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildActiveTransferSheet(BuildContext context, ActiveProgress active) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return SynAckSheet(
      borderColor: pal.success.withValues(alpha: 0.55),
      borderWidth: 1.2,
      padding: const EdgeInsets.all(20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              SynAckPulseDot(color: pal.success, size: 7.5, pulsing: !ctrl.isPaused),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  s.t('files.active'),
                  style: theme.textTheme.labelMedium?.copyWith(color: pal.onSurfaceVariant),
                ),
              ),
              TweenAnimationBuilder<double>(
                tween: Tween<double>(end: active.percent.clamp(0.0, 100.0)),
                duration: SynAckMotion.duration(context, SynAckMotion.progress),
                curve: SynAckMotion.enterCurve,
                builder: (ctx, val, _) => Text(
                  '${val.toStringAsFixed(1)}%',
                  style: SynAckTheme.mono(
                    ctx,
                    fontSize: 22,
                    fontWeight: FontWeight.w700,
                    color: pal.success,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Text(
            active.fileName,
            style: theme.textTheme.titleSmall,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
          ),
          const SizedBox(height: 12),
          ClipRRect(
            borderRadius: BorderRadius.circular(2),
            child: TweenAnimationBuilder<double>(
              tween: Tween<double>(end: (active.percent / 100.0).clamp(0.0, 1.0)),
              duration: SynAckMotion.duration(context, SynAckMotion.progress),
              curve: SynAckMotion.enterCurve,
              builder: (ctx, v, _) => LinearProgressIndicator(
                value: v,
                minHeight: 5,
                backgroundColor: pal.surfaceContainer,
                color: pal.success,
                semanticsLabel: '文件传输进度',
                semanticsValue: '${active.percent.toStringAsFixed(0)}%',
              ),
            ),
          ),
          const SizedBox(height: 14),
          Wrap(
            spacing: 12,
            runSpacing: 10,
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Wrap(
                spacing: 8,
                runSpacing: 6,
                children: [
                  SynAckStatusPill(
                    label: '${active.speedMbps.toStringAsFixed(1)} MB/s',
                    mono: true,
                    backgroundColor: pal.surfaceLow,
                    foregroundColor: theme.colorScheme.onSurface,
                  ),
                  SynAckStatusPill(
                    label: '${active.activeConns} 并发',
                    mono: true,
                  ),
                  SynAckStatusPill(
                    label: '${formatBytes(active.bytesTransferred)} / ${formatBytes(active.totalBytes)}',
                    mono: true,
                  ),
                ],
              ),
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  OutlinedButton(
                    onPressed: ctrl.togglePause,
                    style: OutlinedButton.styleFrom(minimumSize: const Size(0, 36)),
                    child: Text(ctrl.isPaused ? s.t('files.resume') : s.t('files.pause')),
                  ),
                  const SizedBox(width: 8),
                  OutlinedButton(
                    onPressed: ctrl.cancelTransfer,
                    style: OutlinedButton.styleFrom(
                      foregroundColor: theme.colorScheme.error,
                      minimumSize: const Size(0, 36),
                    ),
                    child: Text(s.t('files.cancel')),
                  ),
                ],
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildHistoryRow(BuildContext context, Map<String, dynamic> rec, {required bool isWide}) {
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

    final actions = Wrap(
      spacing: 8,
      runSpacing: 10,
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
            style: OutlinedButton.styleFrom(
              minimumSize: const Size(0, 34),
              padding: const EdgeInsets.symmetric(horizontal: 10),
              textStyle: const TextStyle(fontSize: 12, fontWeight: FontWeight.w500),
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
            style: OutlinedButton.styleFrom(
              minimumSize: const Size(0, 34),
              padding: const EdgeInsets.symmetric(horizontal: 10),
              textStyle: const TextStyle(fontSize: 12, fontWeight: FontWeight.w500),
            ),
            child: Text(s.t('files.locate')),
          ),
        if (localPath.isNotEmpty)
          TextButton(
            onPressed: () {
              Clipboard.setData(ClipboardData(text: localPath));
              ScaffoldMessenger.of(context).showSnackBar(
                SnackBar(content: Text(s.t('devices.copied'))),
              );
            },
            style: TextButton.styleFrom(
              minimumSize: const Size(0, 34),
              padding: const EdgeInsets.symmetric(horizontal: 8),
            ),
            child: Text(s.t('files.copy_path')),
          ),
        TextButton(
          onPressed: () => ctrl.removeHistory(id),
          style: TextButton.styleFrom(
            foregroundColor: theme.colorScheme.error,
            minimumSize: const Size(0, 34),
            padding: const EdgeInsets.symmetric(horizontal: 8),
          ),
          child: Text(s.t('files.delete_record')),
        ),
      ],
    );

    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              SynAckStatusPill(
                label: isSend ? '↑ 发送' : '↓ 接收',
                backgroundColor: isOk ? pal.successContainer : pal.errorContainer,
                foregroundColor: isOk ? pal.success : theme.colorScheme.error,
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  fileName,
                  style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: 10),
              Text(
                formatBytes(size),
                style: SynAckTheme.mono(context, fontSize: 12, fontWeight: FontWeight.w600),
              ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            '对方 $peer · 状态 $status',
            style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
          ),
          if (localPath.isNotEmpty) ...[
            const SizedBox(height: 3),
            Text(
              localPath,
              style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
              maxLines: isWide ? 1 : 2,
              overflow: TextOverflow.ellipsis,
            ),
          ],
          const SizedBox(height: 10),
          actions,
        ],
      ),
    );
  }
}
