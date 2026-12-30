package manifest

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/logx"
	"synack/internal/platform"
	"synack/internal/protocol"
	"synack/internal/store"
)

const (
	// DiskSafetyHeadroom leaves at least 64MB free on target disk (Section 6: "预检 + 留余量").
	DiskSafetyHeadroom uint64 = 64 * 1024 * 1024
)

// FileEntry describes one file inside a transfer manifest (Section 7.5).
type FileEntry struct {
	FileID      uint32   `json:"file_id"`
	RelPath     string   `json:"rel_path"`
	Size        int64    `json:"size"`
	ChunkSize   int32    `json:"chunk_size"`
	ChunkHashes []string `json:"chunk_hashes"` // hex-encoded BLAKE3 per chunk
	FileHash    string   `json:"file_hash"`    // hex-encoded whole-file BLAKE3
}

// Manifest is sent after handshake verification and before any file bytes are transferred.
type Manifest struct {
	TransferID string      `json:"transfer_id"`
	Files      []FileEntry `json:"files"`
}

// TotalSize returns the sum of all file sizes in the manifest.
func (m Manifest) TotalSize() int64 {
	var total int64
	for _, f := range m.Files {
		total += f.Size
	}
	return total
}

// ChunkCount returns the number of chunks required for f.
// A 0-byte file has 0 chunks (handled cleanly per Section 4 & 15).
func (f FileEntry) ChunkCount() int {
	if f.Size <= 0 || f.ChunkSize <= 0 {
		return 0
	}
	cs := int64(f.ChunkSize)
	return int((f.Size + cs - 1) / cs)
}

// BuildSingleFileManifest streams a local file once (constant ~4MB RAM) to compute
// all per-chunk BLAKE3 hashes and the whole-file BLAKE3 hash.
func BuildSingleFileManifest(filePath string, chunkSize int32) (Manifest, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return Manifest{}, logx.NewError(logx.ErrDiskReadFailed, "无法打开待发送文件", "请检查文件是否存在且有读取权限", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return Manifest{}, logx.NewError(logx.ErrDiskReadFailed, "无法读取文件信息", "请检查文件状态", err)
	}
	if info.IsDir() {
		return Manifest{}, logx.NewError(logx.ErrInvalidArgument, "阶段 1 单文件模式暂不支持直接传文件夹", "请选择单个文件（文件夹传输将在阶段 2 实现）", nil)
	}

	return BuildManifestFromReaderAt(filepath.Base(filePath), info.Size(), chunkSize, f)
}

// BuildManifestFromReaderAt builds a single-file Manifest from any io.ReaderAt source
// (Design Principle #2: works for local files, virtual streams, and test fakes).
func BuildManifestFromReaderAt(fileName string, size int64, chunkSize int32, ra io.ReaderAt) (Manifest, error) {
	if size < 0 {
		return Manifest{}, logx.NewError(logx.ErrManifestInvalid, "文件大小非法", "请重新选择文件", nil)
	}
	cleanName, err := SanitizeRelPath(fileName)
	if err != nil {
		return Manifest{}, err
	}
	if chunkSize <= 0 {
		chunkSize = protocol.DefaultChunkSize
	}

	tidBytes, err := crypto.RandomBytes(16)
	if err != nil {
		return Manifest{}, err
	}

	wholeHasher := blake3.New(32, nil)
	var chunkHashes []string

	if size > 0 {
		numChunks := int((size + int64(chunkSize) - 1) / int64(chunkSize))
		chunkHashes = make([]string, 0, numChunks)
		buf := make([]byte, chunkSize)

		for off := int64(0); off < size; off += int64(chunkSize) {
			want := int64(chunkSize)
			if remain := size - off; remain < want {
				want = remain
			}
			slice := buf[:want]
			n, err := ra.ReadAt(slice, off)
			if err != nil && err != io.EOF {
				return Manifest{}, logx.NewError(logx.ErrDiskReadFailed, "读取文件计算哈希失败", "请检查文件是否被移动或磁盘异常", err)
			}
			if int64(n) != want {
				return Manifest{}, logx.NewError(logx.ErrDiskReadFailed, "读取文件字节数不完整", "文件可能在传输前被修改", io.ErrUnexpectedEOF)
			}
			chSum := blake3.Sum256(slice)
			chunkHashes = append(chunkHashes, hex.EncodeToString(chSum[:]))
			_, _ = wholeHasher.Write(slice)
		}
	}

	return Manifest{
		TransferID: hex.EncodeToString(tidBytes),
		Files: []FileEntry{
			{
				FileID:      1,
				RelPath:     cleanName,
				Size:        size,
				ChunkSize:   chunkSize,
				ChunkHashes: chunkHashes,
				FileHash:    hex.EncodeToString(wholeHasher.Sum(nil)),
			},
		},
	}, nil
}

