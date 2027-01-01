import 'dart:io';
import 'dart:ui';

import 'package:desktop_drop/desktop_drop.dart';
import 'package:flutter/material.dart';

import 'core/app_controller.dart';
import 'l10n/strings.dart';
import 'pages/devices_page.dart';
import 'pages/files_page.dart';
import 'pages/groups_page.dart';
import 'pages/settings_page.dart';
import 'theme/synack_motion.dart';
import 'theme/synack_theme.dart';
import 'widgets/security_dialogs.dart';
import 'widgets/synack_components.dart';

void main() {
  WidgetsFlutterBinding.ensureInitialized();
  runApp(const SynAckApp());
}

class SynAckApp extends StatefulWidget {
  const SynAckApp({super.key});

  @override
  State<SynAckApp> createState() => _SynAckAppState();
}

class _SynAckAppState extends State<SynAckApp> {
  final AppController _ctrl = AppController();

  @override
  void initState() {
    super.initState();
    FlutterError.onError = (details) {
      FlutterError.presentError(details);
      _ctrl.logUI('ERROR', 'FlutterError: ${details.exceptionAsString()}', {
        'library': details.library ?? '',
        'stack': details.stack?.toString().split('\n').take(8).join('\n') ?? '',
      });
    };
    PlatformDispatcher.instance.onError = (error, stack) {
      _ctrl.logUI('ERROR', 'Uncaught UI error: $error', {
        'stack': stack.toString().split('\n').take(8).join('\n'),
      });
      return false;
    };
    _ctrl.initialize();
  }

  @override
  void dispose() {
    _ctrl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: _ctrl,
      builder: (context, _) {
        final s = S(_ctrl.language);
        return MaterialApp(
          title: s.t('app.title'),
          debugShowCheckedModeBanner: false,
          theme: SynAckTheme.light(),
          darkTheme: SynAckTheme.dark(),
          themeMode: ThemeMode.system,
          home: _SynAckShell(ctrl: _ctrl, s: s),
        );
      },
    );
  }
}

class _SynAckShell extends StatefulWidget {
  const _SynAckShell({required this.ctrl, required this.s});

  final AppController ctrl;
  final S s;

  @override
  State<_SynAckShell> createState() => _SynAckShellState();
}

class _SynAckShellState extends State<_SynAckShell> {
  int _tabIndex = 0;
  bool _dragging = false;

  @override
  void initState() {
    super.initState();
    widget.ctrl.onPendingFilesArrived = () {
      if (!mounted) return;
      if (_tabIndex != 0 && !(_tabIndex == 1 && widget.ctrl.hasActiveGroups)) {
        setState(() => _tabIndex = 0);
      }
    };
    widget.ctrl.onVerifyPrompt = (prompt) async {
      if (!mounted) return;
      final accepted = await showVerifyDialog(context, prompt, widget.s);
      widget.ctrl.respondVerify(prompt.requestId, accepted);
    };
    widget.ctrl.onOfferPrompt = (prompt) async {
      if (!mounted) return;
      final accepted = await showOfferDialog(context, prompt, widget.s);
      widget.ctrl.respondOffer(prompt.requestId, accepted);
    };
    widget.ctrl.onErrorNotice = (title, message, suggestion) {
      if (!mounted) return;
      showSynAckDialog<void>(
        context: context,
        builder: (ctx) {
          final theme = Theme.of(ctx);
          final pal = ctx.palette;
          return Dialog(
            insetPadding: const EdgeInsets.symmetric(horizontal: 20, vertical: 24),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 440),
              child: Padding(
                padding: const EdgeInsets.all(22),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Container(
                          width: 28,
                          height: 28,
                          decoration: BoxDecoration(
                            color: pal.errorContainer,
                            borderRadius: BorderRadius.circular(6),
                          ),
                          child: Icon(Icons.error_outline_rounded, size: 17, color: theme.colorScheme.error),
                        ),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Text(
                            title,
                            style: theme.textTheme.titleMedium,
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 14),
                    Flexible(
                      child: SingleChildScrollView(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(message, style: theme.textTheme.bodyMedium),
                            if (suggestion != null && suggestion.isNotEmpty) ...[
                              const SizedBox(height: 12),
                              Container(
                                width: double.infinity,
                                padding: const EdgeInsets.all(10),
                                decoration: BoxDecoration(
                                  color: pal.surfaceLow,
                                  borderRadius: BorderRadius.circular(6),
                                  border: Border.all(color: pal.outlineVariant),
                                ),
                                child: Text(
                                  '建议：$suggestion',
                                  style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                                ),
                              ),
                            ],
                          ],
                        ),
                      ),
                    ),
                    const SizedBox(height: 18),
                    Align(
                      alignment: Alignment.centerRight,
                      child: FilledButton(
                        onPressed: () => Navigator.pop(ctx),
                        child: const Text('确定'),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          );
        },
      );
    };
    widget.ctrl.onInfoNotice = (message) {
      if (!mounted) return;
      ScaffoldMessenger.of(context)
        ..hideCurrentSnackBar()
        ..showSnackBar(SnackBar(content: Text(message)));
    };
  }

