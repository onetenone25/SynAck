package manifest

import (
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"lukechampine.com/blake3"

	"synack/internal/crypto"
	"synack/internal/logx"
	"synack/internal/protocol"
)

// LocalFileRef pairs a Manifest FileEntry with its local filesystem path on the sender side.
type LocalFileRef struct {
	FileID    uint32
	LocalPath string
	RelPath   string
	Size      int64
}

// BuildPathsManifest builds a Manifest supporting single files, multiple files, and
// entire directory trees while preserving relative paths (Section 4 & 17).
// Symlinks are skipped conservatively to prevent escaping the selected directory.
func BuildPathsManifest(paths []string, chunkSize int32) (Manifest, []LocalFileRef, error) {
	if len(paths) == 0 {
		return Manifest{}, nil, logx.NewError(logx.ErrInvalidArgument, "未选择任何待发送文件或文件夹", "请至少指定一个路径", nil)
	}
	if chunkSize <= 0 {
		chunkSize = protocol.DefaultChunkSize
	}

	var refs []LocalFileRef
	var nextID uint32 = 1

	for _, rawPath := range paths {
		absPath, err := filepath.Abs(rawPath)
		if err != nil {
			return Manifest{}, nil, logx.NewError(logx.ErrDiskReadFailed, "无法解析文件路径", "请检查路径是否有效", err)
		}
		info, err := os.Lstat(absPath)
		if err != nil {
			return Manifest{}, nil, logx.NewError(logx.ErrDiskReadFailed, fmt.Sprintf("无法访问 %s", rawPath), "请检查文件或目录是否存在", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return Manifest{}, nil, logx.NewError(logx.ErrUnsafePath, fmt.Sprintf("不支持直接发送符号链接: %s", rawPath), "请选择实际文件或目录", nil)
		}

		if !info.IsDir() {
			rel, err := SanitizeRelPath(filepath.Base(absPath))
			if err != nil {
				return Manifest{}, nil, err
			}
			refs = append(refs, LocalFileRef{
				FileID:    nextID,
				LocalPath: absPath,
				RelPath:   rel,
				Size:      info.Size(),
			})
			nextID++
			continue
		}

		rootName := filepath.Base(absPath)
		if _, err := SanitizeRelPath(rootName); err != nil {
			return Manifest{}, nil, err
		}

		var dirFiles []LocalFileRef
		err = filepath.WalkDir(absPath, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil // Skip symlinks inside directory trees conservatively
			}
			if d.IsDir() {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			subRel, err := filepath.Rel(absPath, p)
			if err != nil {
				return err
			}
			fullRel := filepath.ToSlash(filepath.Join(rootName, subRel))
			cleanRel, err := SanitizeRelPath(fullRel)
			if err != nil {
				return err
			}
			dirFiles = append(dirFiles, LocalFileRef{
				LocalPath: p,
				RelPath:   cleanRel,
				Size:      fi.Size(),
			})
			return nil
		})
		if err != nil {
			return Manifest{}, nil, logx.NewError(logx.ErrDiskReadFailed, "遍历文件夹失败", "请检查目录读取权限", err)
		}
		sort.Slice(dirFiles, func(i, j int) bool { return dirFiles[i].RelPath < dirFiles[j].RelPath })
		for _, rf := range dirFiles {
			rf.FileID = nextID
			nextID++
			refs = append(refs, rf)
		}
	}

	if len(refs) == 0 {
		return Manifest{}, nil, logx.NewError(logx.ErrManifestInvalid, "所选目录中没有可传输的文件", "请确认文件夹非空", nil)
	}

	tidBytes, err := crypto.RandomBytes(16)
	if err != nil {
		return Manifest{}, nil, err
	}

	entries := make([]FileEntry, 0, len(refs))
	buf := make([]byte, chunkSize)

	for _, rf := range refs {
		f, err := os.Open(rf.LocalPath)
		if err != nil {
			return Manifest{}, nil, logx.NewError(logx.ErrDiskReadFailed, fmt.Sprintf("无法打开文件 %s", rf.RelPath), "请检查文件权限", err)
		}
		entry, hashErr := hashFileEntry(rf.FileID, rf.RelPath, rf.Size, chunkSize, f, buf)
		_ = f.Close()
		if hashErr != nil {
			return Manifest{}, nil, hashErr
		}
		entries = append(entries, entry)
	}

	return Manifest{
		TransferID: hex.EncodeToString(tidBytes),
		Files:      entries,
	}, refs, nil
}

func hashFileEntry(fileID uint32, relPath string, size int64, chunkSize int32, ra io.ReaderAt, buf []byte) (FileEntry, error) {
	wholeHasher := blake3.New(32, nil)
	var chunkHashes []string

	if size > 0 {
		numChunks := int((size + int64(chunkSize) - 1) / int64(chunkSize))
		chunkHashes = make([]string, 0, numChunks)
		for off := int64(0); off < size; off += int64(chunkSize) {
			want := int64(chunkSize)
			if remain := size - off; remain < want {
				want = remain
			}
			slice := buf[:want]
			n, err := ra.ReadAt(slice, off)
			if err != nil && err != io.EOF {
				return FileEntry{}, logx.NewError(logx.ErrDiskReadFailed, "读取文件计算哈希失败", "请检查源文件状态", err)
			}
			if int64(n) != want {
				return FileEntry{}, logx.NewError(logx.ErrDiskReadFailed, "源文件读取不完整", "文件可能在传输前被修改", io.ErrUnexpectedEOF)
			}
			chSum := blake3.Sum256(slice)
			chunkHashes = append(chunkHashes, hex.EncodeToString(chSum[:]))
			_, _ = wholeHasher.Write(slice)
		}
	}

	return FileEntry{
		FileID:      fileID,
		RelPath:     relPath,
		Size:        size,
		ChunkSize:   chunkSize,
		ChunkHashes: chunkHashes,
		FileHash:    hex.EncodeToString(wholeHasher.Sum(nil)),
	}, nil
}
