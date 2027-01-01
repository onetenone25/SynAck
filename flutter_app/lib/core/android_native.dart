import 'dart:io';

import 'package:flutter/services.dart';

class AndroidExportResult {
  const AndroidExportResult({
    required this.displayPath,
    required this.contentUri,
  });

  final String displayPath;
  final String contentUri;
}

/// Bridge to Android Kotlin native capabilities (MediaStore Downloads export,
/// system ACTION_VIEW / VIEW_DOWNLOADS intents, and transfer ForegroundService).
/// Safely no-ops on non-Android platforms.
class AndroidNative {
  static const MethodChannel _ch = MethodChannel('org.synack.transfer/native');

  static String guessMimeType(String fileName) {
    final lower = fileName.toLowerCase();
    final dot = lower.lastIndexOf('.');
    final ext = dot >= 0 ? lower.substring(dot) : '';
    switch (ext) {
      case '.jpg':
      case '.jpeg':
        return 'image/jpeg';
      case '.png':
        return 'image/png';
      case '.webp':
        return 'image/webp';
      case '.gif':
        return 'image/gif';
      case '.mp4':
        return 'video/mp4';
      case '.mkv':
        return 'video/x-matroska';
      case '.mov':
        return 'video/quicktime';
      case '.mp3':
        return 'audio/mpeg';
      case '.wav':
        return 'audio/wav';
      case '.flac':
        return 'audio/flac';
      case '.pdf':
        return 'application/pdf';
      case '.txt':
      case '.log':
      case '.md':
      case '.json':
      case '.csv':
        return 'text/plain';
      case '.zip':
        return 'application/zip';
      case '.apk':
        return 'application/vnd.android.package-archive';
      default:
        return 'application/octet-stream';
    }
  }

  /// Streams a file from Android app-private storage into public Download/SynAck
  /// via MediaStore.Downloads (API 29+, zero runtime storage permission required).
  static Future<AndroidExportResult> exportToDownloads({
    required String srcPath,
    String? displayName,
    String relDir = 'Download/SynAck',
    String? mimeType,
    bool deleteSource = true,
  }) async {
    if (!Platform.isAndroid) {
      return AndroidExportResult(displayPath: srcPath, contentUri: '');
    }
    final name = (displayName != null && displayName.isNotEmpty)
        ? displayName
        : srcPath.split(RegExp(r'[/\\]')).last;
    final res = await _ch.invokeMapMethod<String, dynamic>('exportToDownloads', {
      'srcPath': srcPath,
      'displayName': name,
      'relDir': relDir,
      'mimeType': mimeType ?? guessMimeType(name),
      'deleteSource': deleteSource,
    });
    return AndroidExportResult(
      displayPath: (res?['displayPath'] ?? srcPath).toString(),
      contentUri: (res?['contentUri'] ?? '').toString(),
    );
  }

  static Future<void> openContentUri(String uri, String fileName) async {
    if (!Platform.isAndroid) return;
    await _ch.invokeMethod<void>('openContentUri', {
      'uri': uri,
      'mimeType': guessMimeType(fileName),
    });
  }

  static Future<void> openDownloadsFolder() async {
    if (!Platform.isAndroid) return;
    await _ch.invokeMethod<void>('openDownloadsFolder');
  }

  static Future<void> startForegroundService({
    required String title,
    required String text,
    int progress = -1,
    int max = 100,
  }) async {
    if (!Platform.isAndroid) return;
    try {
      await _ch.invokeMethod<void>('startForegroundService', {
        'title': title,
        'text': text,
        'progress': progress,
        'max': max,
      });
    } catch (_) {}
  }

  static Future<void> updateForegroundService({
    required String title,
    required String text,
    int progress = -1,
    int max = 100,
  }) async {
    if (!Platform.isAndroid) return;
    try {
      await _ch.invokeMethod<void>('updateForegroundService', {
        'title': title,
        'text': text,
        'progress': progress,
        'max': max,
      });
    } catch (_) {}
  }

  static Future<void> stopForegroundService() async {
    if (!Platform.isAndroid) return;
    try {
      await _ch.invokeMethod<void>('stopForegroundService');
    } catch (_) {}
  }

  /// Registers callbacks for incoming Android system Share intents (ACTION_SEND /
  /// ACTION_SEND_MULTIPLE) and drains any files queued during cold start.
  static Future<void> registerShareListener({
    required void Function(List<String> paths) onSharedFiles,
    required void Function() onUnsupportedTextOnly,
  }) async {
    if (!Platform.isAndroid) return;
    _ch.setMethodCallHandler((call) async {
      if (call.method == 'onSharedFiles') {
        final args = call.arguments;
        if (args is Map && args['paths'] is List) {
          final paths = (args['paths'] as List)
              .map((e) => e.toString())
              .where((e) => e.isNotEmpty)
              .toList();
          if (paths.isNotEmpty) {
            onSharedFiles(paths);
          }
        }
      } else if (call.method == 'onSharedTextUnsupported') {
        onUnsupportedTextOnly();
      }
    });

    try {
      final res = await _ch.invokeMapMethod<String, dynamic>('consumePendingSharedFiles');
      if (res != null) {
        final rawPaths = res['paths'];
        if (rawPaths is List) {
          final paths = rawPaths
              .map((e) => e.toString())
              .where((e) => e.isNotEmpty)
              .toList();
          if (paths.isNotEmpty) {
            onSharedFiles(paths);
          }
        }
        if (res['textOnly'] == true) {
          onUnsupportedTextOnly();
        }
      }
    } catch (_) {}
  }

  /// Deletes temporary copies under cacheDir/shared_inbox after sending or clearing.
  static Future<void> clearSharedInbox() async {
    if (!Platform.isAndroid) return;
    try {
      await _ch.invokeMethod<void>('clearSharedInbox');
    } catch (_) {}
  }
}
