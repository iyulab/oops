package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/iyulab/oops/internal/compress"
)

// HashBytes is the content address of data.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func blobPath(dir, hash string, gz bool) string {
	name := hash
	if gz {
		name += ".gz"
	}
	return filepath.Join(dir, "blobs", name)
}

// putBlob stores data under its hash; storing the same content twice is a no-op,
// unless the stored copy is damaged, in which case it is replaced.
func putBlob(dir string, data []byte, gz bool) (string, error) {
	h := HashBytes(data)
	if _, err := getBlob(dir, h); err == nil {
		return h, nil
	}
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o755); err != nil {
		return "", err
	}
	body := data
	if gz {
		c, err := compress.Compress(data)
		if err != nil {
			return "", err
		}
		body = c
	}
	final := blobPath(dir, h, gz)
	tmp := final + ".tmp"
	if err := writeSynced(tmp, body, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		return "", err
	}
	os.Remove(blobPath(dir, h, !gz)) // only a damaged copy can be there
	return h, nil
}

// getBlob reads content back and checks it against its hash, so a damaged copy
// is an error and never handed out as the version.
func getBlob(dir, hash string) ([]byte, error) {
	damaged := false
	for _, gz := range []bool{false, true} {
		b, err := os.ReadFile(blobPath(dir, hash, gz))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if gz {
			b, err = compress.Decompress(b)
		}
		if err == nil && HashBytes(b) == hash {
			return b, nil
		}
		damaged = true
	}
	if damaged {
		return nil, errf(CodeVersionNotFound, "content %s is damaged in the store", hash[:12])
	}
	return nil, errf(CodeVersionNotFound, "content %s is missing from the store", hash[:12])
}

// writeSynced writes a file and flushes it to disk, so that a rename that
// follows never lands before the bytes do.
func writeSynced(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func blobDiskSize(dir, hash string) int64 {
	for _, gz := range []bool{false, true} {
		if fi, err := os.Stat(blobPath(dir, hash, gz)); err == nil {
			return fi.Size()
		}
	}
	return 0
}

func removeBlob(dir, hash string) {
	os.Remove(blobPath(dir, hash, false))
	os.Remove(blobPath(dir, hash, true))
}
