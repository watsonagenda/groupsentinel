package msgengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultQQAppDir = "/Applications/QQ.app"
	engineDirName   = "qunshao-msgengine"
	// EngineDirName is the stable bundle-resources directory name.
	EngineDirName = engineDirName
	backupName    = "package.json.bak"
)

func normalizePaths(p Paths) (Paths, error) {
	if strings.TrimSpace(p.QQAppDir) == "" {
		p.QQAppDir = defaultQQAppDir
	}
	if strings.TrimSpace(p.ContainerDir) == "" {
		home := p.HomeDir
		if home == "" {
			var err error
			home, err = os.UserHomeDir()
			if err != nil {
				return Paths{}, err
			}
		}
		p.HomeDir = home
		p.ContainerDir = filepath.Join(home, "Library", "Containers", "com.tencent.qq", "Data")
	}
	return p, nil
}

func documentDir(p Paths) string {
	return filepath.Join(p.ContainerDir, "Documents")
}

func engineDir(p Paths) string { return filepath.Join(documentDir(p), engineDirName) }

func statePath(p Paths) string { return filepath.Join(engineDir(p), stateName) }

func backupPath(p Paths) string { return filepath.Join(documentDir(p), backupName) }

func packagePath(p Paths) string {
	return filepath.Join(p.QQAppDir, "Contents", "Resources", "app", "package.json")
}

func loaderPath(p Paths) string { return filepath.Join(documentDir(p), loaderName) }

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func regularFile(path string) (os.FileMode, bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return 0, false, fmt.Errorf("%s 不是普通文件", path)
	}
	return fi.Mode().Perm(), true, nil
}

func regularDir(path string) (os.FileMode, bool, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return 0, false, fmt.Errorf("%s 不是普通目录", path)
	}
	return fi.Mode().Perm(), true, nil
}

func writeFileAtomic(path string, raw []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func writeJSONAtomic(path string, value any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(path, raw, perm)
}

func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("消息引擎资源目录无效")
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dst, info.Mode().Perm()); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == src {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case fi.IsDir():
			if fi.Mode()&os.ModeSymlink != 0 {
				return errors.New("消息引擎资源包含符号链接")
			}
			return os.MkdirAll(target, fi.Mode().Perm())
		case fi.Mode()&os.ModeSymlink != 0:
			return errors.New("消息引擎资源包含符号链接")
		case fi.Mode().IsRegular():
			in, err := os.Open(path)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		default:
			return fmt.Errorf("消息引擎资源包含不支持的文件类型：%s", rel)
		}
	})
}
