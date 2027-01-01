import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../theme/synack_motion.dart';
import '../theme/synack_theme.dart';

/// Bespoke geometric Swiss Industrial brand mark for 握手 SynAck.
///
/// Two precision chamfered interlocking clasps (SYN ↔ ACK) meeting at a
/// central emerald calibration nexus dot — crisp at 18px header size up to
/// 512px splash/icon scale, zero raster blur.
class SynAckMark extends StatelessWidget {
  const SynAckMark({
    super.key,
    this.size = 26,
    this.backgroundColor,
    this.strokeColor,
    this.dotColor,
  });

  final double size;
  final Color? backgroundColor;
  final Color? strokeColor;
  final Color? dotColor;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final pal = context.palette;
    final bg = backgroundColor ?? scheme.primary;
    final fg = strokeColor ?? scheme.onPrimary;
    final dot = dotColor ?? pal.success;

    return Semantics(
      excludeSemantics: true,
      child: SizedBox(
        width: size,
        height: size,
        child: CustomPaint(
          painter: _SynAckMarkPainter(
            bg: bg,
            fg: fg,
            dot: dot,
          ),
        ),
      ),
    );
  }
}

class _SynAckMarkPainter extends CustomPainter {
  const _SynAckMarkPainter({
    required this.bg,
    required this.fg,
    required this.dot,
  });

  final Color bg;
  final Color fg;
  final Color dot;

  @override
  void paint(Canvas canvas, Size size) {
    final w = size.width;
    final h = size.height;
    final r = w * 0.22;

    // Rounded architectural square base
    canvas.drawRRect(
      RRect.fromRectAndRadius(Offset.zero & size, Radius.circular(r)),
      Paint()..color = bg,
    );

    final stroke = Paint()
      ..color = fg
      ..style = PaintingStyle.stroke
      ..strokeWidth = (w * 0.088).clamp(1.4, 4.2)
      ..strokeCap = StrokeCap.butt
      ..strokeJoin = StrokeJoin.miter;

    // Interlocking geometric handshake clasp (matches Swiss industrial app icon):
    // Left chamfered chevron clasp weaving over-under with right clasp
    final leftClasp = Path()
      ..moveTo(w * 0.54, h * 0.34)
      ..lineTo(w * 0.42, h * 0.22)
      ..lineTo(w * 0.19, h * 0.45)
      ..lineTo(w * 0.19, h * 0.55)
      ..lineTo(w * 0.42, h * 0.78)
      ..lineTo(w * 0.58, h * 0.62);

    final rightClasp = Path()
      ..moveTo(w * 0.46, h * 0.66)
      ..lineTo(w * 0.58, h * 0.78)
      ..lineTo(w * 0.81, h * 0.55)
      ..lineTo(w * 0.81, h * 0.45)
      ..lineTo(w * 0.58, h * 0.22)
      ..lineTo(w * 0.42, h * 0.38);

    canvas.drawPath(leftClasp, stroke);
    canvas.drawPath(rightClasp, stroke);

    // Central emerald precision handshake nexus dot
    canvas.drawCircle(
      Offset(w * 0.50, h * 0.50),
      (w * 0.078).clamp(1.5, 4.8),
      Paint()..color = dot,
    );
  }

  @override
  bool shouldRepaint(covariant _SynAckMarkPainter old) =>
      old.bg != bg || old.fg != fg || old.dot != dot;
}

/// Swiss architectural section label with subtle monospace index or counter.
class SynAckSectionHeader extends StatelessWidget {
  const SynAckSectionHeader({
    super.key,
    required this.title,
    this.code,
    this.trailing,
  });

