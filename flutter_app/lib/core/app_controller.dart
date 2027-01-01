import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';

import 'android_native.dart';
import 'synack_ffi.dart';

class DeviceInfo {
  const DeviceInfo({
    required this.appVersion,
    required this.deviceId,
    required this.deviceName,
    required this.fingerprint,
    required this.state,
    required this.ipv6Ready,
    required this.ipv6Summary,
    required this.saveDir,
    required this.portable,
  });

  final String appVersion;
  final String deviceId;
  final String deviceName;
  final String fingerprint;
  final String state;
  final bool ipv6Ready;
  final String ipv6Summary;
  final String saveDir;
  final bool portable;

  factory DeviceInfo.fromJson(Map<String, dynamic> m) => DeviceInfo(
        appVersion: (m['app_version'] ?? '0.4.2').toString(),
        deviceId: (m['device_id'] ?? '').toString(),
        deviceName: (m['device_name'] ?? 'SynAck').toString(),
        fingerprint: (m['fingerprint'] ?? '').toString(),
        state: (m['state'] ?? 'idle').toString(),
        ipv6Ready: m['ipv6_ready'] == true,
        ipv6Summary: (m['ipv6_summary'] ?? '').toString(),
        saveDir: (m['save_dir'] ?? '').toString(),
        portable: m['portable'] == true,
      );
}

class ReceiveSessionInfo {
  const ReceiveSessionInfo({
    required this.tcpPort,
    required this.discoverable,
    required this.remote,
    this.base32Code = '',
    this.shortCode12 = '',
    this.candidateCount = 0,
    this.ipv6Count = 0,
    this.nat = '',
    this.codeError = '',
    this.rendezvousEnabled = false,
  });

  final int tcpPort;
  final bool discoverable;
  final bool remote;
  final String base32Code;
  final String shortCode12;
  final int candidateCount;
  final int ipv6Count;
  final String nat;
  final String codeError;
  final bool rendezvousEnabled;
}

class ActiveProgress {
  const ActiveProgress({
    required this.fileName,
    required this.state,
    required this.percent,
    required this.speedMbps,
    required this.bytesTransferred,
    required this.totalBytes,
    required this.activeConns,
  });

  final String fileName;
  final String state;
  final double percent;
  final double speedMbps;
  final int bytesTransferred;
  final int totalBytes;
  final int activeConns;
}

class VerifyPrompt {
  const VerifyPrompt({
    required this.requestId,
    required this.peerName,
    required this.peerFingerprint,
    required this.remoteAddr,
    required this.verificationCode,
    required this.isLan,
    required this.keyChanged,
  });

  final String requestId;
  final String peerName;
  final String peerFingerprint;
  final String remoteAddr;
  final String verificationCode;
  final bool isLan;
  final bool keyChanged;
}

class OfferPrompt {
  const OfferPrompt({
    required this.requestId,
    required this.peerName,
    required this.fileCount,
    required this.firstFile,
    required this.totalSize,
  });

  final String requestId;
  final String peerName;
  final int fileCount;
  final String firstFile;
  final int totalSize;
}

class PairedSessionInfo {
  const PairedSessionInfo({
    required this.sessionId,
    required this.role,
    required this.peerDeviceId,
    required this.peerName,
    required this.peerFingerprint,
    required this.remoteAddr,
    required this.isLan,
    required this.connectionTier,
  });

  final String sessionId;
  final String role;
  final String peerDeviceId;
  final String peerName;
  final String peerFingerprint;
  final String remoteAddr;
  final bool isLan;
  final String connectionTier;

  factory PairedSessionInfo.fromJson(Map<String, dynamic> m) => PairedSessionInfo(
        sessionId: (m['session_id'] ?? '').toString(),
        role: (m['role'] ?? '').toString(),
        peerDeviceId: (m['peer_device_id'] ?? '').toString(),
        peerName: (m['peer_name'] ?? 'Unknown').toString(),
        peerFingerprint: (m['peer_fingerprint'] ?? '').toString(),
        remoteAddr: (m['remote_addr'] ?? '').toString(),
        isLan: m['is_lan'] == true,
        connectionTier: (m['connection_tier'] ?? '直连').toString(),
      );
}

class GroupMemberModel {
  const GroupMemberModel({
    required this.deviceId,
    required this.name,
    required this.fingerprint,
    required this.isSelf,
    required this.online,
    required this.isHub,
    required this.isDesktop,
    required this.allowRelay,
    required this.directNeighbor,
    required this.hopCount,
    required this.routePath,
    required this.routeLabel,
    required this.rttMs,
  });

  final String deviceId;
  final String name;
  final String fingerprint;
  final bool isSelf;
  final bool online;
  final bool isHub;
  final bool isDesktop;
  final bool allowRelay;
  final bool directNeighbor;
  final int hopCount;
  final List<String> routePath;
  final String routeLabel;
  final int rttMs;

  factory GroupMemberModel.fromJson(Map<String, dynamic> m) => GroupMemberModel(
        deviceId: (m['device_id'] ?? '').toString(),
        name: (m['name'] ?? '').toString(),
        fingerprint: (m['fingerprint'] ?? '').toString(),
        isSelf: m['is_self'] == true,
        online: m['online'] == true,
        isHub: m['is_hub'] == true,
        isDesktop: m['is_desktop'] == true,
        allowRelay: m['allow_relay'] == true,
        directNeighbor: m['direct_neighbor'] == true,
        hopCount: ((m['hop_count'] ?? -1) as num).toInt(),
        routePath: m['route_path'] is List
            ? (m['route_path'] as List).map((e) => e.toString()).toList()
            : const [],
        routeLabel: (m['route_label'] ?? '').toString(),
        rttMs: ((m['rtt_ms'] ?? 0) as num).toInt(),
      );
}

