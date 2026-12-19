package fileid

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"syscall"
)

type Identity struct {
	Path        string
	Device      uint64
	Inode       uint64
	Size        int64
	Fingerprint string
}

func Stat(path string) (Identity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Identity{}, err
	}
	return FromInfo(path, info)
}

func FromFile(path string, f *os.File) (Identity, error) {
	info, err := f.Stat()
	if err != nil {
		return Identity{}, err
	}
	return FromInfo(path, info)
}

func FromInfo(path string, info os.FileInfo) (Identity, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Identity{}, fmt.Errorf("stat data unavailable for %s", path)
	}
	fp, err := Fingerprint(path, info.Size())
	if err != nil && !os.IsNotExist(err) {
		return Identity{}, err
	}
	return Identity{
		Path:        path,
		Device:      uint64(st.Dev),
		Inode:       st.Ino,
		Size:        info.Size(),
		Fingerprint: fp,
	}, nil
}

func Fingerprint(path string, size int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	// Fingerprint the first complete line when present. A growing short file
	// must not change identity merely because more bytes were appended.
	buf := make([]byte, 4096)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return "", err
	}
	line := buf[:n]
	for i, b := range line {
		if b == '\n' {
			line = line[:i]
			break
		}
	}
	if len(line) == 0 && size == 0 {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:]), nil
	}
	sum := sha256.Sum256(line)
	return hex.EncodeToString(sum[:]), nil
}

func SameFile(a, b Identity) bool {
	return a.Device == b.Device && a.Inode == b.Inode
}
