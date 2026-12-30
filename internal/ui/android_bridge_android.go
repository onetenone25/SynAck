//go:build android

package ui

/*
#include <jni.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static char* dup_jexception(JNIEnv* env) {
	if (!(*env)->ExceptionCheck(env)) {
		return NULL;
	}
	jthrowable ex = (*env)->ExceptionOccurred(env);
	(*env)->ExceptionClear(env);
	if (ex == NULL) {
		return strdup("Android JNI exception");
	}
	jclass cls = (*env)->GetObjectClass(env, ex);
	jmethodID toStr = (*env)->GetMethodID(env, cls, "toString", "()Ljava/lang/String;");
	char* out = NULL;
	if (toStr != NULL) {
		jstring jmsg = (jstring)(*env)->CallObjectMethod(env, ex, toStr);
		if (jmsg != NULL) {
			const char* utf = (*env)->GetStringUTFChars(env, jmsg, NULL);
			if (utf != NULL) {
				out = strdup(utf);
				(*env)->ReleaseStringUTFChars(env, jmsg, utf);
			}
			(*env)->DeleteLocalRef(env, jmsg);
		}
	}
	(*env)->DeleteLocalRef(env, cls);
	(*env)->DeleteLocalRef(env, ex);
	return out ? out : strdup("Android JNI exception");
}

static int synack_android_sdk_int(uintptr_t env_ptr) {
	JNIEnv* env = (JNIEnv*)env_ptr;
	jclass buildVer = (*env)->FindClass(env, "android/os/Build$VERSION");
	if (buildVer == NULL) {
		(*env)->ExceptionClear(env);
		return 0;
	}
	jfieldID fid = (*env)->GetStaticFieldID(env, buildVer, "SDK_INT", "I");
	int sdk = 0;
	if (fid != NULL) {
		sdk = (int)(*env)->GetStaticIntField(env, buildVer, fid);
	}
	(*env)->DeleteLocalRef(env, buildVer);
	if ((*env)->ExceptionCheck(env)) {
		(*env)->ExceptionClear(env);
	}
	return sdk;
}

// synack_android_save_to_downloads streams src_path into Android MediaStore.Downloads
// (API 29+, zero runtime storage permission required) under rel_path (e.g. "Download/SynAck")
// and returns the inserted content:// URI string on success.
static char* synack_android_save_to_downloads(
	uintptr_t env_ptr,
	uintptr_t ctx_ptr,
	const char* src_path,
	const char* display_name,
	const char* rel_path,
	const char* mime_type,
	char** err_out
) {
	JNIEnv* env = (JNIEnv*)env_ptr;
	jobject ctx = (jobject)ctx_ptr;
	*err_out = NULL;

	FILE* fp = fopen(src_path, "rb");
	if (fp == NULL) {
		*err_out = strdup("failed to open received temp file for export");
		return NULL;
	}

	jclass ctxCls = (*env)->GetObjectClass(env, ctx);
	jmethodID getCR = (*env)->GetMethodID(env, ctxCls, "getContentResolver", "()Landroid/content/ContentResolver;");
	jobject resolver = (*env)->CallObjectMethod(env, ctx, getCR);
	(*env)->DeleteLocalRef(env, ctxCls);
	if ((*env)->ExceptionCheck(env) || resolver == NULL) {
		fclose(fp);
		*err_out = dup_jexception(env);
		if (!*err_out) *err_out = strdup("getContentResolver failed");
		return NULL;
	}

	jclass cvCls = (*env)->FindClass(env, "android/content/ContentValues");
	jmethodID cvInit = (*env)->GetMethodID(env, cvCls, "<init>", "()V");
	jmethodID cvPutStr = (*env)->GetMethodID(env, cvCls, "put", "(Ljava/lang/String;Ljava/lang/String;)V");
	jmethodID cvPutInt = (*env)->GetMethodID(env, cvCls, "put", "(Ljava/lang/String;Ljava/lang/Integer;)V");

	jclass intCls = (*env)->FindClass(env, "java/lang/Integer");
	jmethodID intValueOf = (*env)->GetStaticMethodID(env, intCls, "valueOf", "(I)Ljava/lang/Integer;");

	jobject cv = (*env)->NewObject(env, cvCls, cvInit);
	jstring kName = (*env)->NewStringUTF(env, "_display_name");
	jstring vName = (*env)->NewStringUTF(env, display_name);
	(*env)->CallVoidMethod(env, cv, cvPutStr, kName, vName);

	jstring kMime = (*env)->NewStringUTF(env, "mime_type");
	jstring vMime = (*env)->NewStringUTF(env, mime_type);
	(*env)->CallVoidMethod(env, cv, cvPutStr, kMime, vMime);

	jstring kRel = (*env)->NewStringUTF(env, "relative_path");
	jstring vRel = (*env)->NewStringUTF(env, rel_path);
	(*env)->CallVoidMethod(env, cv, cvPutStr, kRel, vRel);

	jstring kPending = (*env)->NewStringUTF(env, "is_pending");
	jobject intOne = (*env)->CallStaticObjectMethod(env, intCls, intValueOf, (jint)1);
	(*env)->CallVoidMethod(env, cv, cvPutInt, kPending, intOne);

	(*env)->DeleteLocalRef(env, kName);
	(*env)->DeleteLocalRef(env, vName);
	(*env)->DeleteLocalRef(env, kMime);
	(*env)->DeleteLocalRef(env, vMime);
	(*env)->DeleteLocalRef(env, kRel);
	(*env)->DeleteLocalRef(env, vRel);
	(*env)->DeleteLocalRef(env, intOne);

	jclass dlCls = (*env)->FindClass(env, "android/provider/MediaStore$Downloads");
	jfieldID extUriField = (*env)->GetStaticFieldID(env, dlCls, "EXTERNAL_CONTENT_URI", "Landroid/net/Uri;");
	jobject extUri = (*env)->GetStaticObjectField(env, dlCls, extUriField);
	(*env)->DeleteLocalRef(env, dlCls);

	jclass crCls = (*env)->GetObjectClass(env, resolver);
	jmethodID insertMethod = (*env)->GetMethodID(env, crCls, "insert", "(Landroid/net/Uri;Landroid/content/ContentValues;)Landroid/net/Uri;");
	jmethodID openOutMethod = (*env)->GetMethodID(env, crCls, "openOutputStream", "(Landroid/net/Uri;)Ljava/io/OutputStream;");
	jmethodID updateMethod = (*env)->GetMethodID(env, crCls, "update", "(Landroid/net/Uri;Landroid/content/ContentValues;Ljava/lang/String;[Ljava/lang/String;)I");
	jmethodID deleteMethod = (*env)->GetMethodID(env, crCls, "delete", "(Landroid/net/Uri;Ljava/lang/String;[Ljava/lang/String;)I");

	jobject itemUri = (*env)->CallObjectMethod(env, resolver, insertMethod, extUri, cv);
	(*env)->DeleteLocalRef(env, extUri);
	(*env)->DeleteLocalRef(env, cv);
	if ((*env)->ExceptionCheck(env) || itemUri == NULL) {
		fclose(fp);
		*err_out = dup_jexception(env);
		if (!*err_out) *err_out = strdup("MediaStore.Downloads.insert returned null");
		(*env)->DeleteLocalRef(env, kPending);
		(*env)->DeleteLocalRef(env, intCls);
		(*env)->DeleteLocalRef(env, cvCls);
		(*env)->DeleteLocalRef(env, crCls);
		(*env)->DeleteLocalRef(env, resolver);
		return NULL;
	}

	jobject outStream = (*env)->CallObjectMethod(env, resolver, openOutMethod, itemUri);
	if ((*env)->ExceptionCheck(env) || outStream == NULL) {
		fclose(fp);
		*err_out = dup_jexception(env);
		if (!*err_out) *err_out = strdup("openOutputStream returned null");
		(*env)->CallIntMethod(env, resolver, deleteMethod, itemUri, NULL, NULL);
		if ((*env)->ExceptionCheck(env)) (*env)->ExceptionClear(env);
		(*env)->DeleteLocalRef(env, itemUri);
		(*env)->DeleteLocalRef(env, kPending);
		(*env)->DeleteLocalRef(env, intCls);
		(*env)->DeleteLocalRef(env, cvCls);
		(*env)->DeleteLocalRef(env, crCls);
		(*env)->DeleteLocalRef(env, resolver);
		return NULL;
	}

	jclass osCls = (*env)->GetObjectClass(env, outStream);
	jmethodID writeMethod = (*env)->GetMethodID(env, osCls, "write", "([BII)V");
	jmethodID flushMethod = (*env)->GetMethodID(env, osCls, "flush", "()V");
	jmethodID closeMethod = (*env)->GetMethodID(env, osCls, "close", "()V");

	const size_t chunkCap = 262144;
	unsigned char* cbuf = (unsigned char*)malloc(chunkCap);
	jbyteArray jbuf = (*env)->NewByteArray(env, (jsize)chunkCap);
	int writeFailed = 0;

	if (cbuf == NULL || jbuf == NULL) {
		writeFailed = 1;
		*err_out = strdup("out of memory allocating export buffer");
	} else {
		for (;;) {
			size_t n = fread(cbuf, 1, chunkCap, fp);
			if (n > 0) {
				(*env)->SetByteArrayRegion(env, jbuf, 0, (jsize)n, (const jbyte*)cbuf);
				(*env)->CallVoidMethod(env, outStream, writeMethod, jbuf, (jint)0, (jint)n);
				if ((*env)->ExceptionCheck(env)) {
					writeFailed = 1;
					*err_out = dup_jexception(env);
					break;
				}
			}
			if (n < chunkCap) {
				if (ferror(fp)) {
					writeFailed = 1;
					*err_out = strdup("read error while exporting file");
				}
				break;
			}
		}
	}
	if (cbuf) free(cbuf);
	if (jbuf) (*env)->DeleteLocalRef(env, jbuf);
	fclose(fp);

	if (!writeFailed) {
		(*env)->CallVoidMethod(env, outStream, flushMethod);
		if ((*env)->ExceptionCheck(env)) {
			writeFailed = 1;
			*err_out = dup_jexception(env);
		}
	}
	(*env)->CallVoidMethod(env, outStream, closeMethod);
	if ((*env)->ExceptionCheck(env)) {
		if (!writeFailed) {
			writeFailed = 1;
			*err_out = dup_jexception(env);
		} else {
			(*env)->ExceptionClear(env);
		}
	}
	(*env)->DeleteLocalRef(env, osCls);
	(*env)->DeleteLocalRef(env, outStream);

	if (writeFailed) {
		(*env)->CallIntMethod(env, resolver, deleteMethod, itemUri, NULL, NULL);
		if ((*env)->ExceptionCheck(env)) (*env)->ExceptionClear(env);
		(*env)->DeleteLocalRef(env, itemUri);
		(*env)->DeleteLocalRef(env, kPending);
		(*env)->DeleteLocalRef(env, intCls);
		(*env)->DeleteLocalRef(env, cvCls);
		(*env)->DeleteLocalRef(env, crCls);
		(*env)->DeleteLocalRef(env, resolver);
		return NULL;
	}

	// Mark is_pending = 0 so the file appears immediately in Downloads & Gallery.
	jobject cvDone = (*env)->NewObject(env, cvCls, cvInit);
	jobject intZero = (*env)->CallStaticObjectMethod(env, intCls, intValueOf, (jint)0);
	(*env)->CallVoidMethod(env, cvDone, cvPutInt, kPending, intZero);
	(*env)->CallIntMethod(env, resolver, updateMethod, itemUri, cvDone, NULL, NULL);
	if ((*env)->ExceptionCheck(env)) (*env)->ExceptionClear(env);
	(*env)->DeleteLocalRef(env, intZero);
	(*env)->DeleteLocalRef(env, cvDone);

	jclass uriCls = (*env)->GetObjectClass(env, itemUri);
	jmethodID uriToStr = (*env)->GetMethodID(env, uriCls, "toString", "()Ljava/lang/String;");
	jstring juriStr = (jstring)(*env)->CallObjectMethod(env, itemUri, uriToStr);
	char* uriResult = NULL;
	if (juriStr != NULL) {
		const char* utf = (*env)->GetStringUTFChars(env, juriStr, NULL);
		if (utf != NULL) {
			uriResult = strdup(utf);
			(*env)->ReleaseStringUTFChars(env, juriStr, utf);
		}
		(*env)->DeleteLocalRef(env, juriStr);
	}
	(*env)->DeleteLocalRef(env, uriCls);
	(*env)->DeleteLocalRef(env, itemUri);
	(*env)->DeleteLocalRef(env, kPending);
	(*env)->DeleteLocalRef(env, intCls);
	(*env)->DeleteLocalRef(env, cvCls);
	(*env)->DeleteLocalRef(env, crCls);
	(*env)->DeleteLocalRef(env, resolver);
	return uriResult;
}

// synack_android_open_uri launches an Android ACTION_VIEW chooser for content:// URI.
static char* synack_android_open_uri(uintptr_t env_ptr, uintptr_t ctx_ptr, const char* uri_str, const char* mime_type) {
	JNIEnv* env = (JNIEnv*)env_ptr;
	jobject ctx = (jobject)ctx_ptr;

	jclass uriCls = (*env)->FindClass(env, "android/net/Uri");
	jmethodID parseMethod = (*env)->GetStaticMethodID(env, uriCls, "parse", "(Ljava/lang/String;)Landroid/net/Uri;");
	jstring juriStr = (*env)->NewStringUTF(env, uri_str);
	jobject uri = (*env)->CallStaticObjectMethod(env, uriCls, parseMethod, juriStr);
	(*env)->DeleteLocalRef(env, juriStr);
	(*env)->DeleteLocalRef(env, uriCls);
	if ((*env)->ExceptionCheck(env) || uri == NULL) {
		char* e = dup_jexception(env);
		return e ? e : strdup("Uri.parse failed");
	}

	jclass intentCls = (*env)->FindClass(env, "android/content/Intent");
	jmethodID intentInit = (*env)->GetMethodID(env, intentCls, "<init>", "(Ljava/lang/String;)V");
	jmethodID setDataAndType = (*env)->GetMethodID(env, intentCls, "setDataAndType", "(Landroid/net/Uri;Ljava/lang/String;)Landroid/content/Intent;");
	jmethodID addFlags = (*env)->GetMethodID(env, intentCls, "addFlags", "(I)Landroid/content/Intent;");
	jmethodID createChooser = (*env)->GetStaticMethodID(env, intentCls, "createChooser", "(Landroid/content/Intent;Ljava/lang/CharSequence;)Landroid/content/Intent;");

	jstring jAction = (*env)->NewStringUTF(env, "android.intent.action.VIEW");
	jobject intent = (*env)->NewObject(env, intentCls, intentInit, jAction);
	(*env)->DeleteLocalRef(env, jAction);

	jstring jMime = (*env)->NewStringUTF(env, mime_type);
	(*env)->CallObjectMethod(env, intent, setDataAndType, uri, jMime);
	(*env)->DeleteLocalRef(env, jMime);
	(*env)->DeleteLocalRef(env, uri);

	// FLAG_GRANT_READ_URI_PERMISSION (0x1) | FLAG_ACTIVITY_NEW_TASK (0x10000000)
	(*env)->CallObjectMethod(env, intent, addFlags, (jint)0x10000001);

	jstring jTitle = (*env)->NewStringUTF(env, "打开文件");
	jobject chooser = (*env)->CallStaticObjectMethod(env, intentCls, createChooser, intent, jTitle);
	(*env)->DeleteLocalRef(env, jTitle);
	(*env)->DeleteLocalRef(env, intent);
	if (chooser != NULL) {
		(*env)->CallObjectMethod(env, chooser, addFlags, (jint)0x10000000);
	}

	jclass ctxCls = (*env)->GetObjectClass(env, ctx);
	jmethodID startAct = (*env)->GetMethodID(env, ctxCls, "startActivity", "(Landroid/content/Intent;)V");
	(*env)->CallVoidMethod(env, ctx, startAct, chooser);

	char* err = dup_jexception(env);
	(*env)->DeleteLocalRef(env, ctxCls);
	if (chooser) (*env)->DeleteLocalRef(env, chooser);
	(*env)->DeleteLocalRef(env, intentCls);
	return err;
}

// synack_android_open_downloads opens the system Downloads app or file manager Downloads folder.
static char* synack_android_open_downloads(uintptr_t env_ptr, uintptr_t ctx_ptr) {
	JNIEnv* env = (JNIEnv*)env_ptr;
	jobject ctx = (jobject)ctx_ptr;

	jclass intentCls = (*env)->FindClass(env, "android/content/Intent");
	jmethodID intentInit = (*env)->GetMethodID(env, intentCls, "<init>", "(Ljava/lang/String;)V");
	jmethodID addFlags = (*env)->GetMethodID(env, intentCls, "addFlags", "(I)Landroid/content/Intent;");
	jmethodID setDataAndType = (*env)->GetMethodID(env, intentCls, "setDataAndType", "(Landroid/net/Uri;Ljava/lang/String;)Landroid/content/Intent;");

	jclass ctxCls = (*env)->GetObjectClass(env, ctx);
	jmethodID startAct = (*env)->GetMethodID(env, ctxCls, "startActivity", "(Landroid/content/Intent;)V");

	// Attempt 1: DownloadManager.ACTION_VIEW_DOWNLOADS
	jstring jAction = (*env)->NewStringUTF(env, "android.intent.action.VIEW_DOWNLOADS");
	jobject intent = (*env)->NewObject(env, intentCls, intentInit, jAction);
	(*env)->DeleteLocalRef(env, jAction);
	(*env)->CallObjectMethod(env, intent, addFlags, (jint)0x10000000);
	(*env)->CallVoidMethod(env, ctx, startAct, intent);
	(*env)->DeleteLocalRef(env, intent);

	if (!(*env)->ExceptionCheck(env)) {
		(*env)->DeleteLocalRef(env, ctxCls);
		(*env)->DeleteLocalRef(env, intentCls);
		return NULL;
	}
	(*env)->ExceptionClear(env);

	// Attempt 2: DocumentsUI primary:Download folder
	jclass uriCls = (*env)->FindClass(env, "android/net/Uri");
	jmethodID parseMethod = (*env)->GetStaticMethodID(env, uriCls, "parse", "(Ljava/lang/String;)Landroid/net/Uri;");
	jstring jUri = (*env)->NewStringUTF(env, "content://com.android.externalstorage.documents/document/primary%3ADownload");
	jobject uri = (*env)->CallStaticObjectMethod(env, uriCls, parseMethod, jUri);
	(*env)->DeleteLocalRef(env, jUri);
	(*env)->DeleteLocalRef(env, uriCls);

	jstring jView = (*env)->NewStringUTF(env, "android.intent.action.VIEW");
	jobject intent2 = (*env)->NewObject(env, intentCls, intentInit, jView);
	(*env)->DeleteLocalRef(env, jView);
	jstring jDirMime = (*env)->NewStringUTF(env, "vnd.android.document/directory");
	(*env)->CallObjectMethod(env, intent2, setDataAndType, uri, jDirMime);
	(*env)->DeleteLocalRef(env, jDirMime);
	(*env)->DeleteLocalRef(env, uri);
	(*env)->CallObjectMethod(env, intent2, addFlags, (jint)0x10000001);
	(*env)->CallVoidMethod(env, ctx, startAct, intent2);
	(*env)->DeleteLocalRef(env, intent2);

	char* err = dup_jexception(env);
	(*env)->DeleteLocalRef(env, ctxCls);
	(*env)->DeleteLocalRef(env, intentCls);
	return err;
}
*/
import "C"

