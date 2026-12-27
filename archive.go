package ramune

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type archiveOpts struct {
	Files  []string `json:"files"`
	Output string   `json:"output"`
	Gzip   bool     `json:"gzip"`
	Cwd    string   `json:"cwd"`
}

type extractOpts struct {
	Input  string `json:"input"`
	Output string `json:"output"`
	Gzip   bool   `json:"gzip"`
}

// goBunArchiveTar runs Bun.Archive.tar. Under a policy that restricts files,
// it reads only files the policy lets scripts read and writes only an output
// they may write.
func goBunArchiveTar(perms *Permissions, args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("Archive.tar: options required")
	}
	optsJSON, _ := args[0].(string)
	var opts archiveOpts
	if err := json.Unmarshal([]byte(optsJSON), &opts); err != nil {
		return nil, fmt.Errorf("Archive.tar: %w", err)
	}
	if len(opts.Files) == 0 {
		return nil, fmt.Errorf("Archive.tar: files required")
	}
	if opts.Output != "" {
		if err := perms.CheckWrite(opts.Output); err != nil {
			return nil, err
		}
	}

	var buf bytes.Buffer
	var w io.WriteCloser = &nopWriteCloser{&buf}
	if opts.Gzip {
		w = gzip.NewWriter(&buf)
	}
	tw := tar.NewWriter(w)
	defer tw.Close()
	defer w.Close()

	cwd := opts.Cwd
	if cwd == "" {
		cwd = "."
	}

	for _, f := range opts.Files {
		path := f
		if !filepath.IsAbs(path) {
			path = filepath.Join(cwd, path)
		}
		if err := perms.CheckRead(path); err != nil {
			return nil, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return nil, err
		}
		hdr.Name = f
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if !info.IsDir() {
			fh, err := os.Open(path)
			if err != nil {
				return nil, err
			}
			_, copyErr := io.Copy(tw, fh)
			fh.Close()
			if copyErr != nil {
				return nil, copyErr
			}
		}
	}
	tw.Close()
	w.Close()

	if opts.Output != "" {
		return nil, os.WriteFile(opts.Output, buf.Bytes(), 0644)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// safePath checks that target stays within baseDir after cleaning.
func safePath(target, baseDir string) bool {
	cleanTarget := filepath.Clean(target)
	cleanBase := filepath.Clean(baseDir) + string(filepath.Separator)
	return strings.HasPrefix(cleanTarget+string(filepath.Separator), cleanBase)
}

// goBunArchiveUntar runs Bun.Archive.untar. Under a policy that restricts
// files, it reads only an input the policy lets scripts read and writes only
// files they may write.
func goBunArchiveUntar(perms *Permissions, args []any) (any, error) {
	if len(args) < 1 {
		return nil, fmt.Errorf("Archive.untar: options required")
	}
	optsJSON, _ := args[0].(string)
	var opts extractOpts
	if err := json.Unmarshal([]byte(optsJSON), &opts); err != nil {
		return nil, fmt.Errorf("Archive.untar: %w", err)
	}

	var data []byte
	var err error
	if opts.Input != "" {
		if err := perms.CheckRead(opts.Input); err != nil {
			return nil, err
		}
		data, err = os.ReadFile(opts.Input)
		if err != nil {
			return nil, err
		}
	} else if len(args) >= 2 {
		b64, _ := args[1].(string)
		data, err = base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, err
		}
	} else {
		return nil, fmt.Errorf("Archive.untar: input required")
	}

	var r io.Reader = bytes.NewReader(data)
	if opts.Gzip {
		gr, err := gzip.NewReader(r)
		if err != nil {
			return nil, err
		}
		defer gr.Close()
		r = gr
	}

	outDir := opts.Output
	if outDir == "" {
		outDir = "."
	}
	absOutDir, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	if err := perms.CheckWrite(absOutDir); err != nil {
		return nil, err
	}

	tr := tar.NewReader(r)
	var files []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		target := filepath.Join(absOutDir, hdr.Name)
		if !safePath(target, absOutDir) {
			continue
		}
		// A link in the output directory can lead out of what scripts may
		// write.
		if err := perms.CheckWrite(target); err != nil {
			return nil, err
		}
		if hdr.Typeflag == tar.TypeDir {
			os.MkdirAll(target, 0755)
			continue
		}
		os.MkdirAll(filepath.Dir(target), 0755)
		fh, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode))
		if err != nil {
			return nil, err
		}
		_, copyErr := io.Copy(fh, tr)
		fh.Close()
		if copyErr != nil {
			return nil, copyErr
		}
		files = append(files, hdr.Name)
	}
	out, _ := json.Marshal(files)
	return string(out), nil
}

type nopWriteCloser struct{ io.Writer }

func (n *nopWriteCloser) Close() error { return nil }

func (r *Runtime) installArchive() error {
	if err := r.registerFuncLocked("__go_bun_archive_tar", func(args []any) (any, error) {
		return goBunArchiveTar(r.perms, args)
	}); err != nil {
		return err
	}
	return r.registerFuncLocked("__go_bun_archive_untar", func(args []any) (any, error) {
		return goBunArchiveUntar(r.perms, args)
	})
}
