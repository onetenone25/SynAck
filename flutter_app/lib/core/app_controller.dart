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
        appVersion: (m['app_version'] ?? '0.3.6').toString(),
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
    notifyListeners();
  }

  void _syncForegroundService({String? title, String? text, int progress = -1, int max = 100}) {
    if (!Platform.isAndroid) return;
    final st = info?.state ?? 'idle';
    final shouldRun = discoverable ||
        receivingRemote ||
        pairedSession != null ||
        connectingSession ||
        sending ||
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
    _ffi?.call('cancel_transfer');
    if (sending || connectingSession) {
      statusMessage = '正在取消...';
      notifyListeners();
    }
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
