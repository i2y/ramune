package ramune

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// installFsPolyfillLocked registers the Go functions of the polyfill fs
// (fsPolyfill in nodeCompatJSSource), require('fs') where internal/nodefs
// has no port of libuv's file system.
func (r *Runtime) installFsPolyfillLocked() error {
	if err := r.registerFuncLocked("__go_read_file", func(args []any) (any, error) {
		if len(args) < 1 {
			return nil, fmt.Errorf("readFileSync: path required")
		}
		path, _ := args[0].(string)
		if err := r.perms.CheckRead(path); err != nil {
			return nodeFSDenied(err, "FileSystemRead", path), nil
		}
		return goReadFile(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_write_file", func(args []any) (any, error) {
		if len(args) < 2 {
			return nil, fmt.Errorf("writeFileSync: path and data required")
		}
		path, _ := args[0].(string)
		if err := r.perms.CheckWrite(path); err != nil {
			return nodeFSDenied(err, "FileSystemWrite", path), nil
		}
		return goWriteFile(args)
	}); err != nil {
		return err
	}
	// existsSync of a path the policy does not let the program read throws
	// ERR_ACCESS_DENIED, as Node's permission model does in ExistsSync.
	if err := r.registerFuncLocked("__go_file_exists", func(args []any) (any, error) {
		if failure := r.checkNodeFSPathArg(args, pathAccess{arg: 0, read: true}); failure != nil {
			return failure, nil
		}
		return goFileExists(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_mkdir", r.withNodeFSPathChecks(goMkdir, pathAccess{arg: 0, write: true})); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_mkdtemp", r.withNodeFSPathChecks(goMkdtemp, pathAccess{arg: 0, write: true})); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_readdir", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckRead(p); err != nil {
					return nodeFSDenied(err, "FileSystemRead", p), nil
				}
			}
		}
		return goReaddir(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_realpath", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckRead(p); err != nil {
					return nodeFSDenied(err, "FileSystemRead", p), nil
				}
			}
		}
		return goRealpath(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_access", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckRead(p); err != nil {
					return nodeFSDenied(err, "FileSystemRead", p), nil
				}
			}
		}
		return goAccess(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_copy_file", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckRead(p); err != nil {
					return nodeFSDenied(err, "FileSystemRead", p), nil
				}
			}
		}
		if len(args) >= 2 {
			if p, ok := args[1].(string); ok {
				if err := r.perms.CheckWrite(p); err != nil {
					return nodeFSDenied(err, "FileSystemWrite", p), nil
				}
			}
		}
		return goCopyFile(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_rm", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckWrite(p); err != nil {
					return nodeFSDenied(err, "FileSystemWrite", p), nil
				}
			}
		}
		return goRm(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_append_file", func(args []any) (any, error) {
		if len(args) >= 1 {
			if p, ok := args[0].(string); ok {
				if err := r.perms.CheckWrite(p); err != nil {
					return nodeFSDenied(err, "FileSystemWrite", p), nil
				}
			}
		}
		return goAppendFile(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_chmod", r.withNodeFSPathChecks(goChmod, pathAccess{arg: 0, write: true})); err != nil {
		return err
	}
	// Renaming makes a file readable at its new path: it needs read access
	// to the old path as well.
	if err := r.registerFuncLocked("__go_rename", r.withNodeFSPathChecks(goRename,
		pathAccess{arg: 0, read: true, write: true}, pathAccess{arg: 1, write: true})); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_cp_sync", r.withNodeFSPathChecks(r.goCpSync,
		pathAccess{arg: 0, read: true}, pathAccess{arg: 1, write: true})); err != nil {
		return err
	}
	// A symbolic link opens its target to whoever may use the link, so
	// making one needs read and write access to the target too.
	if err := r.registerFuncLocked("__go_symlink", func(args []any) (any, error) {
		if failure := r.checkNodeFSPathArg(args, pathAccess{arg: 1, write: true}); failure != nil {
			return failure, nil
		}
		if len(args) >= 2 {
			target, _ := args[0].(string)
			link, _ := args[1].(string)
			// The file system resolves a relative target below the
			// link's directory, each ".." after the links before it.
			target = symlinkTargetPath(target, link)
			if failure := r.checkNodeFSPathArg([]any{target}, pathAccess{arg: 0, read: true, write: true}); failure != nil {
				return failure, nil
			}
		}
		return goSymlink(args)
	}); err != nil {
		return err
	}
	if err := r.registerFuncLocked("__go_readlink", r.withNodeFSPathChecks(goReadlink, pathAccess{arg: 0, read: true})); err != nil {
		return err
	}
	return nil
}