class TopologyEdgeModel {
  const TopologyEdgeModel({
    required this.from,
    required this.to,
    required this.rttMs,
    required this.kind,
  });

  final String from;
  final String to;
  final int rttMs;
  final String kind;

  factory TopologyEdgeModel.fromJson(Map<String, dynamic> m) => TopologyEdgeModel(
        from: (m['from'] ?? '').toString(),
        to: (m['to'] ?? '').toString(),
        rttMs: ((m['rtt_ms'] ?? 0) as num).toInt(),
        kind: (m['kind'] ?? 'ring').toString(),
      );
}

class PendingJoinModel {
  const PendingJoinModel({
    required this.requestId,
    required this.groupId,
    required this.groupName,
    required this.applicantId,
    required this.applicantName,
    required this.applicantFingerprint,
    required this.verificationCode,
  });

  final String requestId;
  final String groupId;
  final String groupName;
  final String applicantId;
  final String applicantName;
  final String applicantFingerprint;
  final String verificationCode;

  factory PendingJoinModel.fromJson(Map<String, dynamic> m, String groupName) => PendingJoinModel(
        requestId: (m['request_id'] ?? '').toString(),
        groupId: (m['group_id'] ?? '').toString(),
        groupName: groupName,
        applicantId: (m['applicant_id'] ?? '').toString(),
        applicantName: (m['applicant_name'] ?? '新设备').toString(),
        applicantFingerprint: (m['applicant_fingerprint'] ?? '').toString(),
        verificationCode: (m['verification_code'] ?? '').toString(),
      );
}

class GroupSnapshotModel {
  const GroupSnapshotModel({
    required this.id,
    required this.name,
    required this.mode,
    required this.active,
    required this.listenAddr,
    required this.topologyMode,
    required this.onlineCount,
    required this.totalMembers,
    required this.hubIds,
    required this.members,
    required this.edges,
    required this.pendingJoins,
    required this.directLinkCount,
  });

  final String id;
  final String name;
  final String mode; // 'persistent' | 'ephemeral'
  final bool active;
  final String listenAddr;
  final String topologyMode;
  final int onlineCount;
  final int totalMembers;
  final List<String> hubIds;
  final List<GroupMemberModel> members;
  final List<TopologyEdgeModel> edges;
  final List<PendingJoinModel> pendingJoins;
  final int directLinkCount;

  bool get isPersistent => mode == 'persistent';

  factory GroupSnapshotModel.fromJson(Map<String, dynamic> m) {
    final gName = (m['name'] ?? '').toString();
    return GroupSnapshotModel(
      id: (m['id'] ?? '').toString(),
      name: gName,
      mode: (m['mode'] ?? 'persistent').toString(),
      active: m['active'] == true,
      listenAddr: (m['listen_addr'] ?? '').toString(),
      topologyMode: (m['topology_mode'] ?? 'standby').toString(),
      onlineCount: ((m['online_count'] ?? 0) as num).toInt(),
      totalMembers: ((m['total_members'] ?? 0) as num).toInt(),
      hubIds: m['hub_ids'] is List
          ? (m['hub_ids'] as List).map((e) => e.toString()).toList()
          : const [],
      members: m['members'] is List
          ? (m['members'] as List)
              .whereType<Map<String, dynamic>>()
              .map(GroupMemberModel.fromJson)
              .toList()
          : const [],
      edges: m['edges'] is List
          ? (m['edges'] as List)
              .whereType<Map<String, dynamic>>()
              .map(TopologyEdgeModel.fromJson)
              .toList()
          : const [],
      pendingJoins: m['pending_joins'] is List
          ? (m['pending_joins'] as List)
              .whereType<Map<String, dynamic>>()
              .map((j) => PendingJoinModel.fromJson(j, gName))
              .toList()
          : const [],
      directLinkCount: ((m['direct_link_count'] ?? 0) as num).toInt(),
    );
  }
}

class GroupJoinWaitInfo {
  const GroupJoinWaitInfo({
    required this.verificationCode,
    required this.groupName,
    required this.inviterName,
  });

  final String verificationCode;
  final String groupName;
  final String inviterName;
}

class AppController extends ChangeNotifier {
  SynAckFFI? _ffi;
  StreamSubscription<Map<String, dynamic>>? _sub;

  bool initialized = false;
  String? initError;

  DeviceInfo? info;
  Map<String, dynamic> config = {};
  List<Map<String, dynamic>> nearbyPeers = [];
  List<Map<String, dynamic>> trustedDevices = [];
  List<Map<String, dynamic>> history = [];
  List<GroupSnapshotModel> groups = [];
  String? selectedGroupId;
  bool joiningGroup = false;
  GroupJoinWaitInfo? joiningWaitInfo;
  bool groupSending = false;

  List<PendingJoinModel> get allPendingGroupJoins => [
        for (final g in groups) ...g.pendingJoins,
      ];

  GroupSnapshotModel? get selectedGroup {
    if (groups.isEmpty) return null;
    if (selectedGroupId != null) {
      for (final g in groups) {
        if (g.id == selectedGroupId) return g;
      }
    }
    return groups.first;
  }

  bool get hasActiveGroups => groups.any((g) => g.active);

  bool scanning = false;
  bool discoverable = false;
  bool receivingRemote = false;
  bool generatingCode = false;
  bool connectingSession = false;
  bool sending = false;
  int? listeningPort;
  String manualTarget = '';

