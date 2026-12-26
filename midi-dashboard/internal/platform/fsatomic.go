package platform

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// WriteFileAtomic streams r into a temp file in dst's directory, enforces maxBytes,
// sets permissions, and atomically replaces dst via os.Rename.
func WriteFileAtomic(dst string, r io.Reader, perm os.FileMode, maxBytes int64) (int64, error) {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o775); err != nil {
		return 0, err
	}

	tmp, err := os.CreateTemp(dir, ".upload-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	var reader io.Reader = r
	if maxBytes > 0 {
		reader = io.LimitReader(r, maxBytes+1)
	}

	written, err := io.Copy(tmp, reader)
	if err != nil {
		cleanup()
		return 0, err
	}
	if maxBytes > 0 && written > maxBytes {
		cleanup()
		return 0, fmt.Errorf("파일 크기가 최대 허용 용량(%d bytes)을 초과했습니다", maxBytes)
	}
	if written == 0 {
		cleanup()
		return 0, fmt.Errorf("빈 파일은 업로드할 수 없습니다")
	}

	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return 0, err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return 0, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	return written, nil
}