// SanitizeRelPath validates and normalizes a peer-supplied relative file path,
// rejecting path traversal ("../"), absolute paths, drive letters, UNC paths,
// and control/NUL characters (Section 6 Threat Model).
func SanitizeRelPath(raw string) (string, error) {
	if raw == "" {
		return "", logx.NewError(logx.ErrUnsafePath, "文件名为空", "已拒绝非法文件名", nil)
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", logx.NewError(logx.ErrUnsafePath, "文件名包含非法空字符", "已拒绝恶意路径", nil)
	}
	// Normalize backslashes to forward slashes before inspecting segments.
	norm := strings.ReplaceAll(raw, `\`, `/`)
	if strings.HasPrefix(norm, "/") {
		return "", logx.NewError(logx.ErrUnsafePath, fmt.Sprintf("拒绝绝对路径: %q", raw), "只允许相对路径", nil)
	}
	// Reject Windows drive prefix like "C:foo" or "C:/foo".
	if len(norm) >= 2 && norm[1] == ':' && ((norm[0] >= 'a' && norm[0] <= 'z') || (norm[0] >= 'A' && norm[0] <= 'Z')) {
		return "", logx.NewError(logx.ErrUnsafePath, fmt.Sprintf("拒绝带盘符路径: %q", raw), "只允许写入用户指定目录", nil)
	}

	parts := strings.Split(norm, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, seg := range parts {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			return "", logx.NewError(logx.ErrUnsafePath, fmt.Sprintf("检测到路径穿越攻击: %q", raw), "已拦截并拒绝接收", nil)
		}
		// Reject Windows-forbidden characters in filename segments.
		if strings.ContainsAny(seg, `<>:"|?*`) {
			return "", logx.NewError(logx.ErrUnsafePath, fmt.Sprintf("文件名包含非法字符: %q", seg), "已拒绝非法文件名", nil)
		}
		cleanParts = append(cleanParts, seg)
	}
	if len(cleanParts) == 0 {
		return "", logx.NewError(logx.ErrUnsafePath, "清理后文件名为空", "已拒绝非法路径", nil)
	}
	joined := path.Clean(strings.Join(cleanParts, "/"))
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return "", logx.NewError(logx.ErrUnsafePath, fmt.Sprintf("非法相对路径: %q", raw), "已拒绝", nil)
	}
	return joined, nil
}