  PairedSessionInfo? pairedSession;
  ReceiveSessionInfo? receiveInfo;
  ActiveProgress? activeProgress;
  bool isPaused = false;
  String statusMessage = '';

  // Unified pending send queue shared by desktop drag-and-drop and Android Share intent.
  List<String> pendingFiles = [];
  String pendingSource = ''; // 'drop' | 'share' | ''
  bool _sendingPendingBatch = false;

  DateTime _lastNotifUpdate = DateTime.fromMillisecondsSinceEpoch(0);
  bool _fgActive = false;

  // UI callbacks registered by the root shell to show modals/snackbars.
  void Function(VerifyPrompt prompt)? onVerifyPrompt;
  void Function(OfferPrompt prompt)? onOfferPrompt;
  void Function(String title, String message, String? suggestion)? onErrorNotice;
  void Function(String message)? onInfoNotice;
  void Function()? onPendingFilesArrived;

  String get language => (config['language'] ?? 'zh').toString();

  bool get isConnectingOrActive {
    final st = info?.state ?? 'idle';
    return connectingSession ||
        sending ||
        generatingCode ||
        (st == 'connected' && pairedSession == null) ||
        st == 'handshaking' ||
        st == 'awaiting_verify' ||
        st == 'transferring';
  }

  Future<void> initialize() async {
    try {
      String dataDir = '';
      if (Platform.isAndroid) {
        final dir = await getApplicationSupportDirectory();
        dataDir = '${dir.path}/synack';
      }
      _ffi = SynAckFFI.open();
      final res = _ffi!.init(dataDir);
      if (res['ok'] != true) {
        initError = (res['error'] ?? 'Failed to initialize SynAck core').toString();
        notifyListeners();
        return;
      }
      await _ffi!.startEventLoop();
      _sub = _ffi!.events.listen(_handleEvent);
      refreshAll();
      initialized = true;
      notifyListeners();

      if (Platform.isAndroid) {
        await AndroidNative.registerShareListener(
          onSharedFiles: (paths) {
            enqueuePendingFiles(paths, source: 'share');
          },
          onUnsupportedTextOnly: () {
            onInfoNotice?.call('握手 SynAck 仅传输文件/媒体，不支持纯文本快传');
          },
        );
      }
    } catch (e) {
      initError = e.toString();
      notifyListeners();
    }
  }

  void refreshAll() {
    if (_ffi == null) return;
    final infoRes = _ffi!.call('get_info');
    if (infoRes['ok'] == true && infoRes['data'] is Map<String, dynamic>) {
      final d = infoRes['data'] as Map<String, dynamic>;
      info = DeviceInfo.fromJson(d);
      if (d['active_session'] is Map<String, dynamic>) {
        pairedSession = PairedSessionInfo.fromJson(d['active_session'] as Map<String, dynamic>);
      } else if (d.containsKey('active_session') && d['active_session'] == null) {
        pairedSession = null;
      }
      if (d['config'] is Map<String, dynamic>) {
        config = Map<String, dynamic>.from(d['config'] as Map);
      }
    }
    final trustRes = _ffi!.call('list_trusted');
    if (trustRes['ok'] == true && trustRes['data'] is List) {
      trustedDevices = (trustRes['data'] as List).cast<Map<String, dynamic>>();
    }
    final histRes = _ffi!.call('list_history');
    if (histRes['ok'] == true && histRes['data'] is List) {
      history = (histRes['data'] as List).cast<Map<String, dynamic>>();
    }
    final grpRes = _ffi!.call('list_groups');
    if (grpRes['ok'] == true && grpRes['data'] is List) {
      _applyGroupsRaw(grpRes['data'] as List);
    }
    notifyListeners();
  }

  void _applyGroupsRaw(List<dynamic> raw) {
    groups = raw
        .whereType<Map<String, dynamic>>()
        .map(GroupSnapshotModel.fromJson)
        .toList();
    if (selectedGroupId != null && !groups.any((g) => g.id == selectedGroupId)) {
      selectedGroupId = groups.isNotEmpty ? groups.first.id : null;
    } else if (selectedGroupId == null && groups.isNotEmpty) {
      selectedGroupId = groups.first.id;
    }
  }

  void _syncForegroundService({String? title, String? text, int progress = -1, int max = 100}) {
    if (!Platform.isAndroid) return;
    final st = info?.state ?? 'idle';
    final shouldRun = discoverable ||
        receivingRemote ||
        pairedSession != null ||
        hasActiveGroups ||
        connectingSession ||
        sending ||
        groupSending ||
        st == 'connected' ||
        st == 'handshaking' ||
        st == 'awaiting_verify' ||
        st == 'transferring';

    if (!shouldRun) {
      if (_fgActive) {
        _fgActive = false;
        AndroidNative.stopForegroundService();
      }
      return;
    }

    final effTitle = title ?? (pairedSession != null ? '握手 SynAck · 已连接' : '握手 SynAck');
    final effText = text ??
        (pairedSession != null && !sending && st != 'transferring'
            ? '已与 ${pairedSession!.peerName} 保持加密连接（可双向随时互传）'
            : (statusMessage.isNotEmpty
                ? statusMessage
                : (receivingRemote
                    ? '正在等待异地连接码接入'
                    : (discoverable ? '正在等待局域网连接' : '正在传输文件'))));

    if (!_fgActive) {
      _fgActive = true;
      _lastNotifUpdate = DateTime.now();
      AndroidNative.startForegroundService(
        title: effTitle,
        text: effText,
        progress: progress,
        max: max,
      );
    } else {
      final now = DateTime.now();
      if (progress < 0 || now.difference(_lastNotifUpdate).inMilliseconds >= 500) {
        _lastNotifUpdate = now;
        AndroidNative.updateForegroundService(
          title: effTitle,
          text: effText,
          progress: progress,
          max: max,
        );
      }
    }
  }

