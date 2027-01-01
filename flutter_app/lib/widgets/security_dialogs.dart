import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_motion.dart';
import '../theme/synack_theme.dart';

/// Mandatory 12-digit security verification modal (Section 6, 10 & Hard Constraint #4).
/// Contains ONLY Reject and Confirm/Accept — NO skip, NO "don't ask again", NO auto-accept.
Future<bool> showVerifyDialog(BuildContext context, VerifyPrompt prompt, S s) async {
  HapticFeedback.mediumImpact();
  final result = await showSynAckDialog<bool>(
    context: context,
    barrierDismissible: false,
    builder: (ctx) {
      final theme = Theme.of(ctx);
      final pal = ctx.palette;
      final rawDigits = prompt.verificationCode.replaceAll(RegExp(r'\s+'), '');
      final groups = rawDigits
          .replaceAllMapped(RegExp(r'.{1,3}'), (m) => '${m.group(0)} ')
          .trim()
          .split(' ');
      final spokenDigits = rawDigits.split('').join(' ');

      return Dialog(
        insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 448),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Container(
                      width: 34,
                      height: 34,
                      decoration: BoxDecoration(
                        color: prompt.keyChanged ? pal.errorContainer : pal.successContainer,
                        borderRadius: BorderRadius.circular(6),
                      ),
                      child: Icon(
                        prompt.keyChanged ? Icons.warning_amber_rounded : Icons.verified_user_outlined,
                        size: 19,
                        color: prompt.keyChanged ? theme.colorScheme.error : pal.success,
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Semantics(
                            header: true,
                            child: Text(
                              s.t('verify.title'),
                              style: theme.textTheme.titleMedium,
                            ),
                          ),
                          Text(
                            'TLS 1.3 · Ed25519 双向认证',
                            style: SynAckTheme.mono(ctx, fontSize: 10.5, color: pal.onSurfaceVariant),
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 14),
                Flexible(
                  child: SingleChildScrollView(
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        if (prompt.keyChanged) ...[
                          Container(
                            width: double.infinity,
                            padding: const EdgeInsets.all(12),
                            decoration: BoxDecoration(
                              color: pal.errorContainer,
                              borderRadius: BorderRadius.circular(6),
                              border: Border.all(color: theme.colorScheme.error.withValues(alpha: 0.45)),
                            ),
                            child: Text(
                              s.t('verify.key_changed'),
                              style: theme.textTheme.bodySmall?.copyWith(
                                color: theme.colorScheme.error,
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                          ),
                          const SizedBox(height: 14),
                        ],
                        Container(
                          width: double.infinity,
                          padding: const EdgeInsets.all(12),
                          decoration: BoxDecoration(
                            color: pal.surfaceLow,
                            borderRadius: BorderRadius.circular(6),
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
                        Semantics(
                          label: '12 位安全验证码：$spokenDigits',
                          excludeSemantics: true,
                          child: Container(
                            width: double.infinity,
                            padding: const EdgeInsets.symmetric(vertical: 18, horizontal: 12),
                            decoration: BoxDecoration(
                              color: pal.surfaceLow,
                              borderRadius: BorderRadius.circular(6),
                              border: Border.all(color: theme.colorScheme.primary.withValues(alpha: 0.45), width: 1.2),
                            ),
                            alignment: Alignment.center,
                            child: FittedBox(
                              fit: BoxFit.scaleDown,
                              child: Row(
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  for (var i = 0; i < groups.length; i++) ...[
                                    if (i > 0)
                                      Padding(
                                        padding: const EdgeInsets.symmetric(horizontal: 6),
                                        child: Container(
                                          width: 4,
                                          height: 4,
                                          decoration: BoxDecoration(
                                            color: pal.outlineStrong,
                                            shape: BoxShape.circle,
                                          ),
                                        ),
                                      ),
                                    Text(
                                      groups[i],
                                      style: SynAckTheme.mono(
                                        ctx,
                                        fontSize: 27,
                                        fontWeight: FontWeight.w700,
                                        letterSpacing: 1.8,
                                        color: theme.colorScheme.onSurface,
                                      ),
                                    ),
                                  ],
                                ],
                              ),
                            ),
                          ),
                        ),
                      ],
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
                        onPressed: () {
                          HapticFeedback.lightImpact();
                          Navigator.of(ctx).pop(true);
                        },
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
  HapticFeedback.lightImpact();
  final result = await showSynAckDialog<bool>(
    context: context,
    barrierDismissible: false,
    builder: (ctx) {
      final theme = Theme.of(ctx);
      final pal = ctx.palette;
      final fileDesc = prompt.fileCount <= 1
          ? prompt.firstFile
          : '${prompt.firstFile} 等共 ${prompt.fileCount} 个文件';
      return Dialog(
        insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 428),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Container(
                      width: 32,
                      height: 32,
                      decoration: BoxDecoration(
                        color: pal.surfaceLow,
                        borderRadius: BorderRadius.circular(6),
                        border: Border.all(color: pal.outlineVariant),
                      ),
                      child: Icon(Icons.download_rounded, size: 18, color: theme.colorScheme.onSurface),
                    ),
                    const SizedBox(width: 10),
                    Expanded(
                      child: Text(
                        s.t('offer.title'),
                        style: theme.textTheme.titleMedium,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 16),
                Flexible(
                  child: SingleChildScrollView(
                    child: Container(
                      width: double.infinity,
                      padding: const EdgeInsets.all(12),
                      decoration: BoxDecoration(
                        color: pal.surfaceLow,
                        borderRadius: BorderRadius.circular(6),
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
                        onPressed: () {
                          HapticFeedback.lightImpact();
                          Navigator.of(ctx).pop(true);
                        },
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
        ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 68),
          child: Padding(
            padding: const EdgeInsets.only(right: 10),
            child: Text(
              label,
              style: Theme.of(context).textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
            ),
          ),
        ),
        Expanded(
          child: Text(
            value,
            style: mono
                ? SynAckTheme.mono(context, fontSize: 12.2)
                : Theme.of(context).textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w500),
          ),
        ),
      ],
    );
  }
}