// ValidateManifest checks all file entries in m for safety and internal consistency.
func ValidateManifest(m Manifest) error {
	if m.TransferID == "" {
		return logx.NewError(logx.ErrManifestInvalid, "传输清单缺少 TransferID", "对方协议异常", nil)
	}
	if len(m.Files) == 0 {
		return logx.NewError(logx.ErrManifestInvalid, "传输清单中没有任何文件", "请重新发起传输", nil)
	}
	seenIDs := make(map[uint32]bool, len(m.Files))
	for _, f := range m.Files {
		if seenIDs[f.FileID] {
			return logx.NewError(logx.ErrManifestInvalid, "传输清单包含重复 FileID", "对方协议异常", nil)
		}
		seenIDs[f.FileID] = true
		if _, err := SanitizeRelPath(f.RelPath); err != nil {
			return err
		}
		if f.Size < 0 {
			return logx.NewError(logx.ErrManifestInvalid, "文件大小不能为负数", "已拒绝传输", nil)
		}
		if f.Size > 0 {
			if f.ChunkSize <= 0 || f.ChunkSize > protocol.MaxFrameSize-1024 {
				return logx.NewError(logx.ErrManifestInvalid, fmt.Sprintf("分块大小 %d 超出安全范围", f.ChunkSize), "已拒绝传输", nil)
			}
			wantChunks := f.ChunkCount()
			if len(f.ChunkHashes) != wantChunks {
				return logx.NewError(logx.ErrManifestInvalid, "分块哈希数量与文件大小不匹配", "清单不完整，已拒绝", nil)
			}
		}
		if len(f.FileHash) != 64 {
			return logx.NewError(logx.ErrManifestInvalid, "整文件 BLAKE3 哈希格式无效", "清单不完整，已拒绝", nil)
		}
	}
	return nil
}

// PreflightDiskCheck verifies saveDir has enough free space (plus headroom) and that
// no file exceeds the destination filesystem's single-file limit (e.g. FAT32 4GB) (Section 4).
func PreflightDiskCheck(saveDir string, m Manifest) error {
	info, err := platform.InspectDisk(saveDir)
	if err != nil {
		return logx.NewError(logx.ErrStoreFailed, "无法检测目标磁盘空间", "请确认保存目录可访问", err)
	}
	for _, f := range m.Files {
		if info.MaxFileSize > 0 && uint64(f.Size) > info.MaxFileSize {
			return logx.NewError(
				logx.ErrFileSizeLimit,
				fmt.Sprintf("文件 %s (%d 字节) 超过目标文件系统 (%s) 的单文件上限", f.RelPath, f.Size, info.Filesystem),
				"请将保存目录更换到 NTFS / exFAT / ext4 分区",
				nil,
			)
		}
	}
	needed := uint64(m.TotalSize()) + DiskSafetyHeadroom
	if info.FreeBytes < needed {
		return logx.NewError(
			logx.ErrInsufficientSpace,
			fmt.Sprintf("目标磁盘剩余空间不足（需要 %.1f MB，剩余 %.1f MB）", float64(needed)/(1024*1024), float64(info.FreeBytes)/(1024*1024)),
			"请清理磁盘空间或更换保存目录后重试",
			nil,
		)
	}
	return nil
}

// ResolveTargetPath computes the final safe file path under saveDir, honoring
// ConflictRename ("文件名 (1).txt") or ConflictOverwrite (Section 4).
func ResolveTargetPath(saveDir, relPath string, policy store.ConflictPolicy) (string, error) {
	cleanRel, err := SanitizeRelPath(relPath)
	if err != nil {
		return "", err
	}
	absBase, err := filepath.Abs(saveDir)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absBase, filepath.FromSlash(cleanRel))
	// Final containment check after OS filepath.Join.
	relCheck, err := filepath.Rel(absBase, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", logx.NewError(logx.ErrUnsafePath, "目标路径逃逸出保存目录", "已拦截", nil)
	}
	if policy == store.ConflictOverwrite {
		return target, nil
	}
	if _, err := os.Stat(target); os.IsNotExist(err) {
		return target, nil
	}

	dir := filepath.Dir(target)
	ext := filepath.Ext(target)
	base := strings.TrimSuffix(filepath.Base(target), ext)
	for i := 1; i <= 9999; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", base, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", logx.NewError(logx.ErrDiskWriteFailed, "同名文件过多，无法自动改名", "请清理目标目录中的同名文件", nil)
}