  void _handleEvent(Map<String, dynamic> pkt) {
    final type = (pkt['type'] ?? '').toString();
    final data = pkt['data'] is Map<String, dynamic>
        ? pkt['data'] as Map<String, dynamic>
        : <String, dynamic>{};

    switch (type) {
      case 'state_changed':
        final st = (data['state'] ?? 'idle').toString();
        statusMessage = (data['message'] ?? '').toString();
        if (info != null) {
          info = DeviceInfo(
            appVersion: info!.appVersion,
            deviceId: info!.deviceId,
            deviceName: info!.deviceName,
            fingerprint: info!.fingerprint,
            state: st,
            ipv6Ready: info!.ipv6Ready,
            ipv6Summary: info!.ipv6Summary,
            saveDir: info!.saveDir,
            portable: info!.portable,
          );
        }
        if (st == 'completed' || st == 'failed' || st == 'idle' || st == 'cancelled') {
          if (st != 'transferring') {
            isPaused = false;
          }
          if (st == 'completed' || st == 'failed' || st == 'cancelled') {
            activeProgress = null;
          }
          if (st == 'failed' || st == 'cancelled' || st == 'idle') {
            sending = false;
            connectingSession = false;
          }
          refreshAll();
        } else {
          notifyListeners();
        }
        _syncForegroundService();
        break;

      case 'progress':
        final prog = ActiveProgress(
          fileName: (data['file_name'] ?? '').toString(),
          state: (data['state'] ?? 'transferring').toString(),
          percent: ((data['percent'] ?? 0) as num).toDouble(),
          speedMbps: ((data['speed_mbps'] ?? 0) as num).toDouble(),
          bytesTransferred: ((data['bytes_transferred'] ?? 0) as num).toInt(),
          totalBytes: ((data['total_bytes'] ?? 0) as num).toInt(),
          activeConns: ((data['active_conns'] ?? 1) as num).toInt(),
        );
        activeProgress = prog;
        notifyListeners();
        _syncForegroundService(
          title: '握手 SynAck · 传输中',
          text: '${prog.fileName} · ${prog.percent.toStringAsFixed(1)}% · ${prog.speedMbps.toStringAsFixed(1)} MB/s',
          progress: prog.percent.round().clamp(0, 100),
          max: 100,
        );
        break;

      case 'peer_list':
        if (data['peers'] is List) {
          nearbyPeers = (data['peers'] as List).cast<Map<String, dynamic>>();
        }
        if (data['done'] == true) {
          scanning = false;
        }
        notifyListeners();
        break;

      case 'receive_listening':
        listeningPort = ((data['tcp_port'] ?? 0) as num).toInt();
        if (data['remote'] == true) {
          statusMessage = '端口 $listeningPort 已监听，正在检测公网地址并生成连接码...';
        }
        notifyListeners();
        _syncForegroundService();
        break;

      case 'receive_ready':
        generatingCode = false;
        receiveInfo = ReceiveSessionInfo(
          tcpPort: ((data['tcp_port'] ?? 0) as num).toInt(),
          discoverable: data['discoverable'] == true,
          remote: data['remote'] == true,
          base32Code: (data['base32_code'] ?? '').toString(),
          shortCode12: (data['short_code_12'] ?? '').toString(),
          candidateCount: ((data['candidate_count'] ?? 0) as num).toInt(),
          ipv6Count: ((data['ipv6_count'] ?? 0) as num).toInt(),
          nat: (data['nat'] ?? '').toString(),
          codeError: (data['code_error'] ?? '').toString(),
          rendezvousEnabled: data['rendezvous_enabled'] == true,
        );
        notifyListeners();
        _syncForegroundService(
          text: receiveInfo!.remote
              ? '等待连接码接入（端口 ${receiveInfo!.tcpPort}）'
              : '可被发现已开启（端口 ${receiveInfo!.tcpPort}）',
        );
        break;

      case 'receive_completed':
        final historyId = (data['history_id'] ?? '').toString();
        final fileName = (data['file_name'] ?? '').toString();
        final rawFiles = data['files'] is List ? (data['files'] as List) : const [];
        if (Platform.isAndroid && rawFiles.isNotEmpty) {
          _exportReceivedFilesToPublicDownloads(historyId, fileName, rawFiles);
        } else {
          refreshAll();
          if (fileName.isNotEmpty) {
            onInfoNotice?.call('已接收完成：$fileName');
          }
        }
        break;

      case 'verify_request':
        onVerifyPrompt?.call(VerifyPrompt(
          requestId: (data['request_id'] ?? '').toString(),
          peerName: (data['peer_name'] ?? '').toString(),
          peerFingerprint: (data['peer_fingerprint'] ?? '').toString(),
          remoteAddr: (data['remote_addr'] ?? '').toString(),
          verificationCode: (data['verification_code'] ?? '').toString(),
          isLan: data['is_lan'] == true,
          keyChanged: data['key_changed'] == true,
        ));
        break;

      case 'offer_request':
        onOfferPrompt?.call(OfferPrompt(
          requestId: (data['request_id'] ?? '').toString(),
          peerName: (data['peer_name'] ?? '').toString(),
          fileCount: ((data['file_count'] ?? 1) as num).toInt(),
          firstFile: (data['first_file'] ?? '').toString(),
          totalSize: ((data['total_size'] ?? 0) as num).toInt(),
        ));
        break;

      case 'session_changed':
        final rawSess = data['session'];
        final msg = (data['message'] ?? '').toString();
        if (rawSess is Map<String, dynamic>) {
          pairedSession = PairedSessionInfo.fromJson(rawSess);
          connectingSession = false;
          if (msg.isNotEmpty) {
            onInfoNotice?.call(msg);
          }
        } else {
          final hadSession = pairedSession != null;
          pairedSession = null;
          connectingSession = false;
          sending = false;
          activeProgress = null;
          if (hadSession && msg.isNotEmpty) {
            onInfoNotice?.call(msg);
          }
        }
        notifyListeners();
        _syncForegroundService();
        break;

      case 'connect_done':
        connectingSession = false;
        if (data['ok'] == true) {
          if (data['session'] is Map<String, dynamic>) {
            pairedSession = PairedSessionInfo.fromJson(data['session'] as Map<String, dynamic>);
          }
        } else if (data['error'] is Map<String, dynamic>) {
          final err = data['error'] as Map<String, dynamic>;
          final code = (err['code'] ?? '').toString();
          onErrorNotice?.call(
            code.isEmpty ? '建立连接失败' : '建立连接失败 ($code)',
            (err['message'] ?? '未知错误').toString(),
            err['suggestion']?.toString(),
          );
        }
        refreshAll();
        _syncForegroundService();
        break;

      case 'send_done':
        sending = false;
        activeProgress = null;
        final wasPending = _sendingPendingBatch;
        _sendingPendingBatch = false;
        if (data['ok'] == true) {
          if (wasPending) {
            clearPendingFiles();
          }
          onInfoNotice?.call((data['message'] ?? '传输完成').toString());
        } else if (data['error'] is Map<String, dynamic>) {
          final err = data['error'] as Map<String, dynamic>;
          final code = (err['code'] ?? '').toString();
          onErrorNotice?.call(
            code.isEmpty ? '发送失败' : '发送失败 ($code)',
            (err['message'] ?? '未知错误').toString(),
            err['suggestion']?.toString(),
          );
        }
        refreshAll();
        _syncForegroundService();
        break;

      case 'group_changed':
        if (data['groups'] is List) {
          _applyGroupsRaw(data['groups'] as List);
        } else {
          final grpRes = _ffi?.call('list_groups');
          if (grpRes != null && grpRes['ok'] == true && grpRes['data'] is List) {
            _applyGroupsRaw(grpRes['data'] as List);
          }
        }
        notifyListeners();
        _syncForegroundService();
        break;

      case 'group_join_code':
        joiningGroup = true;
        joiningWaitInfo = GroupJoinWaitInfo(
          verificationCode: (data['verification_code'] ?? '').toString(),
          groupName: (data['group_name'] ?? '').toString(),
          inviterName: (data['inviter_name'] ?? '').toString(),
        );
        notifyListeners();
        break;

      case 'group_join_result':
        joiningGroup = false;
        joiningWaitInfo = null;
        if (data['ok'] == true) {
          if (data['groups'] is List) {
            _applyGroupsRaw(data['groups'] as List);
          }
          if (data['group'] is Map<String, dynamic>) {
            final g = GroupSnapshotModel.fromJson(data['group'] as Map<String, dynamic>);
            selectedGroupId = g.id;
            onInfoNotice?.call('已成功加入群组「${g.name}」');
          } else {
            onInfoNotice?.call('已成功加入群组');
          }
        } else {
          onErrorNotice?.call(
            '加入群组失败',
            (data['error'] ?? '入群申请未通过或超时').toString(),
            null,
          );
        }
        notifyListeners();
        _syncForegroundService();
        break;

      case 'group_send_result':
        groupSending = false;
        activeProgress = null;
        final wasPendingGroup = _sendingPendingBatch;
        _sendingPendingBatch = false;
        if (data['ok'] == true && data['results'] is List) {
          final list = (data['results'] as List).whereType<Map<String, dynamic>>().toList();
          final okCnt = list.where((r) => r['success'] == true).length;
          final failList = list.where((r) => r['success'] != true).toList();
          if (okCnt > 0 && wasPendingGroup) {
            clearPendingFiles();
          }
          if (failList.isEmpty) {
            onInfoNotice?.call('群组发送完成：全部 $okCnt 台设备已接收');
          } else {
            final errSummary = failList.map((r) => '${r['peer_name']}: ${r['error']}').join('\n');
            onErrorNotice?.call(
              '群组发送部分完成（成功 $okCnt / ${list.length}）',
              errSummary,
              null,
            );
          }
        } else if (data['ok'] != true) {
          onErrorNotice?.call('群组发送失败', (data['error'] ?? '未知错误').toString(), null);
        }
        refreshAll();
        _syncForegroundService();
        break;

      case 'error':
        generatingCode = false;
        final code = (data['code'] ?? '').toString();
        onErrorNotice?.call(
          code.isEmpty ? '操作失败' : '操作失败 ($code)',
          (data['message'] ?? '未知错误').toString(),
          data['suggestion']?.toString(),
        );
        notifyListeners();
        _syncForegroundService();
        break;
    }
  }

