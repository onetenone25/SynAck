import 'package:flutter/material.dart';

/// Shared physical, restrained motion tokens for 握手 SynAck.
///
/// Discipline:
/// - Motion serves spatial continuity and state clarity, never decoration.
/// - Exits are faster than enters (~60-65% duration).
/// - Strictly respects OS reduced-motion (`MediaQuery.disableAnimationsOf`).
/// - Idle state runs ZERO active Tickers (preserving idle CPU ≈ 0%).
class SynAckMotion {
  SynAckMotion._();

  static const Duration micro = Duration(milliseconds: 110);
  static const Duration panel = Duration(milliseconds: 210);
  static const Duration route = Duration(milliseconds: 220);
  static const Duration modalEnter = Duration(milliseconds: 210);
  static const Duration modalExit = Duration(milliseconds: 130);
  static const Duration progress = Duration(milliseconds: 180);

  static const Curve enterCurve = Curves.easeOutCubic;
  static const Curve exitCurve = Curves.easeInCubic;
  static const Curve standardCurve = Curves.easeOutQuart;

  static bool reduced(BuildContext context) {
    return MediaQuery.maybeDisableAnimationsOf(context) ?? false;
  }

  static Duration duration(BuildContext context, Duration normal) {
    return reduced(context) ? Duration.zero : normal;
  }
}

/// Smooth expand/collapse container for dynamic panels (connect code,
/// pending drag/share queue, weak join banners, topology view).
class SynAckAnimatedExpand extends StatelessWidget {
  const SynAckAnimatedExpand({
    super.key,
    required this.visible,
    required this.child,
    this.alignment = Alignment.topCenter,
  });

  final bool visible;
  final Widget child;
  final AlignmentGeometry alignment;

  @override
  Widget build(BuildContext context) {
    final dur = SynAckMotion.duration(context, SynAckMotion.panel);
    return ClipRect(
      child: AnimatedSize(
        duration: dur,
        curve: SynAckMotion.enterCurve,
        alignment: alignment,
        child: AnimatedOpacity(
          duration: dur,
          curve: SynAckMotion.enterCurve,
          opacity: visible ? 1.0 : 0.0,
          child: visible ? child : const SizedBox.shrink(),
        ),
      ),
    );
  }
}

/// Subtle fade + 6px directional settle switcher for top-level tab content.
class SynAckPageSwitcher extends StatelessWidget {
  const SynAckPageSwitcher({
    super.key,
    required this.tabKey,
    required this.child,
  });

  final Object tabKey;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final reduced = SynAckMotion.reduced(context);
    if (reduced) return child;
    return AnimatedSwitcher(
      duration: SynAckMotion.route,
      reverseDuration: SynAckMotion.modalExit,
      switchInCurve: SynAckMotion.enterCurve,
      switchOutCurve: SynAckMotion.exitCurve,
      layoutBuilder: (currentChild, previousChildren) {
        return Stack(
          fit: StackFit.expand,
          alignment: Alignment.topLeft,
          children: [
            ...previousChildren,
            if (currentChild != null) currentChild,
          ],
        );
      },
      transitionBuilder: (child, animation) {
        final slide = Tween<Offset>(
          begin: const Offset(0, 0.012),
          end: Offset.zero,
        ).animate(animation);
        return FadeTransition(
          opacity: animation,
          child: SlideTransition(position: slide, child: child),
        );
      },
      child: KeyedSubtree(key: ValueKey(tabKey), child: child),
    );
  }
}

/// Precision status indicator dot.
///
/// Zero-Ticker Idle Guarantee: only starts a subtle breathing ring when
/// [pulsing] is true AND reduced-motion is off. When [pulsing] is false,
/// the controller stays stopped (0% CPU).
class SynAckPulseDot extends StatefulWidget {
  const SynAckPulseDot({
    super.key,
    required this.color,
    this.size = 8,
    this.pulsing = false,
  });

  final Color color;
  final double size;
  final bool pulsing;

  @override
  State<SynAckPulseDot> createState() => _SynAckPulseDotState();
}

class _SynAckPulseDotState extends State<SynAckPulseDot>
    with TickerProviderStateMixin {
  late final AnimationController _ctrl;
  bool _running = false;

  @override
  void initState() {
    super.initState();
    _ctrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 1800),
    );
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncTicker();
  }

  @override
  void didUpdateWidget(covariant SynAckPulseDot oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.pulsing != widget.pulsing) {
      _syncTicker();
    }
  }

  void _syncTicker() {
    final shouldRun = widget.pulsing && !SynAckMotion.reduced(context);
    if (shouldRun) {
      if (!_running) {
        _running = true;
        _ctrl.repeat();
      }
    } else {
      if (_running) {
        _running = false;
        _ctrl.stop();
        _ctrl.value = 0.0;
      }
    }
  }

  @override
  void dispose() {
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final outer = widget.size * 2.1;
    if (!_running) {
      return SizedBox(
        width: widget.size,
        height: widget.size,
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: widget.color,
            shape: BoxShape.circle,
          ),
        ),
      );
    }

    return RepaintBoundary(
      child: SizedBox(
        width: outer,
        height: outer,
        child: AnimatedBuilder(
          animation: _ctrl,
          builder: (context, _) {
            final t = Curves.easeOut.transform(_ctrl.value);
            final ringSize = widget.size + (outer - widget.size) * t;
            final alpha = (1.0 - t) * 0.42;
            return Stack(
              alignment: Alignment.center,
              children: [
                Container(
                  width: ringSize,
                  height: ringSize,
                  decoration: BoxDecoration(
                    shape: BoxShape.circle,
                    color: widget.color.withValues(alpha: alpha),
                  ),
                ),
                Container(
                  width: widget.size,
                  height: widget.size,
                  decoration: BoxDecoration(
                    color: widget.color,
                    shape: BoxShape.circle,
                  ),
                ),
              ],
            );
          },
        ),
      ),
    );
  }
}

/// Restrained dialog transition: clean fade + 0.96 -> 1.0 scale, faster exit.
Future<T?> showSynAckDialog<T>({
  required BuildContext context,
  required WidgetBuilder builder,
  bool barrierDismissible = true,
  Color barrierColor = const Color(0x730B0C0E),
}) {
  final reduced = SynAckMotion.reduced(context);
  return showGeneralDialog<T>(
    context: context,
    barrierDismissible: barrierDismissible,
    barrierLabel: MaterialLocalizations.of(context).modalBarrierDismissLabel,
    barrierColor: barrierColor,
    transitionDuration: reduced ? Duration.zero : SynAckMotion.modalEnter,
    pageBuilder: (ctx, _, __) => builder(ctx),
    transitionBuilder: (ctx, animation, secondaryAnimation, child) {
      if (reduced) return child;
      final curved = CurvedAnimation(
        parent: animation,
        curve: SynAckMotion.enterCurve,
        reverseCurve: SynAckMotion.exitCurve,
      );
      return FadeTransition(
        opacity: curved,
        child: ScaleTransition(
          scale: Tween<double>(begin: 0.965, end: 1.0).animate(curved),
          child: child,
        ),
      );
    },
  );
}