import (
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unsafe"

	"fyne.io/fyne/v2/driver"
)

func guessMimeType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".mp4":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	case ".mov":
		return "video/quicktime"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".pdf":
		return "application/pdf"
	case ".txt", ".log", ".md", ".json", ".csv":
		return "text/plain"
	case ".zip":
		return "application/zip"
	case ".apk":
		return "application/vnd.android.package-archive"
	}
	if m := mime.TypeByExtension(ext); m != "" {
		if idx := strings.Index(m, ";"); idx > 0 {
			m = strings.TrimSpace(m[:idx])
		}
		return m
	}
	return "*/*"
}

// androidExportReceivedFile exports a verified received file from Android app-private
// storage into the public system Download/SynAck folder via MediaStore.Downloads
// (API 29+, zero runtime permission prompts) or /storage/emulated/0/Download/SynAck
// on older Android 6-9 devices, removing the private temp copy on success.
func androidExportReceivedFile(localPath, relPath string) (string, string, error) {
	cleanRel := strings.TrimPrefix(path.Clean("/"+filepath.ToSlash(relPath)), "/")
	displayName := path.Base(cleanRel)
	if displayName == "" || displayName == "." || displayName == "/" {
		displayName = filepath.Base(localPath)
	}
	subDir := path.Dir(cleanRel)
	relDir := "Download/SynAck"
	if subDir != "" && subDir != "." && subDir != "/" {
		relDir = "Download/SynAck/" + subDir
	}
	mimeType := guessMimeType(displayName)

	var sdkInt int
	var contentURI string
	err := driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("unexpected native context type %T", ctx)
		}
		sdkInt = int(C.synack_android_sdk_int(C.uintptr_t(ac.Env)))
		if sdkInt < 29 {
			return nil
		}
		cSrc := C.CString(localPath)
		cName := C.CString(displayName)
		cRel := C.CString(relDir)
		cMime := C.CString(mimeType)
		defer C.free(unsafe.Pointer(cSrc))
		defer C.free(unsafe.Pointer(cName))
		defer C.free(unsafe.Pointer(cRel))
		defer C.free(unsafe.Pointer(cMime))

		var cErr *C.char
		cURI := C.synack_android_save_to_downloads(
			C.uintptr_t(ac.Env),
			C.uintptr_t(ac.Ctx),
			cSrc, cName, cRel, cMime,
			&cErr,
		)
		if cErr != nil {
			defer C.free(unsafe.Pointer(cErr))
			return fmt.Errorf("MediaStore export failed: %s", C.GoString(cErr))
		}
		if cURI != nil {
			contentURI = C.GoString(cURI)
			C.free(unsafe.Pointer(cURI))
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}

	if sdkInt >= 29 && contentURI != "" {
		_ = os.Remove(localPath)
		displayPath := "/storage/emulated/0/" + relDir + "/" + displayName
		return displayPath, contentURI, nil
	}

	// Android 6-9 fallback: best-effort copy to /storage/emulated/0/Download/SynAck
	legacyDst := filepath.Join("/storage/emulated/0", filepath.FromSlash(relDir), displayName)
	if err := copyFileToPath(localPath, legacyDst); err == nil {
		_ = os.Remove(localPath)
		return legacyDst, "", nil
	}
	return localPath, "", nil
}