  void _selectTab(int index) {
    if (_tabIndex == index) return;
    setState(() => _tabIndex = index);
    if (index == 0 || index == 1 || index == 2) {
      widget.ctrl.refreshAll();
    }
  }

  @override
  Widget build(BuildContext context) {
    final ctrl = widget.ctrl;
    final s = widget.s;

    if (ctrl.initError != null) {
      return Scaffold(
        body: Center(
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 460),
              child: SynAckSheet(
                borderColor: Theme.of(context).colorScheme.error.withValues(alpha: 0.45),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        const SynAckMark(size: 24),
                        const SizedBox(width: 10),
                        Text('初始化 SynAck 核心失败', style: Theme.of(context).textTheme.titleMedium),
                      ],
                    ),
                    const SizedBox(height: 12),
                    SelectableText(
                      ctrl.initError!,
                      style: SynAckTheme.mono(context, fontSize: 12),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      );
    }

    if (!ctrl.initialized) {
      return Scaffold(
        body: Center(
          child: Semantics(
            liveRegion: true,
            label: '正在初始化握手 SynAck 核心',
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const SynAckMark(size: 36),
                const SizedBox(height: 16),
                if (!SynAckMotion.reduced(context))
                  SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: Theme.of(context).colorScheme.primary,
                      semanticsLabel: '正在初始化',
                    ),
                  ),
                const SizedBox(height: 10),
                Text(
                  '正在初始化...',
                  style: Theme.of(context)
                      .textTheme
                      .bodySmall
                      ?.copyWith(color: context.palette.onSurfaceVariant),
                ),
              ],
            ),
          ),
        ),
      );
    }

    final width = MediaQuery.sizeOf(context).width;
    final isDesktop = width >= 760;
    final page = switch (_tabIndex) {
      0 => DevicesPage(ctrl: ctrl, s: s),
      1 => GroupsPage(ctrl: ctrl, s: s),
      2 => FilesPage(ctrl: ctrl, s: s),
      _ => SettingsPage(ctrl: ctrl, s: s),
    };
    final pendingJoins = ctrl.allPendingGroupJoins;

    final banners = Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        SynAckAnimatedExpand(
          visible: pendingJoins.isNotEmpty,
          child: pendingJoins.isNotEmpty
              ? _buildWeakJoinGlobalBanner(context, ctrl, s, pendingJoins.first)
              : const SizedBox.shrink(),
        ),
        SynAckAnimatedExpand(
          visible: ctrl.isConnectingOrActive,
          child: ctrl.isConnectingOrActive
              ? _buildLiveActivityBanner(context, ctrl, s)
              : const SizedBox.shrink(),
        ),
      ],
    );

    Widget scaffold;
    if (isDesktop) {
      scaffold = Scaffold(
        body: Column(
          children: [
            _buildDesktopArchitecturalHeader(context, ctrl, s, width, pendingJoins.length),
            Divider(height: 1, thickness: 1, color: context.palette.outlineVariant),
            banners,
            Expanded(
              child: SynAckPageSwitcher(tabKey: _tabIndex, child: page),
            ),
            Divider(height: 1, thickness: 1, color: context.palette.outlineVariant),
            _buildDesktopTelemetryFooter(context, ctrl, s),
          ],
        ),
      );
    } else {
      scaffold = Scaffold(
        appBar: _buildMobileAppBar(context, ctrl, s),
        body: Column(
          children: [
            banners,
            Expanded(
              child: SynAckPageSwitcher(tabKey: _tabIndex, child: page),
            ),
          ],
        ),
        bottomNavigationBar: SynAckMobileBottomNav(
          selectedIndex: _tabIndex,
          onSelect: _selectTab,
          items: [
            (
              label: s.t('tab.devices'),
              icon: Icons.devices_outlined,
              activeIcon: Icons.devices_rounded,
              badgeCount: 0,
            ),
            (
              label: s.t('tab.groups'),
              icon: Icons.hub_outlined,
              activeIcon: Icons.hub_rounded,
              badgeCount: pendingJoins.length,
            ),
            (
              label: s.t('tab.files'),
              icon: Icons.swap_horiz_rounded,
              activeIcon: Icons.swap_horiz_rounded,
              badgeCount: 0,
            ),
            (
              label: s.t('tab.settings'),
              icon: Icons.tune_outlined,
              activeIcon: Icons.tune_rounded,
              badgeCount: 0,
            ),
          ],
        ),
      );
    }

    if (Platform.isWindows || Platform.isLinux || Platform.isMacOS) {
      return DropTarget(
        onDragEntered: (_) {
          if (mounted && !_dragging) setState(() => _dragging = true);
        },
        onDragExited: (_) {
          if (mounted && _dragging) setState(() => _dragging = false);
        },
        onDragDone: (details) {
          if (mounted && _dragging) setState(() => _dragging = false);
          final paths = details.files.map((f) => f.path).where((p) => p.isNotEmpty).toList();
          if (paths.isNotEmpty) {
            ctrl.enqueuePendingFiles(paths, source: 'drop');
          }
        },
        child: Stack(
          children: [
            scaffold,
            Positioned.fill(
              child: ExcludeSemantics(
                excluding: !_dragging,
                child: IgnorePointer(
                  ignoring: !_dragging,
                  child: AnimatedOpacity(
                    duration: SynAckMotion.duration(context, SynAckMotion.micro),
                    curve: SynAckMotion.enterCurve,
                    opacity: _dragging ? 1.0 : 0.0,
                    child: _buildDesktopDropOverlay(context, ctrl, s),
                  ),
                ),
              ),
            ),
          ],
        ),
      );
    }

    return scaffold;
  }

  /// Direction A Architectural Top Header (Windows & Linux).
  Widget _buildDesktopArchitecturalHeader(
    BuildContext context,
    AppController ctrl,
    S s,
    double width,
    int pendingJoinCount,
  ) {
    final info = ctrl.info;
    final theme = Theme.of(context);
    final pal = context.palette;
    final showDeviceName = width >= 960;
    final showFingerprint = width >= 840;
    final isLive = ctrl.pairedSession != null || ctrl.discoverable || ctrl.isConnectingOrActive;

    return Container(
      constraints: const BoxConstraints(minHeight: 56),
      color: pal.surfaceLowest,
      padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 8),
      child: Row(
        children: [
          const SynAckMark(size: 26),
          const SizedBox(width: 10),
          Row(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.baseline,
            textBaseline: TextBaseline.alphabetic,
            children: [
              Text(
                s.isEn ? 'SynAck' : '握手',
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w700,
                  letterSpacing: -0.2,
                ),
              ),
              if (!s.isEn) ...[
                const SizedBox(width: 5),
                Text(
                  'SYNACK',
                  style: SynAckTheme.mono(
                    context,
                    fontSize: 11,
                    fontWeight: FontWeight.w500,
                    letterSpacing: 0.9,
                    color: pal.onSurfaceVariant,
                  ),
                ),
              ],
            ],
          ),
          const SizedBox(width: 22),
          SynAckTopSegmentedNav(
            selectedIndex: _tabIndex,
            onSelect: _selectTab,
            items: [
              (label: s.t('tab.devices'), badgeCount: 0),
              (label: s.t('tab.groups'), badgeCount: pendingJoinCount),
              (label: s.t('tab.files'), badgeCount: 0),
              (label: s.t('tab.settings'), badgeCount: 0),
            ],
          ),
          const Spacer(),
          if (showDeviceName) ...[
            Text(
              info?.deviceName ?? 'SynAck',
              style: SynAckTheme.mono(context, fontSize: 12, fontWeight: FontWeight.w600),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
            _headerRuleDivider(pal),
          ],
          if (showFingerprint && (info?.fingerprint.isNotEmpty ?? false)) ...[
            Text(
              info!.fingerprint,
              style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.onSurfaceVariant),
            ),
            _headerRuleDivider(pal),
          ],
          SynAckStatusPill(
            label: (info?.ipv6Ready == true) ? s.t('status.ipv6_ready') : s.t('status.ipv6_none'),
            dotColor: (info?.ipv6Ready == true) ? pal.success : pal.onSurfaceVariant,
            backgroundColor: (info?.ipv6Ready == true) ? pal.successContainer : pal.surfaceLow,
            foregroundColor: (info?.ipv6Ready == true) ? pal.success : pal.onSurfaceVariant,
            pulsing: isLive && (info?.ipv6Ready == true),
          ),
        ],
      ),
    );
  }

  Widget _headerRuleDivider(SynAckPalette pal) {
    return Container(
      width: 1,
      height: 14,
      margin: const EdgeInsets.symmetric(horizontal: 12),
      color: pal.outlineVariant,
    );
  }

  /// Quiet architectural telemetry footer strip (Desktop).
  Widget _buildDesktopTelemetryFooter(BuildContext context, AppController ctrl, S s) {
    final pal = context.palette;
    final paired = ctrl.pairedSession;
    final activeGroups = ctrl.groups.where((g) => g.active).length;

    final statusText = paired != null
        ? '持久加密通道 · ${paired.peerName} (${paired.connectionTier} · TLS 1.3)'
        : (activeGroups > 0
            ? '群组在线 · $activeGroups 个覆盖网活跃'
            : (ctrl.statusMessage.isEmpty ? s.t('status.idle') : ctrl.statusMessage));

    final isLive = paired != null || activeGroups > 0 || ctrl.discoverable;

    return Container(
      constraints: const BoxConstraints(minHeight: 30),
      color: pal.surfaceLowest,
      padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 6),
      child: Row(
        children: [
          SynAckPulseDot(
            color: isLive ? pal.success : pal.onSurfaceVariant,
            size: 6,
            pulsing: ctrl.isConnectingOrActive,
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              statusText,
              style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
          const SizedBox(width: 16),
          Text(
            'TLS 1.3 · BLAKE3 · ZERO-RELAY',
            style: SynAckTheme.mono(
              context,
              fontSize: 10.5,
              letterSpacing: 0.6,
              color: pal.onSurfaceVariant,
            ),
          ),
        ],
      ),
    );
  }

  PreferredSizeWidget _buildMobileAppBar(BuildContext context, AppController ctrl, S s) {
    final info = ctrl.info;
    final theme = Theme.of(context);
    final pal = context.palette;
    final connected = ctrl.pairedSession != null;
    final ipv6 = info?.ipv6Ready == true;

    return AppBar(
      backgroundColor: pal.surfaceLowest,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      scrolledUnderElevation: 0,
      toolbarHeight: 52,
      bottom: PreferredSize(
        preferredSize: const Size.fromHeight(1),
        child: Divider(height: 1, thickness: 1, color: pal.outlineVariant),
      ),
      title: Row(
        children: [
          const SynAckMark(size: 24),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  info?.deviceName ?? s.t('app.title'),
                  style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                  overflow: TextOverflow.ellipsis,
                ),
                if (info?.fingerprint.isNotEmpty ?? false)
                  Text(
                    info!.fingerprint,
                    style: SynAckTheme.mono(context, fontSize: 10.5, color: pal.onSurfaceVariant),
                    overflow: TextOverflow.ellipsis,
                  ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          SynAckStatusPill(
            label: connected ? '已连接' : (ipv6 ? 'IPv6 就绪' : '局域网'),
            dotColor: (connected || ipv6) ? pal.success : pal.onSurfaceVariant,
            backgroundColor: (connected || ipv6) ? pal.successContainer : pal.surfaceLow,
            foregroundColor: (connected || ipv6) ? pal.success : pal.onSurfaceVariant,
            pulsing: connected || ctrl.isConnectingOrActive,
          ),
        ],
      ),
    );
  }

  Widget _buildWeakJoinGlobalBanner(BuildContext context, AppController ctrl, S s, PendingJoinModel pj) {
    final theme = Theme.of(context);
    final pal = context.palette;
    return Semantics(
      container: true,
      liveRegion: true,
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 8),
        decoration: BoxDecoration(
          color: pal.warningContainer,
          border: Border(bottom: BorderSide(color: pal.warning.withValues(alpha: 0.35))),
        ),
        child: Row(
          children: [
            SynAckPulseDot(color: pal.warning, size: 7, pulsing: true),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                '「${pj.applicantName}」申请加入群组「${pj.groupName}」（任意一人核对同意即可）',
                style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
            const SizedBox(width: 8),
            OutlinedButton(
              onPressed: () => showReviewGroupJoinDialog(context, ctrl, s, pj),
              style: OutlinedButton.styleFrom(
                padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
                side: BorderSide(color: pal.warning.withValues(alpha: 0.6)),
              ),
              child: Text(s.t('groups.review_join')),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildLiveActivityBanner(BuildContext context, AppController ctrl, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final active = ctrl.activeProgress;
    final hasProgress = active != null && active.state != 'completed';
    final text = hasProgress
        ? '${active.fileName}  ·  ${active.percent.toStringAsFixed(1)}%  ·  ${active.speedMbps.toStringAsFixed(1)} MB/s'
        : (ctrl.statusMessage.isNotEmpty ? ctrl.statusMessage : '正在处理连接...');

    return Container(
      width: double.infinity,
      decoration: BoxDecoration(
        color: pal.surfaceLow,
        border: Border(bottom: BorderSide(color: pal.outlineVariant)),
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 8),
            child: Row(
              children: [
                SynAckPulseDot(color: pal.success, size: 7, pulsing: true),
                const SizedBox(width: 10),
                Expanded(
                  child: Text(
                    text,
                    style: hasProgress
                        ? SynAckTheme.mono(context, fontSize: 12, fontWeight: FontWeight.w500)
                        : theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w500),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                if (ctrl.connectingSession || ctrl.sending || hasProgress) ...[
                  const SizedBox(width: 8),
                  TextButton(
                    onPressed: ctrl.cancelTransfer,
                    style: TextButton.styleFrom(
                      foregroundColor: theme.colorScheme.error,
                      visualDensity: VisualDensity.compact,
                      minimumSize: const Size(0, 30),
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                    ),
                    child: Text(s.t('files.cancel')),
                  ),
                ],
              ],
            ),
          ),
          if (hasProgress)
            TweenAnimationBuilder<double>(
              tween: Tween<double>(end: (active.percent / 100.0).clamp(0.0, 1.0)),
              duration: SynAckMotion.duration(context, SynAckMotion.progress),
              curve: SynAckMotion.enterCurve,
              builder: (context, value, _) => LinearProgressIndicator(
                value: value,
                minHeight: 2,
                backgroundColor: pal.outlineVariant.withValues(alpha: 0.4),
                color: pal.success,
                semanticsLabel: '文件传输进度',
                semanticsValue: '${active.percent.toStringAsFixed(0)}%',
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildDesktopDropOverlay(BuildContext context, AppController ctrl, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Container(
      color: theme.colorScheme.surface.withValues(alpha: 0.90),
      padding: const EdgeInsets.all(24),
      child: AnimatedScale(
        scale: _dragging ? 1.0 : 0.98,
        duration: SynAckMotion.duration(context, SynAckMotion.micro),
        curve: SynAckMotion.enterCurve,
        child: Container(
          decoration: BoxDecoration(
            color: pal.surfaceLowest,
            borderRadius: BorderRadius.circular(10),
            border: Border.all(color: theme.colorScheme.primary, width: 1.5),
          ),
          child: Center(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                const SynAckMark(size: 36),
                const SizedBox(height: 14),
                Text(
                  s.t('drop.overlay_title'),
                  style: theme.textTheme.titleMedium,
                ),
                const SizedBox(height: 6),
                Text(
                  ctrl.pairedSession != null
                      ? '松开后可一键发送给 ${ctrl.pairedSession!.peerName}'
                      : s.t('drop.overlay_sub'),
                  style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}
