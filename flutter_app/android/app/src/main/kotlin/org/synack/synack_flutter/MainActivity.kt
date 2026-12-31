package org.synack.synack_flutter

import android.Manifest
import android.app.DownloadManager
import android.content.ContentValues
import android.content.Intent
import android.content.pm.PackageManager
import android.media.MediaScannerConnection
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.MediaStore
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.io.FileInputStream
import java.io.FileOutputStream

class MainActivity : FlutterActivity() {

    companion object {
        private const val CHANNEL = "org.synack.transfer/native"
        private const val REQ_POST_NOTIFICATIONS = 49153
    }

    private var notifPermissionAsked = false

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler { call, result ->
                when (call.method) {
                    "exportToDownloads" -> {
                        val srcPath = call.argument<String>("srcPath") ?: ""
                        val displayName = call.argument<String>("displayName") ?: ""
                        val relDir = call.argument<String>("relDir") ?: "Download/SynAck"
                        val mimeType = call.argument<String>("mimeType") ?: "application/octet-stream"
                        val deleteSource = call.argument<Boolean>("deleteSource") ?: true
                        if (srcPath.isBlank()) {
                            result.error("INVALID_ARG", "srcPath is required", null)
                            return@setMethodCallHandler
                        }
                        Thread {
                            try {
                                val exported = exportFileToPublicDownloads(
                                    srcPath = srcPath,
                                    displayName = displayName,
                                    relDir = relDir,
                                    mimeType = mimeType,
                                    deleteSource = deleteSource
                                )
                                runOnUiThread { result.success(exported) }
                            } catch (e: Throwable) {
                                runOnUiThread {
                                    result.error("EXPORT_FAILED", e.message ?: e.toString(), null)
                                }
                            }
                        }.start()
                    }

                    "openContentUri" -> {
                        val uriStr = call.argument<String>("uri") ?: ""
                        val mimeType = call.argument<String>("mimeType") ?: "*/*"
                        try {
                            openContentUri(uriStr, mimeType)
                            result.success(true)
                        } catch (e: Throwable) {
                            result.error("OPEN_FAILED", e.message ?: e.toString(), null)
                        }
                    }

                    "openDownloadsFolder" -> {
                        try {
                            openDownloadsFolder()
                            result.success(true)
                        } catch (e: Throwable) {
                            result.error("OPEN_DIR_FAILED", e.message ?: e.toString(), null)
                        }
                    }

                    "startForegroundService" -> {
                        val title = call.argument<String>("title") ?: "握手 SynAck"
                        val text = call.argument<String>("text") ?: "正在等待连接或传输文件"
                        val progress = call.argument<Int>("progress") ?: -1
                        val max = call.argument<Int>("max") ?: 100
                        maybeRequestNotificationPermission()
                        sendForegroundIntent(TransferForegroundService.ACTION_START, title, text, progress, max)
                        result.success(true)
                    }

                    "updateForegroundService" -> {
                        val title = call.argument<String>("title") ?: "握手 SynAck"
                        val text = call.argument<String>("text") ?: "正在传输文件"
                        val progress = call.argument<Int>("progress") ?: -1
                        val max = call.argument<Int>("max") ?: 100
                        sendForegroundIntent(TransferForegroundService.ACTION_UPDATE, title, text, progress, max)
                        result.success(true)
                    }

                    "stopForegroundService" -> {
                        sendForegroundIntent(TransferForegroundService.ACTION_STOP, "", "", -1, 100)
                        result.success(true)
                    }

                    else -> result.notImplemented()
                }
            }
    }

    private fun exportFileToPublicDownloads(
        srcPath: String,
        displayName: String,
        relDir: String,
        mimeType: String,
        deleteSource: Boolean
    ): Map<String, String> {
        val srcFile = File(srcPath)
        if (!srcFile.exists() || !srcFile.isFile) {
            throw IllegalArgumentException("源文件不存在: $srcPath")
        }
        val finalName = if (displayName.isNotBlank()) displayName else srcFile.name
        val cleanRelDir = relDir.trim().trim('/').ifEmpty { "Download/SynAck" }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            val resolver = applicationContext.contentResolver
            val cv = ContentValues().apply {
                put(MediaStore.Downloads.DISPLAY_NAME, finalName)
                put(MediaStore.Downloads.MIME_TYPE, mimeType.ifBlank { "application/octet-stream" })
                put(MediaStore.Downloads.RELATIVE_PATH, "$cleanRelDir/")
                put(MediaStore.Downloads.IS_PENDING, 1)
            }
            val itemUri = resolver.insert(MediaStore.Downloads.EXTERNAL_CONTENT_URI, cv)
                ?: throw IllegalStateException("MediaStore.Downloads.insert 返回空")

            try {
                resolver.openOutputStream(itemUri)?.use { out ->
                    FileInputStream(srcFile).use { input ->
                        val buf = ByteArray(262144)
                        while (true) {
                            val n = input.read(buf)
                            if (n <= 0) break
                            out.write(buf, 0, n)
                        }
                        out.flush()
                    }
                } ?: throw IllegalStateException("openOutputStream 返回空")

                val done = ContentValues().apply {
                    put(MediaStore.Downloads.IS_PENDING, 0)
                }
                resolver.update(itemUri, done, null, null)
            } catch (e: Throwable) {
                try {
                    resolver.delete(itemUri, null, null)
                } catch (_: Throwable) {
                }
                throw e
            }

            if (deleteSource) {
                try {
                    srcFile.delete()
                } catch (_: Throwable) {
                }
            }

            val displayPath = "/storage/emulated/0/$cleanRelDir/$finalName"
            return mapOf(
                "displayPath" to displayPath,
                "contentUri" to itemUri.toString()
            )
        }

        // Android 6-9 fallback: write directly under public Download/SynAck
        @Suppress("DEPRECATION")
        val rootDir = Environment.getExternalStorageDirectory()
        val dstDir = File(rootDir, cleanRelDir)
        if (!dstDir.exists()) {
            dstDir.mkdirs()
        }
        val dstFile = uniqueTargetFile(dstDir, finalName)
        FileInputStream(srcFile).use { input ->
            FileOutputStream(dstFile).use { out ->
                val buf = ByteArray(262144)
                while (true) {
                    val n = input.read(buf)
                    if (n <= 0) break
                    out.write(buf, 0, n)
                }
                out.flush()
            }
        }
        if (deleteSource) {
            try {
                srcFile.delete()
            } catch (_: Throwable) {
            }
        }
        try {
            MediaScannerConnection.scanFile(
                applicationContext,
                arrayOf(dstFile.absolutePath),
                arrayOf(mimeType),
                null
            )
        } catch (_: Throwable) {
        }
        return mapOf(
            "displayPath" to dstFile.absolutePath,
            "contentUri" to ""
        )
    }

    private fun uniqueTargetFile(dir: File, name: String): File {
        var candidate = File(dir, name)
        if (!candidate.exists()) return candidate
        val dot = name.lastIndexOf('.')
        val stem = if (dot > 0) name.substring(0, dot) else name
        val ext = if (dot > 0) name.substring(dot) else ""
        var idx = 1
        while (candidate.exists()) {
            candidate = File(dir, "$stem ($idx)$ext")
            idx++
        }
        return candidate
    }

    private fun openContentUri(uriStr: String, mimeType: String) {
        if (uriStr.isBlank()) {
            throw IllegalArgumentException("缺少文件 URI，请在手机「文件管理 → Download → SynAck」中查看")
        }
        val uri = Uri.parse(uriStr)
        val intent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, mimeType.ifBlank { "*/*" })
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        val chooser = Intent.createChooser(intent, "打开文件").apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        startActivity(chooser)
    }

    private fun openDownloadsFolder() {
        try {
            val intent = Intent(DownloadManager.ACTION_VIEW_DOWNLOADS).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            startActivity(intent)
            return
        } catch (_: Throwable) {
        }
        val uri = Uri.parse("content://com.android.externalstorage.documents/document/primary%3ADownload")
        val intent = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, "vnd.android.document/directory")
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        startActivity(intent)
    }

    private fun maybeRequestNotificationPermission() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && !notifPermissionAsked) {
            if (checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                notifPermissionAsked = true
                try {
                    requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), REQ_POST_NOTIFICATIONS)
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun sendForegroundIntent(action: String, title: String, text: String, progress: Int, max: Int) {
        try {
            val intent = Intent(this, TransferForegroundService::class.java).apply {
                this.action = action
                putExtra(TransferForegroundService.EXTRA_TITLE, title)
                putExtra(TransferForegroundService.EXTRA_TEXT, text)
                putExtra(TransferForegroundService.EXTRA_PROGRESS, progress)
                putExtra(TransferForegroundService.EXTRA_MAX, max)
            }
            if (action == TransferForegroundService.ACTION_STOP) {
                startService(intent)
            } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                startForegroundService(intent)
            } else {
                startService(intent)
            }
        } catch (_: Throwable) {
            // Gracefully ignore Android 12+ background foreground-service start restrictions.
        }
    }
}
