import 'dart:math' as math;

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_motion.dart';
import '../theme/synack_theme.dart';
import '../widgets/synack_components.dart';

class GroupsPage extends StatefulWidget {
  const GroupsPage({super.key, required this.ctrl, required this.s});

  final AppController ctrl;
  final S s;

  @override
  State<GroupsPage> createState() => _GroupsPageState();
}

class _GroupsPageState extends State<GroupsPage> {
  final Set<String> _selectedTargets = <String>{};
  String? _lastGroupId;
  bool _showTopology = true;

  void _syncSelectedTargets(GroupSnapshotModel? group) {
    if (group == null) {
      _selectedTargets.clear();
      _lastGroupId = null;
      return;
    }
    if (_lastGroupId != group.id) {
      _selectedTargets.clear();
      _lastGroupId = group.id;
    }
    final onlineIds = group.members
        .where((m) => !m.isSelf && m.online)
        .map((m) => m.deviceId)
        .toSet();
    _selectedTargets.removeWhere((id) => !onlineIds.contains(id));
  }

  Future<void> _showCreateGroupDialog() async {
    final nameCtrl = TextEditingController();
    String mode = 'persistent';
    final s = widget.s;
    final created = await showSynAckDialog<bool>(
      context: context,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setModalState) => AlertDialog(
          title: Text(s.t('groups.create')),
          content: SizedBox(
            width: 420,
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                TextField(
                  controller: nameCtrl,
                  autofocus: true,
                  decoration: const InputDecoration(
                    labelText: '群组名称',
                    hintText: '例如：办公室设备圈 / 临时传输组',
                  ),
                ),
                const SizedBox(height: 16),
                SizedBox(
                  width: double.infinity,
                  child: SegmentedButton<String>(
                    segments: [
                      ButtonSegment(
                        value: 'persistent',
                        icon: const Icon(Icons.bookmark_outline_rounded, size: 16),
                        label: Text(s.t('groups.mode_persistent')),
                      ),
                      ButtonSegment(
                        value: 'ephemeral',
                        icon: const Icon(Icons.bolt_rounded, size: 16),
                        label: Text(s.t('groups.mode_ephemeral')),
                      ),
                    ],
                    selected: {mode},
                    onSelectionChanged: (val) => setModalState(() => mode = val.first),
                  ),
                ),
                const SizedBox(height: 10),
                Text(
                  mode == 'persistent'
                      ? s.t('groups.mode_persistent_desc')
                      : s.t('groups.mode_ephemeral_desc'),
                  style: Theme.of(ctx).textTheme.bodySmall?.copyWith(
                        color: ctx.palette.onSurfaceVariant,
                      ),
                ),
              ],
            ),
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(ctx, false),
              child: const Text('取消'),
            ),
            FilledButton(
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('创建并上线'),
            ),
          ],
        ),
      ),
    );
    if (created == true) {
      final name = nameCtrl.text.trim().isEmpty ? 'SynAck 群组' : nameCtrl.text.trim();
      widget.ctrl.createGroup(name, mode);
    }
    nameCtrl.dispose();
  }

  Future<void> _showJoinGroupDialog() async {
    final codeCtrl = TextEditingController();
    final submitted = await showSynAckDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(widget.s.t('groups.join')),
        content: SizedBox(
          width: 440,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              TextField(
                controller: codeCtrl,
                maxLines: 3,
                style: SynAckTheme.mono(ctx, fontSize: 12.5),
                decoration: const InputDecoration(
                  hintText: '粘贴以 SYNG1- 开头的群组邀请码',
                ),
              ),
              const SizedBox(height: 10),
              Text(
                '提交后会显示 12 位安全核对码，群内任意一位在线成员在弱提醒中核对并点击「同意入群」即可加入。',
                style: Theme.of(ctx).textTheme.bodySmall?.copyWith(
                      color: ctx.palette.onSurfaceVariant,
                    ),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(ctx, false),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('申请加入'),
          ),
        ],
      ),
    );
    if (submitted == true && codeCtrl.text.trim().isNotEmpty) {
      widget.ctrl.joinGroupWithInvite(codeCtrl.text.trim());
    }
    codeCtrl.dispose();
  }

  Future<void> _showInviteDialog(GroupSnapshotModel group) async {
    final code = widget.ctrl.buildGroupInvite(group.id);
    if (code == null || !mounted) return;
    await showSynAckDialog<void>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('邀请新设备加入「${group.name}」'),
        content: SizedBox(
          width: 420,
          child: SingleChildScrollView(
            child: Column(
              mainAxisSize: MainAxisSize.min,
              children: [
                Container(
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: Colors.white,
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: ctx.palette.outlineVariant),
                  ),
                  child: QrImageView(
                    data: code,
                    version: QrVersions.auto,
                    size: 180,
                    backgroundColor: Colors.white,
                    semanticsLabel: '群组「${group.name}」邀请二维码',
                  ),
                ),
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: ctx.palette.surfaceLow,
                    borderRadius: BorderRadius.circular(6),
                    border: Border.all(color: ctx.palette.outlineVariant),
                  ),
                  child: SelectableText(
                    code,
                    style: SynAckTheme.mono(ctx, fontSize: 11.5),
                    maxLines: 5,
                  ),
                ),
                const SizedBox(height: 8),
                Text(
                  '邀请码 10 分钟内有效，不含群密钥；对方申请时群内任意一位成员核对 12 位码点同意即可入群。',
                  style: Theme.of(ctx).textTheme.bodySmall?.copyWith(
                        color: ctx.palette.onSurfaceVariant,
                      ),
                ),
              ],
            ),
          ),
        ),
        actions: [
          TextButton(
            onPressed: () async {
              await Clipboard.setData(ClipboardData(text: code));
              if (ctx.mounted) {
                ScaffoldMessenger.of(ctx).showSnackBar(
                  const SnackBar(content: Text('群组邀请码已复制到剪贴板')),
                );
              }
            },
            child: const Text('复制邀请码'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(ctx),
            child: const Text('关闭'),
          ),
        ],
      ),
    );
  }

  Future<void> _pickAndSend(GroupSnapshotModel group, {required bool folder, required bool broadcastAll}) async {
    final targetIds = broadcastAll ? <String>[] : _selectedTargets.toList();
    if (!broadcastAll && targetIds.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('请先在成员列表中勾选至少一台在线接收设备')),
      );
      return;
    }

    List<String> paths = [];
    if (folder) {
      final dir = await FilePicker.platform.getDirectoryPath();
      if (dir != null && dir.isNotEmpty) {
        paths = [dir];
      }
    } else {
      final picked = await FilePicker.platform.pickFiles(allowMultiple: true);
      if (picked != null) {
        paths = picked.paths.whereType<String>().where((p) => p.isNotEmpty).toList();
      }
    }
    if (paths.isEmpty) return;

    widget.ctrl.sendGroupPaths(
      group.id,
      paths,
      targetIds: targetIds,
      broadcastAll: broadcastAll,
    );
  }

  @override
  Widget build(BuildContext context) {
    final ctrl = widget.ctrl;
    final s = widget.s;
    final isWide = MediaQuery.sizeOf(context).width >= 860;
    final pal = context.palette;
    final selected = ctrl.selectedGroup;
    _syncSelectedTargets(selected);

    if (ctrl.groups.isEmpty) {
      return SingleChildScrollView(
        padding: EdgeInsets.all(isWide ? 28 : 16),
        child: Align(
          alignment: Alignment.topCenter,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 760),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _buildPageHeader(context, s),
                SynAckAnimatedExpand(
                  visible: ctrl.joiningGroup,
                  child: ctrl.joiningGroup
                      ? Padding(
                          padding: const EdgeInsets.only(top: 16),
                          child: _buildJoiningWaitSheet(context, ctrl),
                        )
                      : const SizedBox.shrink(),
                ),
                const SizedBox(height: 20),
                _buildEmptySheet(context, s),
              ],
            ),
          ),
        ),
      );
    }

    if (isWide) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Left Architectural Group Rail
          SizedBox(
            width: 288,
            child: Container(
              color: pal.surfaceLowest.withValues(alpha: 0.72),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(18, 18, 18, 12),
                    child: Row(
                      children: [
                        Expanded(
                          child: Text(
                            s.t('groups.title'),
                            style: Theme.of(context).textTheme.titleSmall,
                          ),
                        ),
                        IconButton(
                          tooltip: s.t('groups.join'),
                          onPressed: _showJoinGroupDialog,
                          icon: const Icon(Icons.qr_code_scanner_rounded, size: 18),
                          visualDensity: VisualDensity.compact,
                        ),
                        IconButton(
                          tooltip: s.t('groups.create'),
                          onPressed: _showCreateGroupDialog,
                          icon: const Icon(Icons.add_rounded, size: 20),
                          visualDensity: VisualDensity.compact,
                        ),
                      ],
                    ),
                  ),
                  Divider(height: 1, color: pal.outlineVariant),
                  Expanded(
                    child: ListView.separated(
                      padding: const EdgeInsets.symmetric(vertical: 8),
                      itemCount: ctrl.groups.length,
                      separatorBuilder: (_, __) => Divider(
                        height: 1,
                        indent: 18,
                        endIndent: 18,
                        color: pal.outlineVariant.withValues(alpha: 0.65),
                      ),
                      itemBuilder: (ctx, idx) => _buildGroupRailItem(ctx, ctrl, s, ctrl.groups[idx]),
                    ),
                  ),
                ],
              ),
            ),
          ),
          VerticalDivider(width: 1, thickness: 1, color: pal.outlineVariant),
          // Right Main Group Detail Workspace
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(28, 22, 28, 28),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  SynAckAnimatedExpand(
                    visible: ctrl.joiningGroup,
                    child: ctrl.joiningGroup
                        ? Padding(
                            padding: const EdgeInsets.only(bottom: 16),
                            child: _buildJoiningWaitSheet(context, ctrl),
                          )
                        : const SizedBox.shrink(),
                  ),
                  if (selected != null) _buildGroupDetail(context, ctrl, s, selected),
                ],
              ),
            ),
          ),
        ],
      );
    }

    // Mobile Layout (< 860px): Header + Horizontal Group Selector + Full Detail
    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(16, 16, 16, 24),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildPageHeader(context, s),
          SynAckAnimatedExpand(
            visible: ctrl.joiningGroup,
            child: ctrl.joiningGroup
                ? Padding(
                    padding: const EdgeInsets.only(top: 14),
                    child: _buildJoiningWaitSheet(context, ctrl),
                  )
                : const SizedBox.shrink(),
          ),
          const SizedBox(height: 14),
          SizedBox(
            height: 48,
            child: ListView.separated(
              scrollDirection: Axis.horizontal,
              itemCount: ctrl.groups.length,
              separatorBuilder: (_, __) => const SizedBox(width: 8),
              itemBuilder: (ctx, i) {
                final g = ctrl.groups[i];
                final isSel = g.id == selected?.id;
                final theme = Theme.of(ctx);
                return InkWell(
                  borderRadius: BorderRadius.circular(6),
                  onTap: () {
                    HapticFeedback.selectionClick();
                    ctrl.selectGroup(g.id);
                  },
                  child: AnimatedContainer(
                    duration: SynAckMotion.duration(ctx, SynAckMotion.micro),
                    padding: const EdgeInsets.symmetric(horizontal: 12),
                    decoration: BoxDecoration(
                      color: isSel ? theme.colorScheme.primary : pal.surfaceLowest,
                      borderRadius: BorderRadius.circular(6),
                      border: Border.all(
                        color: isSel ? theme.colorScheme.primary : pal.outlineVariant,
                      ),
                    ),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Container(
                          width: 6.5,
                          height: 6.5,
                          decoration: BoxDecoration(
                            color: g.active
                                ? (isSel ? pal.successContainer : pal.success)
                                : pal.onSurfaceVariant.withValues(alpha: 0.45),
                            shape: BoxShape.circle,
                          ),
                        ),
                        const SizedBox(width: 7),
                        Text(
                          g.name,
                          style: theme.textTheme.bodySmall?.copyWith(
                            fontWeight: FontWeight.w600,
                            color: isSel ? theme.colorScheme.onPrimary : theme.colorScheme.onSurface,
                          ),
                        ),
                        if (g.pendingJoins.isNotEmpty) ...[
                          const SizedBox(width: 6),
                          Container(
                            width: 6,
                            height: 6,
                            decoration: BoxDecoration(
                              color: theme.colorScheme.error,
                              shape: BoxShape.circle,
                            ),
                          ),
                        ],
                      ],
                    ),
                  ),
                );
              },
            ),
          ),
          const SizedBox(height: 16),
          if (selected != null) _buildGroupDetail(context, ctrl, s, selected),
        ],
      ),
    );
  }

  Widget _buildPageHeader(BuildContext context, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Wrap(
      alignment: WrapAlignment.spaceBetween,
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: 12,
      runSpacing: 10,
      children: [
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              s.t('groups.title'),
              style: theme.textTheme.titleMedium,
            ),
            const SizedBox(height: 2),
            Text(
              '去中心化“枢纽 + 环形”稀疏组网 · 断链自动反向绕环 · 中继端到端加密零明文',
              style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
            ),
          ],
        ),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            OutlinedButton.icon(
              onPressed: _showJoinGroupDialog,
              icon: const Icon(Icons.qr_code_scanner_rounded, size: 17),
              label: Text(s.t('groups.join')),
            ),
            FilledButton.icon(
              onPressed: _showCreateGroupDialog,
              icon: const Icon(Icons.add_rounded, size: 18),
              label: Text(s.t('groups.create')),
            ),
          ],
        ),
      ],
    );
  }

  Widget _buildJoiningWaitSheet(BuildContext context, AppController ctrl) {
    final info = ctrl.joiningWaitInfo;
    final theme = Theme.of(context);
    final pal = context.palette;

    return SynAckSheet(
      borderColor: pal.warning.withValues(alpha: 0.45),
      padding: const EdgeInsets.all(16),
      child: Row(
        children: [
          SynAckPulseDot(color: pal.warning, size: 8, pulsing: true),
          const SizedBox(width: 14),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  info == null
                      ? '正在连接群组入口并提交入群申请...'
                      : '正在等待「${info.groupName}」中任意一位在线成员同意入群',
                  style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                ),
                if (info != null && info.verificationCode.isNotEmpty) ...[
                  const SizedBox(height: 8),
                  Wrap(
                    crossAxisAlignment: WrapCrossAlignment.center,
                    spacing: 8,
                    runSpacing: 6,
                    children: [
                      Text(
                        '12 位核对码',
                        style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                      ),
                      Container(
                        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                        decoration: BoxDecoration(
                          color: pal.surfaceLow,
                          borderRadius: BorderRadius.circular(4),
                          border: Border.all(color: pal.outlineVariant),
                        ),
                        child: SelectableText(
                          info.verificationCode,
                          style: SynAckTheme.mono(
                            context,
                            fontSize: 15,
                            fontWeight: FontWeight.w700,
                            letterSpacing: 1.4,
                          ),
                        ),
                      ),
                    ],
                  ),
                ],
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildEmptySheet(BuildContext context, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return SynAckSheet(
      padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 40),
      child: Column(
        children: [
          Container(
            width: 48,
            height: 48,
            decoration: BoxDecoration(
              color: pal.surfaceLow,
              borderRadius: BorderRadius.circular(8),
              border: Border.all(color: pal.outlineVariant),
            ),
            child: Icon(Icons.hub_outlined, size: 24, color: pal.onSurfaceVariant),
          ),
          const SizedBox(height: 16),
          Text(
            s.t('groups.empty'),
            textAlign: TextAlign.center,
            style: theme.textTheme.bodyMedium?.copyWith(color: pal.onSurfaceVariant),
          ),
          const SizedBox(height: 20),
          Wrap(
            spacing: 10,
            runSpacing: 10,
            alignment: WrapAlignment.center,
            children: [
              FilledButton.icon(
                onPressed: _showCreateGroupDialog,
                icon: const Icon(Icons.add_rounded, size: 18),
                label: Text(s.t('groups.create')),
              ),
              OutlinedButton.icon(
                onPressed: _showJoinGroupDialog,
                icon: const Icon(Icons.qr_code_scanner_rounded, size: 17),
                label: Text(s.t('groups.join')),
              ),
            ],
          ),
        ],
      ),
    );
  }

  Widget _buildGroupRailItem(BuildContext context, AppController ctrl, S s, GroupSnapshotModel g) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final selected = g.id == ctrl.selectedGroup?.id;

    return InkWell(
      onTap: () => ctrl.selectGroup(g.id),
      child: AnimatedContainer(
        duration: SynAckMotion.duration(context, SynAckMotion.micro),
        padding: const EdgeInsets.symmetric(horizontal: 18, vertical: 13),
        decoration: BoxDecoration(
          color: selected ? pal.surfaceLow : Colors.transparent,
          border: Border(
            left: BorderSide(
              color: selected ? theme.colorScheme.primary : Colors.transparent,
              width: 2.5,
            ),
          ),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Container(
                  width: 7,
                  height: 7,
                  decoration: BoxDecoration(
                    color: g.active ? pal.success : pal.onSurfaceVariant.withValues(alpha: 0.4),
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    g.name,
                    style: theme.textTheme.bodyMedium?.copyWith(
                      fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
                    ),
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                if (g.pendingJoins.isNotEmpty)
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
                    decoration: BoxDecoration(
                      color: pal.warningContainer,
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: Text(
                      '+${g.pendingJoins.length}',
                      style: SynAckTheme.mono(context, fontSize: 10.5, fontWeight: FontWeight.w700, color: pal.warning),
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 5),
            Text(
              '${g.isPersistent ? s.t("groups.mode_persistent") : s.t("groups.mode_ephemeral")} · '
              '${g.active ? "在线 ${g.onlineCount}/${g.totalMembers} · ${_topologyLabel(g.topologyMode)}" : "离线 (${g.totalMembers}人)"}',
              style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildGroupDetail(BuildContext context, AppController ctrl, S s, GroupSnapshotModel group) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final onlineOthers = group.members.where((m) => !m.isSelf && m.online).toList();
    final offlineOthers = group.members.where((m) => !m.isSelf && !m.online).toList();
    final selfMember = group.members.where((m) => m.isSelf).toList();

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Top Overview Header (Clean Architectural Bar, no heavy card nesting)
        Wrap(
          alignment: WrapAlignment.spaceBetween,
          crossAxisAlignment: WrapCrossAlignment.center,
          spacing: 12,
          runSpacing: 12,
          children: [
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Wrap(
                  spacing: 8,
                  runSpacing: 6,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    Text(
                      group.name,
                      style: theme.textTheme.headlineSmall,
                    ),
                    SynAckStatusPill(
                      label: group.isPersistent
                          ? s.t('groups.mode_persistent')
                          : s.t('groups.mode_ephemeral'),
                    ),
                    SynAckStatusPill(
                      label: group.active ? _topologyLabel(group.topologyMode) : '离线待机',
                      dotColor: group.active ? pal.success : pal.onSurfaceVariant,
                      backgroundColor: group.active ? pal.successContainer : pal.surfaceLow,
                      foregroundColor: group.active ? pal.success : pal.onSurfaceVariant,
                      pulsing: ctrl.groupSending,
                    ),
                  ],
                ),
                const SizedBox(height: 5),
                Text(
                  group.active
                      ? '在线 ${group.onlineCount}/${group.totalMembers} 台 · 本机活跃直连边 ${group.directLinkCount} 条'
                      : '当前未上线（零后台外联），点击「上线归队」自动重连在线群友',
                  style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.onSurfaceVariant),
                ),
              ],
            ),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                if (group.active) ...[
                  FilledButton.icon(
                    onPressed: () => _showInviteDialog(group),
                    icon: const Icon(Icons.person_add_alt_1_outlined, size: 16),
                    label: Text(s.t('groups.invite')),
                  ),
                  OutlinedButton.icon(
                    onPressed: () => ctrl.stopGroup(group.id),
                    icon: const Icon(Icons.power_settings_new_rounded, size: 16),
                    label: Text(group.isPersistent ? s.t('groups.stop') : '解散房间'),
                  ),
                ] else
                  FilledButton.icon(
                    onPressed: () => ctrl.startGroup(group.id),
                    icon: const Icon(Icons.play_arrow_rounded, size: 17),
                    label: Text(s.t('groups.start')),
                  ),
                TextButton.icon(
                  onPressed: () => _confirmLeaveGroup(group),
                  style: TextButton.styleFrom(foregroundColor: theme.colorScheme.error),
                  icon: const Icon(Icons.logout_rounded, size: 15),
                  label: Text(s.t('groups.leave')),
                ),
              ],
            ),
          ],
        ),

        // Weak-notification join requests inside this group
        for (final pj in group.pendingJoins) ...[
          const SizedBox(height: 14),
          _buildWeakJoinCard(context, ctrl, s, pj),
        ],

        // Pending dropped/shared files bar
        SynAckAnimatedExpand(
          visible: group.active && ctrl.pendingFiles.isNotEmpty,
          child: (group.active && ctrl.pendingFiles.isNotEmpty)
              ? Padding(
                  padding: const EdgeInsets.only(top: 14),
                  child: SynAckSheet(
                    borderColor: theme.colorScheme.primary.withValues(alpha: 0.55),
                    padding: const EdgeInsets.all(14),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: [
                            Icon(Icons.inventory_2_outlined, size: 17, color: theme.colorScheme.primary),
                            const SizedBox(width: 8),
                            Expanded(
                              child: Text(
                                '待发送队列已有 ${ctrl.pendingFiles.length} 个文件/文件夹，可直接发给下方勾选的群成员',
                                style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
                              ),
                            ),
                            TextButton(
                              onPressed: ctrl.clearPendingFiles,
                              child: Text(s.t('pending.clear')),
                            ),
                          ],
                        ),
                        const SizedBox(height: 8),
                        Wrap(
                          spacing: 8,
                          runSpacing: 8,
                          children: [
                            FilledButton.icon(
                              onPressed: (_selectedTargets.isEmpty || ctrl.groupSending)
                                  ? null
                                  : () => ctrl.sendPendingToGroup(
                                        group.id,
                                        targetIds: _selectedTargets.toList(),
                                      ),
                              icon: const Icon(Icons.send_rounded, size: 15),
                              label: Text('立即发给已选 (${_selectedTargets.length} 台)'),
                            ),
                            OutlinedButton.icon(
                              onPressed: (onlineOthers.isEmpty || ctrl.groupSending)
                                  ? null
                                  : () => ctrl.sendPendingToGroup(group.id, broadcastAll: true),
                              icon: const Icon(Icons.campaign_outlined, size: 15),
                              label: const Text('全群广播这批文件'),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ),
                )
              : const SizedBox.shrink(),
        ),

        // Signature Live Architectural Hub-and-Ring Topology Canvas
        if (group.active) ...[
          const SizedBox(height: 20),
          SynAckSectionHeader(
            code: 'MESH',
            title: s.t('groups.topology'),
            trailing: TextButton.icon(
              onPressed: () => setState(() => _showTopology = !_showTopology),
              icon: Icon(
                _showTopology ? Icons.expand_less_rounded : Icons.expand_more_rounded,
                size: 17,
              ),
              label: Text(_showTopology ? '收起' : '展开'),
            ),
          ),
          const SizedBox(height: 8),
          SynAckAnimatedExpand(
            visible: _showTopology,
            child: SynAckSheet(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Container(
                    height: 236,
                    width: double.infinity,
                    decoration: BoxDecoration(
                      color: pal.surfaceLow,
                      borderRadius: BorderRadius.circular(6),
                      border: Border.all(color: pal.outlineVariant),
                    ),
                    child: ClipRRect(
                      borderRadius: BorderRadius.circular(5),
                      child: Semantics(
                        readOnly: true,
                        label:
                            '群组实时拓扑图：${_topologyLabel(group.topologyMode)}，在线 ${group.onlineCount}/${group.totalMembers} 台，活跃直连边 ${group.directLinkCount} 条',
                        child: _AnimatedTopologyCanvas(
                          group: group,
                          isTransferring: ctrl.groupSending,
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(height: 10),
                  Wrap(
                    spacing: 14,
                    runSpacing: 6,
                    children: [
                      _legendItem(context, pal.success, '枢纽 Hub / 1 跳直连'),
                      _legendItem(context, pal.accent, '枢纽捷径边'),
                      _legendItem(context, pal.onSurfaceVariant, '环形自愈骨架（断链自动反向绕环 · 盲中继零明文）'),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ],

        // Members Checklist & Selective Sending (Primary) + Broadcast (Secondary)
        const SizedBox(height: 22),
        SynAckSectionHeader(
          code: 'PEERS',
          title: s.t('groups.members'),
          trailing: onlineOthers.isNotEmpty
              ? TextButton(
                  onPressed: () {
                    setState(() {
                      if (_selectedTargets.length == onlineOthers.length) {
                        _selectedTargets.clear();
                      } else {
                        _selectedTargets
                          ..clear()
                          ..addAll(onlineOthers.map((m) => m.deviceId));
                      }
                    });
                  },
                  child: Text(
                    _selectedTargets.length == onlineOthers.length ? '取消全选' : '全选在线',
                  ),
                )
              : null,
        ),
        const SizedBox(height: 8),
        SynAckSheet(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (onlineOthers.isEmpty)
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 14),
                  child: Text(
                    group.active
                        ? '当前暂无其他在线成员。点击上方「邀请新设备」把邀请码发给群友，或等待已加入的持久成员上线自动归队。'
                        : '点击上方「上线归队」后即可连接群成员并互传文件。',
                    style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                  ),
                )
              else
                for (var i = 0; i < onlineOthers.length; i++) ...[
                  if (i > 0) Divider(height: 1, color: pal.outlineVariant),
                  _buildMemberRow(context, onlineOthers[i], selectable: group.active),
                ],
              if (selfMember.isNotEmpty) ...[
                if (onlineOthers.isNotEmpty) Divider(height: 1, color: pal.outlineVariant),
                for (final m in selfMember) _buildMemberRow(context, m, selectable: false),
              ],
              if (offlineOthers.isNotEmpty) ...[
                Divider(height: 18, color: pal.outlineVariant),
                Text(
                  '离线成员（重新上线后自动归队）',
                  style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
                ),
                const SizedBox(height: 4),
                for (var i = 0; i < offlineOthers.length; i++) ...[
                  if (i > 0) Divider(height: 1, color: pal.outlineVariant),
                  _buildMemberRow(context, offlineOthers[i], selectable: false),
                ],
              ],
              if (group.active) ...[
                Divider(height: 22, color: pal.outlineVariant),
                Wrap(
                  spacing: 10,
                  runSpacing: 10,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    FilledButton.icon(
                      onPressed: (onlineOthers.isEmpty || _selectedTargets.isEmpty || ctrl.groupSending)
                          ? null
                          : () => _pickAndSend(group, folder: false, broadcastAll: false),
                      icon: const Icon(Icons.insert_drive_file_outlined, size: 17),
                      label: Text('${s.t('groups.send_selected_file')} (${_selectedTargets.length})'),
                    ),
                    OutlinedButton.icon(
                      onPressed: (onlineOthers.isEmpty || _selectedTargets.isEmpty || ctrl.groupSending)
                          ? null
                          : () => _pickAndSend(group, folder: true, broadcastAll: false),
                      icon: const Icon(Icons.folder_outlined, size: 17),
                      label: Text('${s.t('groups.send_selected_folder')} (${_selectedTargets.length})'),
                    ),
                    TextButton.icon(
                      onPressed: (onlineOthers.isEmpty || ctrl.groupSending)
                          ? null
                          : () => _pickAndSend(group, folder: false, broadcastAll: true),
                      icon: const Icon(Icons.campaign_outlined, size: 17),
                      label: Text(s.t('groups.broadcast')),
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

  Widget _legendItem(BuildContext context, Color color, String text) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          width: 8,
          height: 2,
          color: color,
        ),
        const SizedBox(width: 6),
        Text(
          text,
          style: Theme.of(context).textTheme.labelSmall?.copyWith(
                color: context.palette.onSurfaceVariant,
              ),
        ),
      ],
    );
  }

  Widget _buildWeakJoinCard(BuildContext context, AppController ctrl, S s, PendingJoinModel pj) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: pal.warningContainer,
        borderRadius: BorderRadius.circular(6),
        border: Border.all(color: pal.warning.withValues(alpha: 0.4)),
      ),
      child: Row(
        children: [
          SynAckPulseDot(color: pal.warning, size: 7, pulsing: true),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              '「${pj.applicantName}」(${pj.applicantFingerprint}) 申请加入，任意一位成员核对后即可通过',
              style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
            ),
          ),
          const SizedBox(width: 8),
          OutlinedButton(
            onPressed: () => showReviewGroupJoinDialog(context, ctrl, s, pj),
            style: OutlinedButton.styleFrom(
              visualDensity: VisualDensity.compact,
              minimumSize: const Size(0, 34),
            ),
            child: Text(s.t('groups.review_join')),
          ),
        ],
      ),
    );
  }

  Widget _buildMemberRow(BuildContext context, GroupMemberModel m, {required bool selectable}) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final checked = _selectedTargets.contains(m.deviceId);

    return InkWell(
      borderRadius: BorderRadius.circular(4),
      onTap: selectable
          ? () {
              HapticFeedback.selectionClick();
              setState(() {
                if (checked) {
                  _selectedTargets.remove(m.deviceId);
                } else {
                  _selectedTargets.add(m.deviceId);
                }
              });
            }
          : null,
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 10, horizontal: 2),
        child: Row(
          children: [
            if (selectable)
              Checkbox(
                value: checked,
                visualDensity: VisualDensity.compact,
                onChanged: (v) {
                  HapticFeedback.selectionClick();
                  setState(() {
                    if (v == true) {
                      _selectedTargets.add(m.deviceId);
                    } else {
                      _selectedTargets.remove(m.deviceId);
                    }
                  });
                },
              )
            else
              SizedBox(
                width: 36,
                child: Icon(
                  m.isSelf
                      ? Icons.laptop_mac_rounded
                      : (m.online ? Icons.devices_rounded : Icons.cloud_off_rounded),
                  size: 17,
                  color: m.online ? theme.colorScheme.onSurface : pal.onSurfaceVariant,
                ),
              ),
            const SizedBox(width: 6),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Wrap(
                    spacing: 8,
                    runSpacing: 4,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      Text(
                        m.isSelf ? '${m.name}（本机）' : m.name,
                        style: theme.textTheme.bodyMedium?.copyWith(
                          fontWeight: FontWeight.w600,
                          color: m.online ? null : pal.onSurfaceVariant,
                        ),
                      ),
                      Text(
                        m.fingerprint,
                        style: SynAckTheme.mono(context, fontSize: 11, color: pal.onSurfaceVariant),
                      ),
                      if (m.isHub && m.online)
                        SynAckStatusPill(
                          label: 'HUB',
                          mono: true,
                          backgroundColor: pal.successContainer,
                          foregroundColor: pal.success,
                        ),
                    ],
                  ),
                  const SizedBox(height: 2),
                  Text(
                    m.routeLabel,
                    style: SynAckTheme.mono(
                      context,
                      fontSize: 11,
                      color: m.hopCount == 1
                          ? pal.success
                          : (m.hopCount >= 2 ? pal.accent : pal.onSurfaceVariant),
                    ),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  Future<void> _confirmLeaveGroup(GroupSnapshotModel group) async {
    final ok = await showSynAckDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text('确认退出「${group.name}」？'),
        content: Text(
          group.isPersistent
              ? '退出后会向群友广播离群记录并清除本机保存的群密钥，之后需重新受邀才能加入。若只想暂时离线，请点「离线待机」。'
              : '退出后将断开当前临时房间连接。',
        ),
        actions: [
          TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('取消')),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: Theme.of(ctx).colorScheme.error),
            onPressed: () => Navigator.pop(ctx, true),
            child: const Text('退出群组'),
          ),
        ],
      ),
    );
    if (ok == true) {
      widget.ctrl.leaveGroup(group.id);
    }
  }

  String _topologyLabel(String mode) {
    return switch (mode) {
      'hub_and_ring' => '枢纽 + 环形',
      'ring' => '环形自愈',
      'direct_1v1' => '双人直连',
      _ => '待机等待',
    };
  }
}

/// Shared review dialog triggered only when a member voluntarily taps a weak
/// pending-join notice banner (never auto-popped to interrupt work).
Future<void> showReviewGroupJoinDialog(
  BuildContext context,
  AppController ctrl,
  S s,
  PendingJoinModel pj,
) async {
  final theme = Theme.of(context);
  final pal = context.palette;

  final decision = await showSynAckDialog<bool>(
    context: context,
    builder: (ctx) => AlertDialog(
      title: const Text('入群安全核对'),
      content: SizedBox(
        width: 400,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              '设备「${pj.applicantName}」申请加入群组「${pj.groupName}」',
              style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
            ),
            const SizedBox(height: 4),
            Text(
              '设备指纹：${pj.applicantFingerprint}',
              style: SynAckTheme.mono(ctx, fontSize: 12, color: pal.onSurfaceVariant),
            ),
            const SizedBox(height: 14),
            Text(
              '请与对方核对 12 位握手验证码完全一致：',
              style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
            ),
            const SizedBox(height: 8),
            Container(
              width: double.infinity,
              padding: const EdgeInsets.symmetric(vertical: 14, horizontal: 12),
              decoration: BoxDecoration(
                color: pal.surfaceLow,
                borderRadius: BorderRadius.circular(6),
                border: Border.all(color: theme.colorScheme.primary.withValues(alpha: 0.45)),
              ),
              child: Text(
                pj.verificationCode.isEmpty ? '（等待核对码）' : pj.verificationCode,
                textAlign: TextAlign.center,
                style: SynAckTheme.mono(
                  ctx,
                  fontSize: 22,
                  fontWeight: FontWeight.w700,
                  letterSpacing: 1.6,
                ),
              ),
            ),
            const SizedBox(height: 10),
            Text(
              '只要群内任意一位成员点击同意，全群会自动同步该成员且其他人的提醒会自动消失。',
              style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(ctx, false),
          style: TextButton.styleFrom(foregroundColor: theme.colorScheme.error),
          child: Text(s.t('groups.reject_join')),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(ctx, true),
          child: Text(s.t('groups.approve_join')),
        ),
      ],
    ),
  );
  if (decision != null) {
    ctrl.resolveGroupJoin(pj.groupId, pj.requestId, approve: decision);
  }
}

/// Architectural dot-grid Hub-and-Ring live topology canvas.
///
/// Zero-Ticker Idle Guarantee:
/// - Smoothly tweens node layout changes (260ms) when membership/topology updates,
///   then stops.
/// - Only runs edge flow pulses while [isTransferring] is true AND reduced-motion
///   is off. Completely idle (0% CPU) otherwise.
class _AnimatedTopologyCanvas extends StatefulWidget {
  const _AnimatedTopologyCanvas({
    required this.group,
    required this.isTransferring,
  });

  final GroupSnapshotModel group;
  final bool isTransferring;

  @override
  State<_AnimatedTopologyCanvas> createState() => _AnimatedTopologyCanvasState();
}

class _AnimatedTopologyCanvasState extends State<_AnimatedTopologyCanvas>
    with TickerProviderStateMixin {
  AnimationController? _flowCtrl;
  late AnimationController _morphCtrl;
  Map<String, Offset> _fromNorm = {};
  Map<String, Offset> _toNorm = {};

  @override
  void initState() {
    super.initState();
    _morphCtrl = AnimationController(
      vsync: this,
      duration: const Duration(milliseconds: 260),
      value: 1.0,
    );
    _toNorm = _computeNormalizedPositions(widget.group);
    _fromNorm = Map.of(_toNorm);
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncFlowTicker();
  }

  @override
  void didUpdateWidget(covariant _AnimatedTopologyCanvas oldWidget) {
    super.didUpdateWidget(oldWidget);
    final nextNorm = _computeNormalizedPositions(widget.group);
    if (!_samePositions(_toNorm, nextNorm)) {
      _fromNorm = _currentInterpolatedPositions();
      _toNorm = nextNorm;
      if (SynAckMotion.reduced(context)) {
        _fromNorm = Map.of(_toNorm);
        _morphCtrl.value = 1.0;
      } else {
        _morphCtrl.forward(from: 0.0);
      }
    }
    if (oldWidget.isTransferring != widget.isTransferring) {
      _syncFlowTicker();
    }
  }

  void _syncFlowTicker() {
    final shouldPulse = widget.isTransferring && !SynAckMotion.reduced(context);
    if (shouldPulse) {
      _flowCtrl ??= AnimationController(
        vsync: this,
        duration: const Duration(milliseconds: 1600),
      );
      if (!_flowCtrl!.isAnimating) _flowCtrl!.repeat();
    } else {
      _flowCtrl?.stop();
      _flowCtrl?.dispose();
      _flowCtrl = null;
    }
  }

  @override
  void dispose() {
    _flowCtrl?.dispose();
    _morphCtrl.dispose();
    super.dispose();
  }

  Map<String, Offset> _computeNormalizedPositions(GroupSnapshotModel g) {
    final online = g.members.where((m) => m.online).toList();
    final map = <String, Offset>{};
    if (online.isEmpty) return map;
    if (online.length == 1) {
      map[online.first.deviceId] = Offset.zero;
      return map;
    }
    for (var i = 0; i < online.length; i++) {
      final angle = -math.pi / 2 + (2 * math.pi * i / online.length);
      map[online[i].deviceId] = Offset(math.cos(angle), math.sin(angle));
    }
    return map;
  }

  bool _samePositions(Map<String, Offset> a, Map<String, Offset> b) {
    if (a.length != b.length) return false;
    for (final entry in a.entries) {
      final other = b[entry.key];
      if (other == null) return false;
      if ((other - entry.value).distanceSquared > 0.0001) return false;
    }
    return true;
  }

  Map<String, Offset> _currentInterpolatedPositions() {
    final t = Curves.easeOutCubic.transform(_morphCtrl.value);
    final res = <String, Offset>{};
    for (final entry in _toNorm.entries) {
      final start = _fromNorm[entry.key] ?? Offset.zero;
      res[entry.key] = Offset.lerp(start, entry.value, t)!;
    }
    return res;
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final listenable = _flowCtrl != null
        ? Listenable.merge([_morphCtrl, _flowCtrl!])
        : _morphCtrl;

    return RepaintBoundary(
      child: AnimatedBuilder(
        animation: listenable,
        builder: (context, _) {
          return CustomPaint(
            painter: _TopologyPainter(
              group: widget.group,
              normPositions: _currentInterpolatedPositions(),
              flowPhase: _flowCtrl?.value,
              inkColor: theme.colorScheme.onSurface,
              hubColor: pal.success,
              accentColor: pal.accent,
              gridColor: pal.outlineVariant,
              mutedColor: pal.onSurfaceVariant,
              surfaceColor: pal.surfaceLowest,
            ),
          );
        },
      ),
    );
  }
}

class _TopologyPainter extends CustomPainter {
  _TopologyPainter({
    required this.group,
    required this.normPositions,
    required this.flowPhase,
    required this.inkColor,
    required this.hubColor,
    required this.accentColor,
    required this.gridColor,
    required this.mutedColor,
    required this.surfaceColor,
  });

  final GroupSnapshotModel group;
  final Map<String, Offset> normPositions;
  final double? flowPhase;
  final Color inkColor;
  final Color hubColor;
  final Color accentColor;
  final Color gridColor;
  final Color mutedColor;
  final Color surfaceColor;

  @override
  void paint(Canvas canvas, Size size) {
    // 1. Subtle architectural dot-grid background
    final dotPaint = Paint()..color = gridColor.withValues(alpha: 0.75);
    const step = 18.0;
    for (double x = step; x < size.width; x += step) {
      for (double y = step; y < size.height; y += step) {
        canvas.drawCircle(Offset(x, y), 0.9, dotPaint);
      }
    }

    final online = group.members.where((m) => m.online).toList();
    if (online.isEmpty) return;

    final center = Offset(size.width / 2, size.height / 2 - 4);
    final radius = math.min(size.width * 0.34, size.height * 0.33);
    final positions = <String, Offset>{};
    for (final m in online) {
      final norm = normPositions[m.deviceId] ?? Offset.zero;
      positions[m.deviceId] = Offset(
        center.dx + norm.dx * radius,
        center.dy + norm.dy * radius,
      );
    }

    // Subtle reference orbit ring when >= 3 nodes
    if (online.length >= 3) {
      canvas.drawCircle(
        center,
        radius,
        Paint()
          ..color = gridColor.withValues(alpha: 0.55)
          ..style = PaintingStyle.stroke
          ..strokeWidth = 1.0,
      );
    }

    // 2. Active encrypted edges
    for (final e in group.edges) {
      final p1 = positions[e.from];
      final p2 = positions[e.to];
      if (p1 == null || p2 == null) continue;
      final isDirect1v1 = e.kind == 'direct_1v1';
      final isHubEdge = e.kind == 'hub';
      final edgeColor = isDirect1v1
          ? hubColor.withValues(alpha: 0.85)
          : (isHubEdge ? accentColor.withValues(alpha: 0.82) : mutedColor.withValues(alpha: 0.6));
      final edgePaint = Paint()
        ..color = edgeColor
        ..strokeWidth = (isHubEdge || isDirect1v1) ? 2.0 : 1.4
        ..style = PaintingStyle.stroke;

      if (isHubEdge || isDirect1v1) {
        canvas.drawLine(p1, p2, edgePaint);
      } else {
        final totalLen = (p2 - p1).distance;
        const dash = 5.0;
        const gap = 4.0;
        double d = 0;
        while (d < totalLen) {
          final t0 = d / totalLen;
          final t1 = math.min(d + dash, totalLen) / totalLen;
          canvas.drawLine(Offset.lerp(p1, p2, t0)!, Offset.lerp(p1, p2, t1)!, edgePaint);
          d += dash + gap;
        }
      }

      // Directional data pulse dots ONLY while actively transferring
      if (flowPhase != null) {
        final dotPos = Offset.lerp(p1, p2, flowPhase!)!;
        canvas.drawCircle(
          dotPos,
          3.2,
          Paint()..color = isHubEdge ? accentColor : hubColor,
        );
      }
    }

    // 3. Precision geometric nodes
    for (final m in online) {
      final pos = positions[m.deviceId]!;
      final nodeR = m.isHub ? 17.5 : 14.0;

      // Subtle outer precision ring for Hub
      if (m.isHub) {
        canvas.drawCircle(
          pos,
          nodeR + 4.5,
          Paint()
            ..color = hubColor.withValues(alpha: 0.25)
            ..style = PaintingStyle.stroke
            ..strokeWidth = 1.2,
        );
      }

      canvas.drawCircle(pos, nodeR, Paint()..color = surfaceColor);
      canvas.drawCircle(
        pos,
        nodeR,
        Paint()
          ..color = m.isHub ? hubColor : (m.isSelf ? inkColor : mutedColor)
          ..strokeWidth = (m.isHub || m.isSelf) ? 2.0 : 1.4
          ..style = PaintingStyle.stroke,
      );

      // Crisp inner precision dot
      canvas.drawCircle(
        pos,
        m.isHub ? 4.2 : (m.isSelf ? 3.5 : 2.5),
        Paint()..color = m.isHub ? hubColor : (m.isSelf ? inkColor : mutedColor),
      );

      final label = m.isSelf
          ? '本机'
          : (m.name.length > 9 ? '${m.name.substring(0, 8)}…' : m.name);
      final tp = TextPainter(
        text: TextSpan(
          text: m.isHub ? '$label · HUB' : label,
          style: TextStyle(
            fontSize: 11,
            color: inkColor,
            fontWeight: (m.isSelf || m.isHub) ? FontWeight.w600 : FontWeight.w500,
          ),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      tp.paint(canvas, Offset(pos.dx - tp.width / 2, pos.dy + nodeR + 6));
    }
  }

  @override
  bool shouldRepaint(covariant _TopologyPainter oldDelegate) =>
      oldDelegate.group != group ||
      oldDelegate.flowPhase != flowPhase ||
      oldDelegate.normPositions != normPositions;
}
