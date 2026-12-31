import 'package:flutter/material.dart';

import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_theme.dart';

/// Mandatory 12-digit security verification modal (Section 6, 10 & Hard Constraint #4).
/// Contains ONLY Reject and Confirm/Accept — NO skip, NO "don't ask again", NO auto-accept.
Future<bool> showVerifyDialog(BuildContext context, VerifyPrompt prompt, S s) async {
  final result = await showDialog<bool>(
    context: context,
    barrierDismissible: false,
    barrierColor: const Color(0x660F1218),
    builder: (ctx) {
      final theme = Theme.of(ctx);
      final pal = ctx.palette;
      return Dialog(
        insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 440),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Container(
                      width: 36,
                      height: 36,
                      decoration: BoxDecoration(
                        color: prompt.keyChanged
                            ? pal.errorContainer
                            : theme.colorScheme.primaryContainer,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Icon(
                        prompt.keyChanged ? Icons.warning_amber_rounded : Icons.verified_user_outlined,
                        size: 20,
                        color: prompt.keyChanged
                            ? theme.colorScheme.error
                            : theme.colorScheme.primary,
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Text(
                        s.t('verify.title'),
                        style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w600),
                      ),
                    ),
                  ],
                ),
                if (prompt.keyChanged) ...[
                  const SizedBox(height: 14),
                  Container(
                    width: double.infinity,
                    padding: const EdgeInsets.all(12),
                    decoration: BoxDecoration(
                      color: pal.errorContainer,
                      borderRadius: BorderRadius.circular(8),
                      border: Border.all(color: theme.colorScheme.error.withValues(alpha: 0.4)),
                    ),
                    child: Text(
                      s.t('verify.key_changed'),
                      style: theme.textTheme.bodySmall?.copyWith(
                        color: theme.colorScheme.error,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
                const SizedBox(height: 16),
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
                      _MetaRow(label: '对方设备', value: prompt.peerName),
                      const SizedBox(height: 6),
                      _MetaRow(label: '设备指纹', value: prompt.peerFingerprint, mono: true),
                      const SizedBox(height: 6),
                      _MetaRow(
                        label: '连接方式',
                        value: '${prompt.isLan ? "局域网直连" : "跨网直连"} · ${prompt.remoteAddr}',
                        mono: true,
                      ),
                    ],
                  ),
                ),
                const SizedBox(height: 16),
                Text(
                  s.t('verify.prompt'),
                  style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                ),
                const SizedBox(height: 10),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.symmetric(vertical: 16, horizontal: 12),
                  decoration: BoxDecoration(
                    color: pal.surfaceLow,
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: theme.colorScheme.primary.withValues(alpha: 0.35)),
                  ),
                  alignment: Alignment.center,
                  child: FittedBox(
                    fit: BoxFit.scaleDown,
                    child: Text(
                      prompt.verificationCode,
                      style: SynAckTheme.mono(
                        ctx,
                        fontSize: 26,
                        fontWeight: FontWeight.w700,
                        letterSpacing: 1.5,
                        color: theme.colorScheme.primary,
                      ),
                    ),
                  ),
                ),
                const SizedBox(height: 20),
                Row(
                  children: [
                    Expanded(
                      child: OutlinedButton(
                        onPressed: () => Navigator.of(ctx).pop(false),
                        child: Text(s.t('verify.reject')),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: FilledButton(
                        onPressed: () => Navigator.of(ctx).pop(true),
                        child: Text(s.t('verify.accept')),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      );
    },
  );
  return result == true;
}

/// Incoming file manifest confirmation modal (Section 10).
Future<bool> showOfferDialog(BuildContext context, OfferPrompt prompt, S s) async {
  final result = await showDialog<bool>(
    context: context,
    barrierDismissible: false,
    barrierColor: const Color(0x660F1218),
    builder: (ctx) {
      final theme = Theme.of(ctx);
      final pal = ctx.palette;
      final fileDesc = prompt.fileCount <= 1
          ? prompt.firstFile
          : '${prompt.firstFile} 等共 ${prompt.fileCount} 个文件';
      return Dialog(
        insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 420),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  s.t('offer.title'),
                  style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w600),
                ),
                const SizedBox(height: 14),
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
                      _MetaRow(label: '发送方', value: prompt.peerName),
                      const SizedBox(height: 6),
                      _MetaRow(label: '文件', value: fileDesc),
                      const SizedBox(height: 6),
                      _MetaRow(label: '总大小', value: formatBytes(prompt.totalSize), mono: true),
                    ],
                  ),
                ),
                const SizedBox(height: 20),
                Row(
                  children: [
                    Expanded(
                      child: OutlinedButton(
                        onPressed: () => Navigator.of(ctx).pop(false),
                        child: Text(s.t('offer.reject')),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: FilledButton(
                        onPressed: () => Navigator.of(ctx).pop(true),
                        child: Text(s.t('offer.accept')),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),
      );
    },
  );
  return result == true;
}

class _MetaRow extends StatelessWidget {
  const _MetaRow({required this.label, required this.value, this.mono = false});

  final String label;
  final String value;
  final bool mono;

  @override
  Widget build(BuildContext context) {
    final pal = context.palette;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: 68,
          child: Text(
            label,
            style: Theme.of(context).textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
          ),
        ),
        Expanded(
          child: Text(
            value,
            style: mono
                ? SynAckTheme.mono(context, fontSize: 12.5)
                : Theme.of(context).textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w500),
          ),
        ),
      ],
    );
  }
}
