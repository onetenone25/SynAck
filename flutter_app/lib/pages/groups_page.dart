import 'dart:math' as math;

import 'package:file_picker/file_picker.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../core/app_controller.dart';
import '../l10n/strings.dart';
import '../theme/synack_theme.dart';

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
    final created = await showDialog<bool>(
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
                SegmentedButton<String>(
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
    final submitted = await showDialog<bool>(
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
    await showDialog<void>(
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
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: ctx.palette.outlineVariant),
                  ),
                  child: QrImageView(
                    data: code,
                    version: QrVersions.auto,
                    size: 180,
                    backgroundColor: Colors.white,
                  ),
                ),
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(10),
                  decoration: BoxDecoration(
                    color: ctx.palette.surfaceLow,
                    borderRadius: BorderRadius.circular(8),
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
    final isWide = MediaQuery.sizeOf(context).width >= 880;
    final selected = ctrl.selectedGroup;
    _syncSelectedTargets(selected);

    return SingleChildScrollView(
      padding: EdgeInsets.all(isWide ? 24 : 16),
      child: Align(
        alignment: Alignment.topCenter,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 1100),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _buildHeader(context, ctrl, s),
              if (ctrl.joiningGroup) ...[
                const SizedBox(height: 14),
                _buildJoiningWaitCard(context, ctrl),
              ],
              const SizedBox(height: 16),
              if (ctrl.groups.isEmpty)
                _buildEmptyCard(context, s)
              else if (isWide)
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SizedBox(
                      width: 300,
                      child: _buildGroupList(context, ctrl, s),
                    ),
                    const SizedBox(width: 16),
                    Expanded(
                      child: selected == null
                          ? const SizedBox.shrink()
                          : _buildGroupDetail(context, ctrl, s, selected),
                    ),
                  ],
                )
              else ...[
                _buildGroupList(context, ctrl, s),
                if (selected != null) ...[
                  const SizedBox(height: 16),
                  _buildGroupDetail(context, ctrl, s, selected),
                ],
              ],
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildHeader(BuildContext context, AppController ctrl, S s) {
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
              style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700),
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

  Widget _buildJoiningWaitCard(BuildContext context, AppController ctrl) {
    final info = ctrl.joiningWaitInfo;
    final theme = Theme.of(context);
    final pal = context.palette;

    return Card(
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Row(
          children: [
            const SizedBox(
              width: 18,
              height: 18,
              child: CircularProgressIndicator(strokeWidth: 2),
            ),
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
                    Row(
                      children: [
                        Text(
                          '12 位核对码：',
                          style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                        ),
                        Container(
                          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                          decoration: BoxDecoration(
                            color: pal.surfaceLow,
                            borderRadius: BorderRadius.circular(6),
                            border: Border.all(color: pal.outlineVariant),
                          ),
                          child: SelectableText(
                            info.verificationCode,
                            style: SynAckTheme.mono(
                              context,
                              fontSize: 15,
                              fontWeight: FontWeight.w700,
                              letterSpacing: 1.2,
                              color: theme.colorScheme.primary,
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
      ),
    );
  }

  Widget _buildEmptyCard(BuildContext context, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Card(
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 24, vertical: 36),
        child: Column(
          children: [
            Icon(Icons.hub_outlined, size: 40, color: pal.onSurfaceVariant),
            const SizedBox(height: 12),
            Text(
              s.t('groups.empty'),
              textAlign: TextAlign.center,
              style: theme.textTheme.bodyMedium?.copyWith(color: pal.onSurfaceVariant),
            ),
            const SizedBox(height: 16),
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
                  icon: const Icon(Icons.login_rounded, size: 17),
                  label: Text(s.t('groups.join')),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildGroupList(BuildContext context, AppController ctrl, S s) {
    final theme = Theme.of(context);
    final pal = context.palette;
    final selectedId = ctrl.selectedGroup?.id;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final g in ctrl.groups) ...[
          Card(
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(10),
              side: BorderSide(
                color: g.id == selectedId ? theme.colorScheme.primary : pal.outlineVariant,
                width: g.id == selectedId ? 1.5 : 1,
              ),
            ),
            child: InkWell(
              borderRadius: BorderRadius.circular(10),
              onTap: () => ctrl.selectGroup(g.id),
              child: Padding(
                padding: const EdgeInsets.all(14),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Container(
                          width: 8,
                          height: 8,
                          decoration: BoxDecoration(
                            color: g.active ? pal.success : pal.onSurfaceVariant.withValues(alpha: 0.4),
                            shape: BoxShape.circle,
                          ),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            g.name,
                            style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        if (g.pendingJoins.isNotEmpty)
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                            decoration: BoxDecoration(
                              color: pal.warningContainer,
                              borderRadius: BorderRadius.circular(999),
                            ),
                            child: Text(
                              '+${g.pendingJoins.length} 申请',
                              style: theme.textTheme.labelSmall?.copyWith(
                                color: pal.warning,
                                fontWeight: FontWeight.w700,
                              ),
                            ),
                          ),
                      ],
                    ),
                    const SizedBox(height: 8),
                    Wrap(
                      spacing: 6,
                      runSpacing: 4,
                      children: [
                        _pill(
                          context,
                          g.isPersistent ? s.t('groups.mode_persistent') : s.t('groups.mode_ephemeral'),
                          pal.surfaceLow,
                          pal.onSurfaceVariant,
                        ),
                        _pill(
                          context,
                          g.active
                              ? '在线 ${g.onlineCount}/${g.totalMembers} · ${_topologyLabel(g.topologyMode)}'
                              : '离线待机 (${g.totalMembers}人)',
                          g.active ? pal.successContainer : pal.surfaceLow,
                          g.active ? pal.success : pal.onSurfaceVariant,
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ),
          ),
          const SizedBox(height: 8),
        ],
      ],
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
        // Top overview & lifecycle actions card
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Row(
                            children: [
                              Flexible(
                                child: Text(
                                  group.name,
                                  style: theme.textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w700),
                                  overflow: TextOverflow.ellipsis,
                                ),
                              ),
                              const SizedBox(width: 8),
                              _pill(
                                context,
                                group.isPersistent ? s.t('groups.mode_persistent') : s.t('groups.mode_ephemeral'),
                                pal.surfaceLow,
                                pal.onSurfaceVariant,
                              ),
                            ],
                          ),
                          const SizedBox(height: 4),
                          Text(
                            group.active
                                ? '模式：${_topologyLabel(group.topologyMode)} · 在线 ${group.onlineCount}/${group.totalMembers} 台 · 本机直连边 ${group.directLinkCount} 条'
                                : '当前未上线（零后台外联），点击「上线归队」自动重连在线群友',
                            style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 12),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    if (group.active) ...[
                      FilledButton.tonalIcon(
                        onPressed: () => _showInviteDialog(group),
                        icon: const Icon(Icons.person_add_alt_1_rounded, size: 17),
                        label: Text(s.t('groups.invite')),
                      ),
                      OutlinedButton.icon(
                        onPressed: () => ctrl.stopGroup(group.id),
                        icon: const Icon(Icons.power_settings_new_rounded, size: 17),
                        label: Text(group.isPersistent ? s.t('groups.stop') : '解散房间'),
                      ),
                    ] else
                      FilledButton.icon(
                        onPressed: () => ctrl.startGroup(group.id),
                        icon: const Icon(Icons.play_arrow_rounded, size: 18),
                        label: Text(s.t('groups.start')),
                      ),
                    TextButton.icon(
                      onPressed: () => _confirmLeaveGroup(group),
                      style: TextButton.styleFrom(foregroundColor: theme.colorScheme.error),
                      icon: const Icon(Icons.logout_rounded, size: 16),
                      label: Text(s.t('groups.leave')),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),

        // Weak-notification join requests inside this group (non-blocking)
        for (final pj in group.pendingJoins) ...[
          const SizedBox(height: 10),
          _buildWeakJoinCard(context, ctrl, s, pj),
        ],

        // Pending dropped/shared files quick send bar
        if (group.active && ctrl.pendingFiles.isNotEmpty) ...[
          const SizedBox(height: 12),
          Card(
            color: theme.colorScheme.primaryContainer.withValues(alpha: 0.35),
            child: Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Icon(Icons.inventory_2_outlined, size: 18, color: theme.colorScheme.primary),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          '待发送队列已有 ${ctrl.pendingFiles.length} 个文件/文件夹，可直接发给下方勾选的群成员',
                          style: theme.textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w600),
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
                        icon: const Icon(Icons.send_rounded, size: 16),
                        label: Text('立即发给已选 (${_selectedTargets.length} 台)'),
                      ),
                      OutlinedButton.icon(
                        onPressed: (onlineOthers.isEmpty || ctrl.groupSending)
                            ? null
                            : () => ctrl.sendPendingToGroup(group.id, broadcastAll: true),
                        icon: const Icon(Icons.campaign_outlined, size: 16),
                        label: const Text('全群广播这批文件'),
                      ),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ],

        // Members & Selective Sending Card (Main send flow + Secondary broadcast)
        const SizedBox(height: 12),
        Card(
          child: Padding(
            padding: const EdgeInsets.all(16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        s.t('groups.members'),
                        style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                      ),
                    ),
                    if (onlineOthers.isNotEmpty)
                      TextButton(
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
                      ),
                  ],
                ),
                const SizedBox(height: 6),
                if (onlineOthers.isEmpty)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 12),
                    child: Text(
                      group.active
                          ? '当前暂无其他在线成员。点击上方「邀请新设备」把邀请码发给群友，或等待已加入的持久成员上线自动归队。'
                          : '点击上方「上线归队」后即可连接群成员并互传文件。',
                      style: theme.textTheme.bodySmall?.copyWith(color: pal.onSurfaceVariant),
                    ),
                  )
                else
                  for (final m in onlineOthers)
                    _buildMemberRow(context, m, selectable: group.active),
                for (final m in selfMember)
                  _buildMemberRow(context, m, selectable: false),
                if (offlineOthers.isNotEmpty) ...[
                  const Divider(height: 18),
                  Text(
                    '离线成员（重新上线后自动归队）',
                    style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
                  ),
                  const SizedBox(height: 4),
                  for (final m in offlineOthers)
                    _buildMemberRow(context, m, selectable: false),
                ],
                if (group.active) ...[
                  const Divider(height: 22),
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
                      FilledButton.tonalIcon(
                        onPressed: (onlineOthers.isEmpty || _selectedTargets.isEmpty || ctrl.groupSending)
                            ? null
                            : () => _pickAndSend(group, folder: true, broadcastAll: false),
                        icon: const Icon(Icons.folder_outlined, size: 17),
                        label: Text('${s.t('groups.send_selected_folder')} (${_selectedTargets.length})'),
                      ),
                      OutlinedButton.icon(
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
        ),

        // Clean geometric live Hub + Ring topology visualization
        if (group.active) ...[
          const SizedBox(height: 12),
          Card(
            child: Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  InkWell(
                    onTap: () => setState(() => _showTopology = !_showTopology),
                    child: Row(
                      children: [
                        Icon(Icons.hub_outlined, size: 18, color: theme.colorScheme.primary),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            s.t('groups.topology'),
                            style: theme.textTheme.titleSmall?.copyWith(fontWeight: FontWeight.w700),
                          ),
                        ),
                        Icon(
                          _showTopology ? Icons.expand_less_rounded : Icons.expand_more_rounded,
                          color: pal.onSurfaceVariant,
                        ),
                      ],
                    ),
                  ),
                  if (_showTopology) ...[
                    const SizedBox(height: 12),
                    SizedBox(
                      height: 220,
                      width: double.infinity,
                      child: CustomPaint(
                        painter: _TopologyPainter(
                          group: group,
                          primaryColor: theme.colorScheme.primary,
                          hubColor: pal.success,
                          borderColor: pal.outlineVariant,
                          textColor: theme.colorScheme.onSurface,
                          mutedColor: pal.onSurfaceVariant,
                          surfaceColor: pal.surfaceLowest,
                        ),
                      ),
                    ),
                    const SizedBox(height: 6),
                    Text(
                      '实线 = 当前活跃加密链路（蓝线：枢纽捷径 / 灰线：环形骨架）；某边断开时路由自动沿环反向绕行，中继节点仅转发端到端密文。',
                      style: theme.textTheme.labelSmall?.copyWith(color: pal.onSurfaceVariant),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ],
      ],
    );
  }

  Widget _buildWeakJoinCard(BuildContext context, AppController ctrl, S s, PendingJoinModel pj) {
    final theme = Theme.of(context);
    final pal = context.palette;

    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: pal.warningContainer.withValues(alpha: 0.7),
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: pal.warning.withValues(alpha: 0.35)),
      ),
      child: Row(
        children: [
          Icon(Icons.person_add_outlined, size: 18, color: pal.warning),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              '「${pj.applicantName}」(${pj.applicantFingerprint}) 申请加入，任意一位成员核对后即可通过',
              style: theme.textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
            ),
          ),
          const SizedBox(width: 8),
          FilledButton.tonal(
            onPressed: () => showReviewGroupJoinDialog(context, ctrl, s, pj),
            style: FilledButton.styleFrom(visualDensity: VisualDensity.compact),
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
      borderRadius: BorderRadius.circular(8),
      onTap: selectable
          ? () {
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
        padding: const EdgeInsets.symmetric(vertical: 6, horizontal: 4),
        child: Row(
          children: [
            if (selectable)
              Checkbox(
                value: checked,
                visualDensity: VisualDensity.compact,
                onChanged: (v) {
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
                  size: 18,
                  color: m.online ? theme.colorScheme.primary : pal.onSurfaceVariant,
                ),
              ),
            const SizedBox(width: 4),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Wrap(
                    spacing: 6,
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
                        style: SynAckTheme.mono(context, fontSize: 11.5, color: pal.onSurfaceVariant),
                      ),
                      if (m.isHub && m.online)
                        _pill(context, '枢纽 Hub', pal.successContainer, pal.success),
                    ],
                  ),
                  const SizedBox(height: 2),
                  Text(
                    m.routeLabel,
                    style: theme.textTheme.bodySmall?.copyWith(
                      color: m.hopCount == 1
                          ? pal.success
                          : (m.hopCount >= 2 ? theme.colorScheme.primary : pal.onSurfaceVariant),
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
    final ok = await showDialog<bool>(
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

  Widget _pill(BuildContext context, String text, Color bg, Color fg) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
      decoration: BoxDecoration(
        color: bg,
        borderRadius: BorderRadius.circular(999),
      ),
      child: Text(
        text,
        style: Theme.of(context).textTheme.labelSmall?.copyWith(
              color: fg,
              fontWeight: FontWeight.w600,
            ),
      ),
    );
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

  final decision = await showDialog<bool>(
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
                borderRadius: BorderRadius.circular(10),
                border: Border.all(color: pal.outlineVariant),
              ),
              child: Text(
                pj.verificationCode.isEmpty ? '（等待核对码）' : pj.verificationCode,
                textAlign: TextAlign.center,
                style: SynAckTheme.mono(
                  ctx,
                  fontSize: 20,
                  fontWeight: FontWeight.w700,
                  letterSpacing: 1.5,
                  color: theme.colorScheme.primary,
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

class _TopologyPainter extends CustomPainter {
  _TopologyPainter({
    required this.group,
    required this.primaryColor,
    required this.hubColor,
    required this.borderColor,
    required this.textColor,
    required this.mutedColor,
    required this.surfaceColor,
  });

  final GroupSnapshotModel group;
  final Color primaryColor;
  final Color hubColor;
  final Color borderColor;
  final Color textColor;
  final Color mutedColor;
  final Color surfaceColor;

  @override
  void paint(Canvas canvas, Size size) {
    final online = group.members.where((m) => m.online).toList();
    if (online.isEmpty) return;

    final center = Offset(size.width / 2, size.height / 2);
    final radius = math.min(size.width, size.height) * 0.34;
    final positions = <String, Offset>{};

    if (online.length == 1) {
      positions[online.first.deviceId] = center;
    } else {
      for (var i = 0; i < online.length; i++) {
        final angle = -math.pi / 2 + (2 * math.pi * i / online.length);
        positions[online[i].deviceId] = Offset(
          center.dx + radius * math.cos(angle),
          center.dy + radius * math.sin(angle),
        );
      }
    }

    // Draw edges first
    for (final e in group.edges) {
      final p1 = positions[e.from];
      final p2 = positions[e.to];
      if (p1 == null || p2 == null) continue;
      final isHubEdge = e.kind == 'hub' || e.kind == 'direct_1v1';
      final paint = Paint()
        ..color = isHubEdge ? primaryColor.withValues(alpha: 0.72) : mutedColor.withValues(alpha: 0.55)
        ..strokeWidth = isHubEdge ? 2.0 : 1.5
        ..style = PaintingStyle.stroke;
      canvas.drawLine(p1, p2, paint);
    }

    // Draw nodes
    for (final m in online) {
      final pos = positions[m.deviceId]!;
      final nodeR = m.isHub ? 17.0 : 14.0;
      canvas.drawCircle(pos, nodeR, Paint()..color = surfaceColor);
      canvas.drawCircle(
        pos,
        nodeR,
        Paint()
          ..color = m.isHub ? hubColor : (m.isSelf ? primaryColor : mutedColor)
          ..strokeWidth = m.isSelf || m.isHub ? 2.2 : 1.4
          ..style = PaintingStyle.stroke,
      );

      final label = m.isSelf
          ? '本机'
          : (m.name.length > 8 ? '${m.name.substring(0, 7)}…' : m.name);
      final tp = TextPainter(
        text: TextSpan(
          text: m.isHub ? '$label (Hub)' : label,
          style: TextStyle(fontSize: 11, color: textColor, fontWeight: FontWeight.w500),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      tp.paint(canvas, Offset(pos.dx - tp.width / 2, pos.dy + nodeR + 4));
    }
  }

  @override
  bool shouldRepaint(covariant _TopologyPainter oldDelegate) => oldDelegate.group != group;
}