  Future<void> _exportReceivedFilesToPublicDownloads(
    String historyId,
    String fileName,
    List<dynamic> rawFiles,
  ) async {
    String firstDisplayPath = '';
    String firstContentUri = '';
    int exportedCount = 0;

    for (final item in rawFiles) {
      if (item is! Map) continue;
      final savedPath = (item['saved_path'] ?? '').toString();
      final relPath = (item['rel_path'] ?? '').toString();
      if (savedPath.isEmpty) continue;

      final normRel = relPath.replaceAll('\\', '/').replaceAll(RegExp(r'^/+'), '');
      final parts = normRel.split('/').where((s) => s.isNotEmpty).toList();
      final displayName = parts.isNotEmpty ? parts.last : savedPath.split(RegExp(r'[/\\]')).last;
      final subDir = parts.length > 1 ? parts.sublist(0, parts.length - 1).join('/') : '';
      final relDir = subDir.isEmpty ? 'Download/SynAck' : 'Download/SynAck/$subDir';

      try {
        final exp = await AndroidNative.exportToDownloads(
          srcPath: savedPath,
          displayName: displayName,
          relDir: relDir,
          deleteSource: true,
        );
        exportedCount++;
        if (firstDisplayPath.isEmpty) {
          firstDisplayPath = exp.displayPath;
          firstContentUri = exp.contentUri;
        }
      } catch (_) {
        // Keep local private copy if MediaStore export fails on a specific file.
      }
    }

    if (historyId.isNotEmpty && (firstDisplayPath.isNotEmpty || firstContentUri.isNotEmpty)) {
      _ffi?.call('update_history_location', {
        'id': historyId,
        'local_path': firstDisplayPath,
        'content_uri': firstContentUri,
      });
    }
    refreshAll();

    if (exportedCount > 0) {
      final label = fileName.isNotEmpty ? fileName : '$exportedCount 个文件';
      onInfoNotice?.call('已保存到手机「Download/SynAck」：$label');
    }
  }