func goReadFile(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("readFileSync: path required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("readFileSync: path must be string")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func goWriteFile(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("writeFileSync: path and data required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("writeFileSync: path must be string")
	}
	data, ok := args[1].([]byte)
	if !ok {
		return nil, fmt.Errorf("writeFileSync: data must be bytes")
	}
	return nil, os.WriteFile(path, data, 0o644)
}

func goFileExists(args []any) (any, error) {
	if len(args) < 1 {
		return false, nil
	}
	path, ok := args[0].(string)
	if !ok {
		return false, nil
	}
	_, err := os.Stat(path)
	return err == nil, nil
}

func goMkdir(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("mkdirSync: path required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("mkdirSync: path must be string")
	}
	return nil, os.MkdirAll(path, 0o755)
}

// goMkdtemp is fs.mkdtempSync(prefix): it creates a directory with mode
// 0700 whose path is the template prefix + "XXXXXX", as libuv makes it,
// with its X's random letters and digits, and returns the path. Like
// mkdtemp(3) there, on macOS and the BSDs every X the template ends with is
// random, so a prefix's own trailing X's are too; elsewhere the last six
// are.
func goMkdtemp(args []any) (any, error) {
	template := goFuncStringArg(args, 0) + "XXXXXX"
	stem := template[:len(template)-6]
	switch runtime.GOOS {
	case "darwin", "ios", "freebsd", "netbsd", "openbsd", "dragonfly":
		stem = strings.TrimRight(template, "X")
	}
	for attempt := 0; attempt < 100; attempt++ {
		path := stem + randomAlphanumeric(len(template)-len(stem))
		err := os.Mkdir(path, 0o700)
		if err == nil {
			return path, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, &os.PathError{Op: "mkdtemp", Path: template, Err: errors.Unwrap(err)}
		}
	}
	return nil, &os.PathError{Op: "mkdtemp", Path: template, Err: syscall.EEXIST}
}

// randomAlphanumeric returns n letters and digits, each equally likely.
func randomAlphanumeric(n int) string {
	const chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	name := make([]byte, 0, n)
	var random [16]byte
	for len(name) < n {
		rand.Read(random[:])
		for _, b := range random {
			// 248 is the largest multiple of 62 below 256: dropping the
			// bytes from it up keeps the characters equally likely.
			if b < 248 && len(name) < n {
				name = append(name, chars[b%62])
			}
		}
	}
	return string(name)
}