  final String title;
  final String? code;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Row(
      children: [
        if (code != null) ...[
          ExcludeSemantics(
            child: Text(
              code!,
              style: SynAckTheme.mono(
                context,
                fontSize: 10.5,
                fontWeight: FontWeight.w600,
                color: pal.onSurfaceVariant,
              ),
            ),
          ),
          const SizedBox(width: 8),
        ],
        Expanded(
          child: Semantics(
            header: true,
            child: Text(
              title,
              style: theme.textTheme.labelMedium?.copyWith(
                color: pal.onSurfaceVariant,
                letterSpacing: 0.5,
              ),
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ),
        if (trailing != null) trailing!,
      ],
    );
  }
}

/// Precision hairline surface container (replaces repetitive Material cards
/// where a clean sheet with optional top highlight is needed).
class SynAckSheet extends StatelessWidget {
  const SynAckSheet({
    super.key,
    required this.child,
    this.padding = const EdgeInsets.all(18),
    this.borderColor,
    this.backgroundColor,
    this.borderWidth = 1,
    this.radius = 8,
  });

  final Widget child;
  final EdgeInsetsGeometry padding;
  final Color? borderColor;
  final Color? backgroundColor;
  final double borderWidth;
  final double radius;

  @override
  Widget build(BuildContext context) {
    final pal = context.palette;
    return AnimatedContainer(
      duration: SynAckMotion.duration(context, SynAckMotion.micro),
      curve: SynAckMotion.enterCurve,
      decoration: BoxDecoration(
        color: backgroundColor ?? pal.surfaceLowest,
        borderRadius: BorderRadius.circular(radius),
        border: Border.all(
          color: borderColor ?? pal.outlineVariant,
          width: borderWidth,
        ),
      ),
      child: Padding(padding: padding, child: child),
    );
  }
}

/// Compact architectural telemetry pill (status dot + crisp text).
class SynAckStatusPill extends StatelessWidget {
  const SynAckStatusPill({
    super.key,
    required this.label,
    this.dotColor,
    this.backgroundColor,
    this.foregroundColor,
    this.pulsing = false,
    this.mono = false,
  });

  final String label;
  final Color? dotColor;
  final Color? backgroundColor;
  final Color? foregroundColor;
  final bool pulsing;
  final bool mono;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final fg = foregroundColor ?? pal.onSurfaceVariant;
    final bg = backgroundColor ?? pal.surfaceLow;

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(4),
        border: Border.all(color: pal.outlineVariant.withValues(alpha: 0.7)),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (dotColor != null) ...[
            SynAckPulseDot(color: dotColor!, size: 6.5, pulsing: pulsing),
            const SizedBox(width: 6),
          ],
          Text(
            label,
            style: mono
                ? SynAckTheme.mono(context, fontSize: 11, fontWeight: FontWeight.w600, color: fg)
                : theme.textTheme.labelSmall?.copyWith(color: fg, fontWeight: FontWeight.w600),
          ),
        ],
      ),
    );
  }
}

/// Desktop top segmented navigation (Direction A: Architectural Header Rail).
class SynAckTopSegmentedNav extends StatelessWidget {
  const SynAckTopSegmentedNav({
    super.key,
    required this.items,
    required this.selectedIndex,
    required this.onSelect,
  });

  final List<({String label, int badgeCount})> items;
  final int selectedIndex;
  final ValueChanged<int> onSelect;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final dur = SynAckMotion.duration(context, SynAckMotion.micro);

    return Container(
      padding: const EdgeInsets.all(3),
      decoration: BoxDecoration(
        color: theme.colorScheme.surface,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: pal.outlineVariant),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          for (var i = 0; i < items.length; i++)
            _TopNavSegment(
              label: items[i].label,
              badgeCount: items[i].badgeCount,
              active: i == selectedIndex,
              duration: dur,
              onTap: () => onSelect(i),
            ),
        ],
      ),
    );
  }
}

class _TopNavSegment extends StatefulWidget {
  const _TopNavSegment({
    required this.label,
    required this.badgeCount,
    required this.active,
    required this.duration,
    required this.onTap,
  });

  final String label;
  final int badgeCount;
  final bool active;
  final Duration duration;
  final VoidCallback onTap;

  @override
  State<_TopNavSegment> createState() => _TopNavSegmentState();
}