  /// Migrates a legacy Android private-storage received file into public
  /// Download/SynAck so the user can open it via Android's native Intent.
  Future<AndroidExportResult?> migrateHistoryFileToDownloads(
    String id,
    String localPath,
    String fileName,
  ) async {
    if (!Platform.isAndroid || localPath.isEmpty) return null;
    final f = File(localPath);
    if (!await f.exists()) return null;
    final exp = await AndroidNative.exportToDownloads(
      srcPath: localPath,
      displayName: fileName.isNotEmpty ? fileName : localPath.split('/').last,
      relDir: 'Download/SynAck',
      deleteSource: true,
    );
    if (id.isNotEmpty) {
      _ffi?.call('update_history_location', {
        'id': id,
        'local_path': exp.displayPath,
        'content_uri': exp.contentUri,
      });
      refreshAll();
    }
    return exp;
  }

  void setDiscoverable(bool on) {
    if (_ffi == null) return;
    discoverable = on;
    receivingRemote = false;
    generatingCode = false;
    if (!on) {
      _ffi!.call('stop_receive');
      receiveInfo = null;
      listeningPort = null;
      notifyListeners();
      _syncForegroundService();
      return;
    }
    _ffi!.call('start_receive', {'discoverable': true, 'remote': false});
    notifyListeners();
    _syncForegroundService(text: '正在开启局域网可被发现...');
  }

  void startRemoteReceive() {
    if (_ffi == null) return;
    discoverable = false;
    receivingRemote = true;
    generatingCode = true;
    receiveInfo = null;
    listeningPort = null;
    statusMessage = '正在检测网络并生成异地连接码...';
    _ffi!.call('start_receive', {'discoverable': false, 'remote': true});
    notifyListeners();
    _syncForegroundService(text: '正在生成异地连接码并等待接入...');
  }

  void stopReceive() {
    if (_ffi == null) return;
    discoverable = false;
    receivingRemote = false;
    generatingCode = false;
    receiveInfo = null;
    listeningPort = null;
    _ffi!.call('stop_receive');
    notifyListeners();
    _syncForegroundService();
  }

  void scanLAN() {
    if (_ffi == null || scanning) return;
    scanning = true;
    notifyListeners();
    _ffi!.call('scan_lan', {'duration_ms': 3000});
  }

  void connectSession(String target, {bool bypassStun = false}) {
    if (_ffi == null) return;
    connectingSession = true;
    statusMessage = '正在解析目标并建立持久加密连接...';
    notifyListeners();
    _syncForegroundService(text: '正在建立持久加密连接...');

    final res = _ffi!.call('connect_session', {
      'target': target,
      'bypass_stun': bypassStun,
    });
    if (res['ok'] != true) {
      connectingSession = false;
      statusMessage = '';
      notifyListeners();
      _syncForegroundService();
      onErrorNotice?.call(
        '建立连接失败',
        (res['error'] ?? '').toString(),
        res['suggestion']?.toString(),
      );
    }
  }

  void disconnectSession() {
    if (_ffi == null) return;
    _ffi!.call('disconnect_session');
    pairedSession = null;
    connectingSession = false;
    notifyListeners();
    _syncForegroundService();
  }

  void enqueuePendingFiles(List<String> paths, {required String source}) {
    final cleaned = <String>[];
    final seen = <String>{...pendingFiles};
    for (final raw in paths) {
      final p = raw.trim();
      if (p.isEmpty || seen.contains(p)) continue;
      seen.add(p);
      cleaned.add(p);
    }
    if (cleaned.isEmpty) return;
    pendingFiles = [...pendingFiles, ...cleaned];
    pendingSource = source;
    notifyListeners();
    onPendingFilesArrived?.call();
    final label = source == 'share' ? '已接收来自系统分享的' : '已加入待发送队列：';
    onInfoNotice?.call('$label ${cleaned.length} 个文件/文件夹');
  }

