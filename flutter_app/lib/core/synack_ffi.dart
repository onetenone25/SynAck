import 'dart:async';
import 'dart:convert';
import 'dart:ffi';
import 'dart:io';
import 'dart:isolate';

import 'package:ffi/ffi.dart';

typedef _InitNative = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _InitDart = Pointer<Utf8> Function(Pointer<Utf8>);

typedef _CallNative = Pointer<Utf8> Function(Pointer<Utf8>);
typedef _CallDart = Pointer<Utf8> Function(Pointer<Utf8>);

typedef _PollNative = Pointer<Utf8> Function(Int32);
typedef _PollDart = Pointer<Utf8> Function(int);

typedef _ShutdownNative = Void Function();
typedef _ShutdownDart = void Function();

typedef _FreeNative = Void Function(Pointer<Utf8>);
typedef _FreeDart = void Function(Pointer<Utf8>);

/// Thin dart:ffi wrapper around Go's cmd/synack-core shared library.
class SynAckFFI {
  SynAckFFI._(DynamicLibrary lib)
      : _init = lib.lookupFunction<_InitNative, _InitDart>('SynAckInit'),
        _call = lib.lookupFunction<_CallNative, _CallDart>('SynAckCall'),
        _shutdown = lib.lookupFunction<_ShutdownNative, _ShutdownDart>('SynAckShutdown'),
        _free = lib.lookupFunction<_FreeNative, _FreeDart>('SynAckFree');

  final _InitDart _init;
  final _CallDart _call;
  final _ShutdownDart _shutdown;
  final _FreeDart _free;

  Isolate? _pollIsolate;
  ReceivePort? _receivePort;
  final _eventController = StreamController<Map<String, dynamic>>.broadcast();

  Stream<Map<String, dynamic>> get events => _eventController.stream;

  static DynamicLibrary _openLibrary() {
    if (Platform.isWindows) {
      final exeDir = File(Platform.resolvedExecutable).parent.path;
      final candidates = [
        '$exeDir\\synack_core.dll',
        'synack_core.dll',
        '..\\build\\core\\windows\\synack_core.dll',
      ];
      for (final p in candidates) {
        if (File(p).existsSync()) {
          return DynamicLibrary.open(p);
        }
      }
      return DynamicLibrary.open('synack_core.dll');
    }
    if (Platform.isAndroid || Platform.isLinux) {
      return DynamicLibrary.open('libsynack_core.so');
    }
    throw UnsupportedError('Unsupported platform: ${Platform.operatingSystem}');
  }

  static SynAckFFI open() => SynAckFFI._(_openLibrary());

  Map<String, dynamic> init(String dataDir) {
    final ptr = dataDir.toNativeUtf8();
    try {
      final resPtr = _init(ptr);
      final raw = resPtr.toDartString();
      _free(resPtr);
      return jsonDecode(raw) as Map<String, dynamic>;
    } finally {
      calloc.free(ptr);
    }
  }

  Map<String, dynamic> call(String cmd, [Map<String, dynamic>? args]) {
    final payload = jsonEncode({
      'cmd': cmd,
      if (args != null) 'args': args,
    });
    final ptr = payload.toNativeUtf8();
    try {
      final resPtr = _call(ptr);
      final raw = resPtr.toDartString();
      _free(resPtr);
      return jsonDecode(raw) as Map<String, dynamic>;
    } finally {
      calloc.free(ptr);
    }
  }

  Future<void> startEventLoop() async {
    if (_pollIsolate != null) return;
    _receivePort = ReceivePort();
    _receivePort!.listen((msg) {
      if (msg is String && msg.isNotEmpty) {
        try {
          final decoded = jsonDecode(msg) as Map<String, dynamic>;
          _eventController.add(decoded);
        } catch (_) {}
      }
    });
    _pollIsolate = await Isolate.spawn(_eventPollWorker, _receivePort!.sendPort);
  }

  static void _eventPollWorker(SendPort sendPort) {
    final lib = _openLibrary();
    final poll = lib.lookupFunction<_PollNative, _PollDart>('SynAckPollEvent');
    final free = lib.lookupFunction<_FreeNative, _FreeDart>('SynAckFree');
    while (true) {
      final resPtr = poll(250);
      final raw = resPtr.toDartString();
      free(resPtr);
      if (raw.isNotEmpty) {
        sendPort.send(raw);
      }
    }
  }

  void dispose() {
    _pollIsolate?.kill(priority: Isolate.immediate);
    _pollIsolate = null;
    _receivePort?.close();
    _receivePort = null;
    _shutdown();
    _eventController.close();
  }
}