func copyFileToPath(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func androidOpenContentURI(uriStr, fileName string) error {
	if strings.TrimSpace(uriStr) == "" {
		return fmt.Errorf("缺少 Android 文件 URI，请在手机「文件管理 → Download → SynAck」中查看")
	}
	mimeType := guessMimeType(fileName)
	return driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("unexpected native context type %T", ctx)
		}
		cURI := C.CString(uriStr)
		cMime := C.CString(mimeType)
		defer C.free(unsafe.Pointer(cURI))
		defer C.free(unsafe.Pointer(cMime))

		cErr := C.synack_android_open_uri(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx), cURI, cMime)
		if cErr != nil {
			defer C.free(unsafe.Pointer(cErr))
			return fmt.Errorf("无法调用系统应用打开文件: %s", C.GoString(cErr))
		}
		return nil
	})
}

func androidOpenDownloadsFolder() error {
	return driver.RunNative(func(ctx any) error {
		ac, ok := ctx.(*driver.AndroidContext)
		if !ok {
			return fmt.Errorf("unexpected native context type %T", ctx)
		}
		cErr := C.synack_android_open_downloads(C.uintptr_t(ac.Env), C.uintptr_t(ac.Ctx))
		if cErr != nil {
			defer C.free(unsafe.Pointer(cErr))
			return fmt.Errorf("无法直接拉起系统下载目录，请手动打开手机「文件管理 → Download → SynAck」(%s)", C.GoString(cErr))
		}
		return nil
	})
}

func attachPlatformHooks(svc interface {
	SetOnFileReceived(fn func(localPath, relPath string) (string, string, error))
}) {
	svc.SetOnFileReceived(androidExportReceivedFile)
}