  void clearPendingFiles() {
    final hadShare = pendingSource == 'share';
    pendingFiles = [];
    pendingSource = '';
    _sendingPendingBatch = false;
    notifyListeners();
    if (hadShare && Platform.isAndroid) {
      AndroidNative.clearSharedInbox();
    }
  }

  void sendPendingInSession() {
    if (pendingFiles.isEmpty || pairedSession == null) return;
    _sendingPendingBatch = true;
    sendInSession(List<String>.from(pendingFiles));
  }

  void sendPendingQuick(String target, {bool bypassStun = false}) {
    if (pendingFiles.isEmpty || target.trim().isEmpty) return;
    _sendingPendingBatch = true;
    sendPaths(target.trim(), List<String>.from(pendingFiles), bypassStun: bypassStun);
  }

  void sendPendingToGroup(String groupId, {List<String> targetIds = const [], bool broadcastAll = false}) {
    if (pendingFiles.isEmpty || groupId.isEmpty) return;
    _sendingPendingBatch = true;
    sendGroupPaths(groupId, List<String>.from(pendingFiles), targetIds: targetIds, broadcastAll: broadcastAll);
  }

  void selectGroup(String groupId) {
    selectedGroupId = groupId;
    notifyListeners();
  }

  GroupSnapshotModel? createGroup(String name, String mode) {
    if (_ffi == null) return null;
    final res = _ffi!.call('create_group', {'name': name, 'mode': mode});
    if (res['ok'] == true && res['data'] is Map<String, dynamic>) {
      final snap = GroupSnapshotModel.fromJson(res['data'] as Map<String, dynamic>);
      selectedGroupId = snap.id;
      refreshAll();
      _syncForegroundService();
      return snap;
    }
    onErrorNotice?.call('创建群组失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    return null;
  }

  void startGroup(String groupId) {
    if (_ffi == null) return;
    final res = _ffi!.call('start_group', {'group_id': groupId});
    if (res['ok'] == true) {
      selectedGroupId = groupId;
      refreshAll();
      _syncForegroundService();
      return;
    }
    onErrorNotice?.call('群组上线失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
  }

  void stopGroup(String groupId) {
    if (_ffi == null) return;
    final res = _ffi!.call('stop_group', {'group_id': groupId});
    if (res['ok'] == true) {
      refreshAll();
      _syncForegroundService();
    }
  }

  void leaveGroup(String groupId) {
    if (_ffi == null) return;
    final res = _ffi!.call('leave_group', {'group_id': groupId});
    if (res['ok'] == true) {
      refreshAll();
      _syncForegroundService();
      onInfoNotice?.call('已退出群组');
    } else {
      onErrorNotice?.call('退出群组失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    }
  }

  String? buildGroupInvite(String groupId) {
    if (_ffi == null) return null;
    final res = _ffi!.call('build_group_invite', {'group_id': groupId});
    if (res['ok'] == true && res['data'] is Map<String, dynamic>) {
      return (res['data'] as Map<String, dynamic>)['invite_code']?.toString();
    }
    onErrorNotice?.call('生成邀请码失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    return null;
  }

  void joinGroupWithInvite(String inviteCode) {
    if (_ffi == null) return;
    joiningGroup = true;
    joiningWaitInfo = null;
    notifyListeners();
    final res = _ffi!.call('join_group', {'invite_code': inviteCode.trim()});
    if (res['ok'] != true) {
      joiningGroup = false;
      notifyListeners();
      onErrorNotice?.call('发起入群申请失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    }
  }

  void resolveGroupJoin(String groupId, String requestId, {required bool approve, String reason = ''}) {
    if (_ffi == null) return;
    final res = _ffi!.call('resolve_group_join', {
      'group_id': groupId,
      'request_id': requestId,
      'approve': approve,
      'reason': reason,
    });
    if (res['ok'] == true) {
      refreshAll();
      onInfoNotice?.call(approve ? '已同意新设备入群，全群已自动同步' : '已拒绝该入群申请');
    } else {
      onErrorNotice?.call('处理入群申请失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    }
  }

  void sendGroupPaths(
    String groupId,
    List<String> paths, {
    List<String> targetIds = const [],
    bool broadcastAll = false,
  }) {
    if (_ffi == null || paths.isEmpty) return;
    groupSending = true;
    statusMessage = broadcastAll
        ? '正在向群内所有在线成员发送文件...'
        : '正在向已选 ${targetIds.length} 台群成员发送文件...';
    notifyListeners();
    _syncForegroundService(text: statusMessage);

    final res = _ffi!.call('send_group_paths', {
      'group_id': groupId,
      'paths': paths,
      'target_ids': targetIds,
      'broadcast_all': broadcastAll,
    });
    if (res['ok'] != true) {
      groupSending = false;
      statusMessage = '';
      notifyListeners();
      _syncForegroundService();
      onErrorNotice?.call('群组发送失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    }
  }

  void sendInSession(List<String> paths) {
    if (_ffi == null) return;
    sending = true;
    statusMessage = '正在通过持久连接发送文件...';
    notifyListeners();
    _syncForegroundService(text: '正在发送文件...');

    final res = _ffi!.call('send_in_session', {
      'paths': paths,
    });
    if (res['ok'] != true) {
      sending = false;
      statusMessage = '';
      notifyListeners();
      _syncForegroundService();
      onErrorNotice?.call(
        '发送失败',
        (res['error'] ?? '').toString(),
        res['suggestion']?.toString(),
      );
    }
  }

  void sendPaths(String target, List<String> paths, {bool bypassStun = false}) {
    if (_ffi == null) return;
    sending = true;
    statusMessage = '正在解析目标并建立加密连接...';
    notifyListeners();
    _syncForegroundService(text: '正在建立加密连接并发送文件...');

    final res = _ffi!.call('send_paths', {
      'target': target,
      'paths': paths,
      'bypass_stun': bypassStun,
    });
    if (res['ok'] != true) {
      sending = false;
      statusMessage = '';
      notifyListeners();
      _syncForegroundService();
      onErrorNotice?.call(
        '发送失败',
        (res['error'] ?? '').toString(),
        res['suggestion']?.toString(),
      );
    }
  }

  void togglePause() {
    if (_ffi == null) return;
    final cmd = isPaused ? 'resume_transfer' : 'pause_transfer';
    final res = _ffi!.call(cmd);
    if (res['ok'] == true && res['data'] is Map) {
      isPaused = (res['data'] as Map)['paused'] == true;
      notifyListeners();
    }
  }

  void cancelTransfer() {
    final res = _ffi?.call('cancel_transfer');
    final stillActive = res != null && res['data'] is Map && (res['data'] as Map)['active'] == true;
    if (!stillActive) {
      sending = false;
      connectingSession = false;
      activeProgress = null;
      statusMessage = '';
      notifyListeners();
      _syncForegroundService();
      return;
    }
    if (sending || connectingSession) {
      statusMessage = '正在取消...';
      notifyListeners();
    }
  }

  /// Writes non-sensitive UI diagnostics (Flutter errors, picker failures) into
  /// Go's structured synack.log so UI-layer freezes/exceptions appear in diagnostic zips.
  void logUI(String level, String message, [Map<String, dynamic>? fields]) {
    if (_ffi == null || message.trim().isEmpty) return;
    try {
      _ffi!.call('log_ui', {
        'level': level,
        'message': message,
        if (fields != null) 'fields': fields,
      });
    } catch (_) {}
  }

  void respondVerify(String requestId, bool accepted) {
    _ffi?.call('respond_verify', {'request_id': requestId, 'accepted': accepted});
  }

  void respondOffer(String requestId, bool accepted) {
    _ffi?.call('respond_offer', {'request_id': requestId, 'accepted': accepted});
  }

  void renameTrusted(String deviceId, String newName) {
    final res = _ffi?.call('rename_trusted', {'device_id': deviceId, 'name': newName});
    if (res != null && res['ok'] == true) {
      refreshAll();
    }
  }

  void removeTrusted(String deviceId) {
    final res = _ffi?.call('remove_trusted', {'device_id': deviceId});
    if (res != null && res['ok'] == true) {
      refreshAll();
    }
  }

  void removeHistory(String id) {
    final res = _ffi?.call('remove_history', {'id': id});
    if (res != null && res['ok'] == true) {
      refreshAll();
    }
  }

  void clearHistory() {
    final res = _ffi?.call('clear_history');
    if (res != null && res['ok'] == true) {
      refreshAll();
    }
  }

  bool saveConfig(Map<String, dynamic> updated) {
    final res = _ffi?.call('save_config', updated);
    if (res != null && res['ok'] == true) {
      refreshAll();
      return true;
    }
    if (res != null) {
      onErrorNotice?.call('保存失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    }
    return false;
  }

  /// Exports a diagnostic zip bundle (never contains keys or file contents).
  /// On Android, automatically streams the zip into public Download/SynAck via
  /// MediaStore and deletes the inaccessible private copy.
  Future<String?> exportDiagnostics() async {
    final res = _ffi?.call('export_diagnostics');
    if (res == null || res['ok'] != true || res['data'] is! Map) {
      onErrorNotice?.call(
        '导出诊断包失败',
        (res?['error'] ?? '无法生成诊断包').toString(),
        res?['suggestion']?.toString(),
      );
      return null;
    }
    final rawPath = (res['data'] as Map)['path']?.toString() ?? '';
    if (rawPath.isEmpty) return null;

    if (Platform.isAndroid) {
      try {
        final fileName = rawPath.split(RegExp(r'[/\\]')).last;
        final exported = await AndroidNative.exportToDownloads(
          srcPath: rawPath,
          displayName: fileName,
          relDir: 'Download/SynAck',
          mimeType: 'application/zip',
          deleteSource: true,
        );
        return exported.displayPath;
      } catch (e) {
        onErrorNotice?.call(
          '导出诊断包到下载目录失败',
          e.toString(),
          '请检查手机剩余存储空间后重试',
        );
        return null;
      }
    }
    return rawPath;
  }

  void markRepro() {
    _ffi?.call('mark_repro', {'note': 'Flutter UI user repro marker'});
  }

  Map<String, dynamic>? checkUpdate() {
    final res = _ffi?.call('check_update');
    if (res != null && res['ok'] == true && res['data'] is Map<String, dynamic>) {
      return res['data'] as Map<String, dynamic>;
    }
    if (res != null) {
      onErrorNotice?.call('检查更新失败', (res['error'] ?? '').toString(), res['suggestion']?.toString());
    }
    return null;
  }

  @override
  void dispose() {
    if (_fgActive) {
      _fgActive = false;
      AndroidNative.stopForegroundService();
    }
    _sub?.cancel();
    _ffi?.dispose();
    super.dispose();
  }
}

String formatBytes(int bytes) {
  const kb = 1024;
  const mb = 1024 * kb;
  const gb = 1024 * mb;
  if (bytes >= gb) return '${(bytes / gb).toStringAsFixed(2)} GB';
  if (bytes >= mb) return '${(bytes / mb).toStringAsFixed(2)} MB';
  if (bytes >= kb) return '${(bytes / kb).toStringAsFixed(1)} KB';
  return '$bytes B';
}