class _TopNavSegmentState extends State<_TopNavSegment> {
  bool _hovered = false;
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final bg = widget.active
        ? theme.colorScheme.primary
        : (_hovered || _focused ? pal.surfaceLow : Colors.transparent);
    final fg = widget.active
        ? theme.colorScheme.onPrimary
        : (_hovered || _focused ? theme.colorScheme.onSurface : pal.onSurfaceVariant);
    final semanticLabel = widget.badgeCount > 0
        ? '${widget.label}，${widget.badgeCount} 项待处理'
        : widget.label;

    return Semantics(
      button: true,
      selected: widget.active,
      label: semanticLabel,
      excludeSemantics: true,
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          borderRadius: BorderRadius.circular(4),
          onHover: (h) => setState(() => _hovered = h),
          onFocusChange: (f) => setState(() => _focused = f),
          onTap: widget.onTap,
          child: AnimatedContainer(
            duration: widget.duration,
            curve: SynAckMotion.enterCurve,
            constraints: const BoxConstraints(minHeight: 34),
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 7),
            decoration: BoxDecoration(
              color: bg,
              borderRadius: BorderRadius.circular(4),
              border: _focused
                  ? Border.all(color: theme.colorScheme.primary, width: 1.5)
                  : null,
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  widget.label,
                  style: theme.textTheme.bodySmall?.copyWith(
                    fontWeight: widget.active ? FontWeight.w600 : FontWeight.w500,
                    color: fg,
                    height: 1.15,
                  ),
                ),
                if (widget.badgeCount > 0) ...[
                  const SizedBox(width: 6),
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
                    decoration: BoxDecoration(
                      color: theme.colorScheme.error,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Text(
                      '${widget.badgeCount}',
                      style: TextStyle(
                        color: theme.colorScheme.onError,
                        fontSize: 9.5,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Mobile architectural bottom navigation bar (48dp+ touch targets, SafeArea,
/// crisp top active hairline bar, optional haptic selection click).
class SynAckMobileBottomNav extends StatelessWidget {
  const SynAckMobileBottomNav({
    super.key,
    required this.items,
    required this.selectedIndex,
    required this.onSelect,
  });

  final List<({String label, IconData icon, IconData activeIcon, int badgeCount})> items;
  final int selectedIndex;
  final ValueChanged<int> onSelect;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final dur = SynAckMotion.duration(context, SynAckMotion.micro);

    return Container(
      decoration: BoxDecoration(
        color: pal.surfaceLowest,
        border: Border(top: BorderSide(color: pal.outlineVariant)),
      ),
      child: SafeArea(
        top: false,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: 58),
          child: Row(
            children: [
              for (var i = 0; i < items.length; i++)
                Expanded(
                  child: Semantics(
                    button: true,
                    selected: i == selectedIndex,
                    excludeSemantics: true,
                    label: items[i].badgeCount > 0
                        ? '${items[i].label}，${items[i].badgeCount} 项待处理'
                        : items[i].label,
                    child: InkWell(
                      onTap: () {
                        if (i != selectedIndex) {
                          HapticFeedback.selectionClick();
                        }
                        onSelect(i);
                      },
                      child: Stack(
                        alignment: Alignment.center,
                        children: [
                          Positioned(
                            top: 0,
                            left: 16,
                            right: 16,
                            child: AnimatedContainer(
                              duration: dur,
                              curve: SynAckMotion.enterCurve,
                              height: 2,
                              decoration: BoxDecoration(
                                color: i == selectedIndex
                                    ? theme.colorScheme.primary
                                    : Colors.transparent,
                                borderRadius: const BorderRadius.vertical(
                                  bottom: Radius.circular(2),
                                ),
                              ),
                            ),
                          ),
                          Padding(
                            padding: const EdgeInsets.symmetric(vertical: 8),
                            child: Column(
                              mainAxisSize: MainAxisSize.min,
                              mainAxisAlignment: MainAxisAlignment.center,
                              children: [
                                Stack(
                                  clipBehavior: Clip.none,
                                  children: [
                                    Icon(
                                      i == selectedIndex ? items[i].activeIcon : items[i].icon,
                                      size: 21,
                                      color: i == selectedIndex
                                          ? theme.colorScheme.primary
                                          : pal.onSurfaceVariant,
                                    ),
                                    if (items[i].badgeCount > 0)
                                      Positioned(
                                        right: -6,
                                        top: -3,
                                        child: Container(
                                          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 0.5),
                                          decoration: BoxDecoration(
                                            color: theme.colorScheme.error,
                                            borderRadius: BorderRadius.circular(999),
                                          ),
                                          child: Text(
                                            '${items[i].badgeCount}',
                                            style: TextStyle(
                                              color: theme.colorScheme.onError,
                                              fontSize: 9.5,
                                              fontWeight: FontWeight.w700,
                                            ),
                                          ),
                                        ),
                                      ),
                                  ],
                                ),
                                const SizedBox(height: 3),
                                Text(
                                  items[i].label,
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: theme.textTheme.labelSmall?.copyWith(
                                    fontWeight: i == selectedIndex ? FontWeight.w600 : FontWeight.w500,
                                    color: i == selectedIndex
                                        ? theme.colorScheme.primary
                                        : pal.onSurfaceVariant,
                                  ),
                                ),
                              ],
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Visual live encrypted bridge for the active persistent session hero:
/// `本机 ═══ IPv6 · TLS 1.3 ═══ PeerName`
class SynAckEncryptedBridge extends StatelessWidget {
  const SynAckEncryptedBridge({
    super.key,
    required this.localName,
    required this.peerName,
    required this.peerFingerprint,
    required this.connectionTier,
    this.isActiveTransfer = false,
  });

  final String localName;
  final String peerName;
  final String peerFingerprint;
  final String connectionTier;
  final bool isActiveTransfer;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 14),
      decoration: BoxDecoration(
        color: pal.surfaceLow,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: pal.outlineVariant),
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final compact = constraints.maxWidth < 380;
          if (compact) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    SynAckPulseDot(color: pal.success, size: 7, pulsing: isActiveTransfer),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        '$localName ↔ $peerName',
                        style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 6),
                Wrap(
                  spacing: 8,
                  runSpacing: 4,
                  children: [
                    Text(
                      '$connectionTier · TLS 1.3',
                      style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.success, fontWeight: FontWeight.w600),
                    ),
                    Text(
                      '指纹 $peerFingerprint',
                      style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.onSurfaceVariant),
                    ),
                  ],
                ),
              ],
            );
          }

          return Row(
            children: [
              // Local endpoint
              Flexible(
                flex: 2,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'LOCAL',
                      style: SynAckTheme.mono(
                        context,
                        fontSize: 9.5,
                        color: pal.onSurfaceVariant,
                        letterSpacing: 0.8,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      localName,
                      style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 12),
              // Precision bridge line + cipher label
              Expanded(
                flex: 3,
                child: Column(
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                      decoration: BoxDecoration(
                        color: pal.successContainer,
                        borderRadius: BorderRadius.circular(4),
                      ),
                      child: Text(
                        '$connectionTier · TLS 1.3',
                        style: SynAckTheme.mono(
                          context,
                          fontSize: 10.5,
                          fontWeight: FontWeight.w600,
                          color: pal.success,
                        ),
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    const SizedBox(height: 6),
                    Row(
                      children: [
                        Container(
                          width: 6,
                          height: 6,
                          decoration: BoxDecoration(color: pal.success, shape: BoxShape.circle),
                        ),
                        Expanded(
                          child: Container(
                            height: 1.5,
                            color: pal.success.withValues(alpha: 0.55),
                          ),
                        ),
                        SynAckPulseDot(color: pal.success, size: 6.5, pulsing: isActiveTransfer),
                      ],
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 12),
              // Remote peer endpoint
              Flexible(
                flex: 2,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    Text(
                      peerFingerprint.isEmpty ? 'PEER' : peerFingerprint,
                      style: SynAckTheme.mono(
                        context,
                        fontSize: 9.5,
                        color: pal.onSurfaceVariant,
                        letterSpacing: 0.4,
                      ),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                    const SizedBox(height: 2),
                    Text(
                      peerName,
                      style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w700),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.end,
                    ),
                  ],
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}
