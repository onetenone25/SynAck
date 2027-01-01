import 'dart:io';

import 'package:desktop_drop/desktop_drop.dart';
import 'package:flutter/material.dart';

import 'core/app_controller.dart';
import 'l10n/strings.dart';
import 'pages/devices_page.dart';
import 'pages/files_page.dart';
import 'pages/groups_page.dart';
import 'pages/settings_page.dart';
import 'theme/synack_theme.dart';
import 'widgets/security_dialogs.dart';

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
      // Stay on Groups tab if user is already working inside an active group;
      // otherwise navigate to Devices tab so queued files are immediately actionable.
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
      showDialog<void>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: Text(title),
          content: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(message),
                if (suggestion != null && suggestion.isNotEmpty) ...[
                  const SizedBox(height: 12),
                  Text('建议：$suggestion', style: Theme.of(ctx).textTheme.bodySmall),
                ],
              ],
            ),
          ),
          actions: [
            FilledButton(onPressed: () => Navigator.pop(ctx), child: const Text('确定')),
          ],
        ),
      );
    };
    widget.ctrl.onInfoNotice = (message) {
      if (!mounted) return;
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(message)));
    };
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
            child: Text('初始化 SynAck 核心失败：\n${ctrl.initError}'),
          ),
        ),
      );
    }

    if (!ctrl.initialized) {
      return const Scaffold(
        body: Center(child: CircularProgressIndicator()),
      );
    }

    final isDesktop = MediaQuery.sizeOf(context).width >= 760;
    final page = switch (_tabIndex) {
      0 => DevicesPage(ctrl: ctrl, s: s),
      1 => GroupsPage(ctrl: ctrl, s: s),
      2 => FilesPage(ctrl: ctrl, s: s),
      _ => SettingsPage(ctrl: ctrl, s: s),
    };
    final pendingJoins = ctrl.allPendingGroupJoins;

    Widget scaffold;
    if (isDesktop) {
      scaffold = Scaffold(
        body: Row(
          children: [
            _buildDesktopSidebar(context, ctrl, s),
            VerticalDivider(width: 1, thickness: 1, color: context.palette.outlineVariant),
            Expanded(
              child: Column(
                children: [
                  _buildDesktopTopBar(context, ctrl, s),
                  Divider(height: 1, thickness: 1, color: context.palette.outlineVariant),
                  if (pendingJoins.isNotEmpty)
                    _buildWeakJoinGlobalBanner(context, ctrl, s, pendingJoins.first),
                  if (ctrl.isConnectingOrActive) _buildLiveActivityBanner(context, ctrl, s),
                  Expanded(child: page),
                ],
              ),
            ),
          ],
        ),
      );
    } else {
      scaffold = Scaffold(
        appBar: _buildMobileAppBar(context, ctrl, s),
        body: Column(
          children: [
            if (pendingJoins.isNotEmpty)
              _buildWeakJoinGlobalBanner(context, ctrl, s, pendingJoins.first),
            if (ctrl.isConnectingOrActive) _buildLiveActivityBanner(context, ctrl, s),
            Expanded(child: page),
          ],
        ),
        bottomNavigationBar: Container(
          decoration: BoxDecoration(
            border: Border(top: BorderSide(color: context.palette.outlineVariant)),
          ),
          child: NavigationBar(
            selectedIndex: _tabIndex,
            onDestinationSelected: (i) {
              setState(() => _tabIndex = i);
              if (i == 0 || i == 1 || i == 2) ctrl.refreshAll();
            },
            destinations: [
              NavigationDestination(
                icon: const Icon(Icons.devices_outlined),
                selectedIcon: const Icon(Icons.devices_rounded),
                label: s.t('tab.devices'),
              ),
              NavigationDestination(
                icon: Badge(
                  isLabelVisible: pendingJoins.isNotEmpty,
                  label: Text('${pendingJoins.length}'),
                  child: const Icon(Icons.hub_outlined),
                ),
                selectedIcon: Badge(
                  isLabelVisible: pendingJoins.isNotEmpty,
                  label: Text('${pendingJoins.length}'),
                  child: const Icon(Icons.hub_rounded),
                ),
                label: s.t('tab.groups'),
              ),
              NavigationDestination(
                icon: const Icon(Icons.swap_horiz_rounded),
                selectedIcon: const Icon(Icons.swap_horiz_rounded),
                label: s.t('tab.files'),
              ),
              NavigationDestination(
                icon: const Icon(Icons.settings_outlined),
                selectedIcon: const Icon(Icons.settings_rounded),
                label: s.t('tab.settings'),
              ),
            ],
          ),
        ),
      );
    }

    if (Platform.isWindows || Platform.isLinux || Platform.isMacOS) {
      return DropTarget(
        onDragEntered: (_) {
          if (mounted) setState(() => _dragging = true);
        },
        onDragExited: (_) {
          if (mounted) setState(() => _dragging = false);
        },
        onDragDone: (details) {
          if (mounted) setState(() => _dragging = false);
          final paths = details.files.map((f) => f.path).where((p) => p.isNotEmpty).toList();
          if (paths.isNotEmpty) {
            ctrl.enqueuePendingFiles(paths, source: 'drop');
          }
        },
        child: Stack(
          children: [
            scaffold,
            if (_dragging)
              Positioned.fill(
                child: IgnorePointer(
                  child: Container(
                    color: Theme.of(context).colorScheme.surface.withValues(alpha: 0.86),
                    padding: const EdgeInsets.all(24),
                    child: Container(
                      decoration: BoxDecoration(
                        borderRadius: BorderRadius.circular(14),
                        border: Border.all(
                          color: Theme.of(context).colorScheme.primary,
                          width: 2,
                        ),
                      ),
                      child: Center(
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Icon(
                              Icons.file_upload_outlined,
                              size: 40,
                              color: Theme.of(context).colorScheme.primary,
                            ),
                            const SizedBox(height: 12),
                            Text(
                              s.t('drop.overlay_title'),
                              style: Theme.of(context).textTheme.titleMedium?.copyWith(
                                    fontWeight: FontWeight.w600,
                                  ),
                            ),
                            const SizedBox(height: 6),
                            Text(
                              ctrl.pairedSession != null
                                  ? '松开后可一键发送给 ${ctrl.pairedSession!.peerName}'
                                  : s.t('drop.overlay_sub'),
                              style: Theme.of(context).textTheme.bodySmall?.copyWith(
                                    color: context.palette.onSurfaceVariant,
                                  ),
                            ),
                          ],
                        ),
                      ),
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

  Widget _buildDesktopSidebar(BuildContext context, AppController ctrl, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Container(
      width: 196,
      color: pal.surfaceLowest,
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
            child: Row(
              children: [
                Container(
                  width: 28,
                  height: 28,
                  decoration: BoxDecoration(
                    color: SynAckColors.brandBlue,
                    borderRadius: BorderRadius.circular(7),
                  ),
                  child: const Icon(Icons.swap_horiz_rounded, color: Colors.white, size: 18),
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Text(
                    s.t('app.title'),
                    style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 20),
          _navItem(context, 0, Icons.devices_outlined, s.t('tab.devices')),
          const SizedBox(height: 4),
          _navItem(
            context,
            1,
            Icons.hub_outlined,
            s.t('tab.groups'),
            badgeCount: ctrl.allPendingGroupJoins.length,
          ),
          const SizedBox(height: 4),
          _navItem(context, 2, Icons.swap_horiz_rounded, s.t('tab.files')),
          const SizedBox(height: 4),
          _navItem(context, 3, Icons.settings_outlined, s.t('tab.settings')),
          const Spacer(),
          Container(
            padding: const EdgeInsets.all(10),
            decoration: BoxDecoration(
              color: pal.surfaceLow,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: Row(
              children: [
                Container(
                  width: 7,
                  height: 7,
                  decoration: BoxDecoration(
                    color: (ctrl.pairedSession != null || ctrl.info?.state == 'idle')
                        ? pal.success
                        : theme.colorScheme.primary,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    ctrl.pairedSession != null
                        ? '已连接 · ${ctrl.pairedSession!.peerName}'
                        : (ctrl.statusMessage.isEmpty ? s.t('status.idle') : ctrl.statusMessage),
                    style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _navItem(BuildContext context, int index, IconData icon, String label, {int badgeCount = 0}) {
    final active = _tabIndex == index;
    final theme = Theme.of(context);
    final pal = context.palette;

    return InkWell(
      borderRadius: BorderRadius.circular(8),
      onTap: () {
        setState(() => _tabIndex = index);
        if (index == 0 || index == 1 || index == 2) widget.ctrl.refreshAll();
      },
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 10),
        decoration: BoxDecoration(
          color: active ? theme.colorScheme.primaryContainer.withValues(alpha: 0.65) : Colors.transparent,
          borderRadius: BorderRadius.circular(8),
        ),
        child: Row(
          children: [
            Icon(
              icon,
              size: 18,
              color: active ? theme.colorScheme.primary : pal.onSurfaceVariant,
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                label,
                style: theme.textTheme.bodyMedium?.copyWith(
                  fontWeight: active ? FontWeight.w600 : FontWeight.w400,
                  color: active ? theme.colorScheme.primary : theme.colorScheme.onSurface,
                ),
              ),
            ),
            if (badgeCount > 0)
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                decoration: BoxDecoration(
                  color: pal.warningContainer,
                  borderRadius: BorderRadius.circular(999),
                ),
                child: Text(
                  '$badgeCount',
                  style: theme.textTheme.labelSmall?.copyWith(
                    color: pal.warning,
                    fontWeight: FontWeight.w700,
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }

  Widget _buildWeakJoinGlobalBanner(BuildContext context, AppController ctrl, S s, PendingJoinModel pj) {
    final theme = Theme.of(context);
    final pal = context.palette;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 7),
      decoration: BoxDecoration(
        color: pal.warningContainer.withValues(alpha: 0.72),
        border: Border(bottom: BorderSide(color: pal.warning.withValues(alpha: 0.35))),
      ),
      child: Row(
        children: [
          Icon(Icons.person_add_outlined, size: 16, color: pal.warning),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              '「${pj.applicantName}」申请加入群组「${pj.groupName}」（任意一人核对同意即可）',
              style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
          const SizedBox(width: 8),
          TextButton(
            onPressed: () => showReviewGroupJoinDialog(context, ctrl, s, pj),
            style: TextButton.styleFrom(
              visualDensity: VisualDensity.compact,
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
            ),
            child: Text(s.t('groups.review_join')),
          ),
        ],
      ),
    );
  }

  Widget _buildDesktopTopBar(BuildContext context, AppController ctrl, S s) {
    final info = ctrl.info;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Container(
      height: 50,
      color: pal.surfaceLowest,
      padding: const EdgeInsets.symmetric(horizontal: 20),
      child: Row(
        children: [
          Text(
            info?.deviceName ?? 'SynAck',
            style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
          ),
          const SizedBox(width: 12),
          Text(
            '指纹 ${info?.fingerprint ?? ""}',
            style: SynAckTheme.mono(context, fontSize: 12, color: pal.onSurfaceVariant),
          ),
          const Spacer(),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
            decoration: BoxDecoration(
              color: (info?.ipv6Ready == true) ? pal.successContainer : pal.surfaceLow,
              borderRadius: BorderRadius.circular(999),
              border: Border.all(
                color: (info?.ipv6Ready == true)
                    ? pal.success.withValues(alpha: 0.3)
                    : pal.outlineVariant,
              ),
            ),
            child: Text(
              (info?.ipv6Ready == true) ? s.t('status.ipv6_ready') : s.t('status.ipv6_none'),
              style: theme.textTheme.labelSmall?.copyWith(
                color: (info?.ipv6Ready == true) ? pal.success : pal.onSurfaceVariant,
                fontWeight: FontWeight.w600,
              ),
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

    return AppBar(
      backgroundColor: pal.surfaceLowest,
      surfaceTintColor: Colors.transparent,
      elevation: 0,
      scrolledUnderElevation: 0,
      bottom: PreferredSize(
        preferredSize: const Size.fromHeight(1),
        child: Divider(height: 1, thickness: 1, color: pal.outlineVariant),
      ),
      title: Row(
        children: [
          Container(
            width: 24,
            height: 24,
            decoration: BoxDecoration(
              color: SynAckColors.brandBlue,
              borderRadius: BorderRadius.circular(6),
            ),
            child: const Icon(Icons.swap_horiz_rounded, color: Colors.white, size: 15),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              info?.deviceName ?? s.t('app.title'),
              style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w600),
              overflow: TextOverflow.ellipsis,
            ),
          ),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
            decoration: BoxDecoration(
              color: (ctrl.pairedSession != null || info?.ipv6Ready == true)
                  ? pal.successContainer
                  : pal.surfaceLow,
              borderRadius: BorderRadius.circular(999),
            ),
            child: Text(
              ctrl.pairedSession != null
                  ? '已连接'
                  : ((info?.ipv6Ready == true) ? 'IPv6 就绪' : '局域网'),
              style: theme.textTheme.labelSmall?.copyWith(
                color: (ctrl.pairedSession != null || info?.ipv6Ready == true)
                    ? pal.success
                    : pal.onSurfaceVariant,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildLiveActivityBanner(BuildContext context, AppController ctrl, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final active = ctrl.activeProgress;
    final text = active != null && active.state != 'completed'
        ? '${active.fileName} · ${active.percent.toStringAsFixed(1)}% · ${active.speedMbps.toStringAsFixed(1)} MB/s'
        : (ctrl.statusMessage.isNotEmpty ? ctrl.statusMessage : '正在处理连接...');

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
      decoration: BoxDecoration(
        color: pal.surfaceLow,
        border: Border(bottom: BorderSide(color: pal.outlineVariant)),
      ),
      child: Row(
        children: [
          SizedBox(
            width: 14,
            height: 14,
            child: CircularProgressIndicator(
              strokeWidth: 2,
              color: theme.colorScheme.primary,
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              text,
              style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w500),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ),
          if (ctrl.connectingSession || ctrl.sending || (active != null && active.state != 'completed')) ...[
            const SizedBox(width: 8),
            TextButton(
              onPressed: ctrl.cancelTransfer,
              style: TextButton.styleFrom(
                foregroundColor: theme.colorScheme.error,
                visualDensity: VisualDensity.compact,
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
              ),
              child: Text(s.t('files.cancel')),
            ),
          ],
        ],
      ),
    );
  }
}