func goReaddir(args []any) (any, error) {
	if len(args) < 1 {
		return "[]", nil
	}
	path, ok := args[0].(string)
	if !ok {
		return "[]", nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	// Check if withFileTypes option is set.
	withFileTypes := false
	if len(args) > 1 {
		if s, ok := args[1].(string); ok && s == "true" {
			withFileTypes = true
		}
	}
	if withFileTypes {
		type dirent struct {
			Name      string `json:"name"`
			IsDir     bool   `json:"isDirectory"`
			IsFile    bool   `json:"isFile"`
			IsSymlink bool   `json:"isSymbolicLink"`
		}
		var result []dirent
		for _, e := range entries {
			isSymlink := e.Type()&os.ModeSymlink != 0
			result = append(result, dirent{
				Name:      e.Name(),
				IsDir:     e.IsDir(),
				IsFile:    !e.IsDir() && !isSymlink,
				IsSymlink: isSymlink,
			})
		}
		out, _ := json.Marshal(result)
		return string(out), nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	out, _ := json.Marshal(names)
	return string(out), nil
}

func goStat(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("stat: path required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("stat: path must be string")
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	isSymlink := info.Mode()&os.ModeSymlink != 0
	result := map[string]any{
		"isFile":         info.Mode().IsRegular(),
		"isDirectory":    info.IsDir(),
		"isSymbolicLink": isSymlink,
		"size":           info.Size(),
		"mtimeMs":        float64(info.ModTime().UnixMilli()),
		"mode":           int(info.Mode().Perm()),
	}
	out, _ := json.Marshal(result)
	return string(out), nil
}

func goAppendFile(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("appendFileSync: path and data required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("appendFileSync: path must be string")
	}
	data, ok := args[1].([]byte)
	if !ok {
		return nil, fmt.Errorf("appendFileSync: data must be bytes")
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	_, err = f.Write(data)
	return nil, err
}

func goRealpath(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("realpathSync: path required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("realpathSync: path must be string")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	return resolved, nil
}

func goAccess(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("accessSync: path required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("accessSync: path must be string")
	}
	_, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	return nil, nil
}

func goCopyFile(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("copyFileSync: src and dest required")
	}
	src, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("copyFileSync: src must be string")
	}
	dst, ok := args[1].(string)
	if !ok {
		return nil, fmt.Errorf("copyFileSync: dest must be string")
	}
	in, err := os.Open(src)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return nil, err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return nil, err
	}
	return nil, nil
}

func goRm(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("rmSync: path required")
	}
	path, ok := args[0].(string)
	if !ok {
		return nil, fmt.Errorf("rmSync: path must be string")
	}
	recursive := false
	if len(args) > 1 {
		if s, ok := args[1].(string); ok && s == "true" {
			recursive = true
		}
	}
	if recursive {
		return nil, os.RemoveAll(path)
	}
	return nil, os.Remove(path)
}

func goChmod(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("chmodSync: path and mode required")
	}
	path, _ := args[0].(string)
	mode, _ := args[1].(float64)
	return nil, os.Chmod(path, os.FileMode(int(mode)))
}

func goSymlink(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("symlinkSync: target and path required")
	}
	target, _ := args[0].(string)
	link, _ := args[1].(string)
	return nil, os.Symlink(target, link)
}

func goReadlink(args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("readlinkSync: path required")
	}
	path, _ := args[0].(string)
	return os.Readlink(path)
}

func goRename(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("renameSync: oldPath and newPath required")
	}
	oldPath, _ := args[0].(string)
	newPath, _ := args[1].(string)
	return nil, os.Rename(oldPath, newPath)
}

// goCpSync copies a file or a tree. A link in either tree can lead out of
// what the policy allows, and the copy follows links to files in src and any
// link in dest, so each entry is checked.
func (r *Runtime) goCpSync(args []any) (any, error) {
	if len(args) < 2 {
		return nil, fmt.Errorf("cpSync: src and dest required")
	}
	src, _ := args[0].(string)
	dest, _ := args[1].(string)

	var denied []any
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		denied = r.checkNodeFSPathArg([]any{p, target}, pathAccess{arg: 0, read: true})
		if denied == nil {
			denied = r.checkNodeFSPathArg([]any{p, target}, pathAccess{arg: 1, write: true})
		}
		if denied != nil {
			return filepath.SkipAll
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sf, err := os.Open(p)
		if err != nil {
			return err
		}
		defer sf.Close()
		df, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		defer df.Close()
		_, err = io.Copy(df, sf)
		return err
	})
	if denied != nil {
		return denied, nil
	}
	return nil, err
}
