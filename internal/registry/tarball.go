package registry

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// integrity checks a tarball against its Subresource Integrity string as
// ssri does (the strongest algorithm it names, any of its digests of
// that algorithm), or against the registry's sha1 shasum without one.
type integrity struct {
	algo string
	want [][]byte
	h    hash.Hash
}

var sriAlgorithms = []struct {
	name string
	new  func() hash.Hash
}{
	{"sha512", sha512.New},
	{"sha384", sha512.New384},
	{"sha256", sha256.New},
	{"sha1", sha1.New},
}

func newIntegrity(sri, shasum string) (*integrity, error) {
	if strings.TrimSpace(sri) != "" {
		digests := map[string][][]byte{}
		for _, field := range strings.Fields(sri) {
			algo, b64, ok := strings.Cut(field, "-")
			if !ok {
				continue
			}
			b64, _, _ = strings.Cut(b64, "?")
			d, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				continue
			}
			digests[algo] = append(digests[algo], d)
		}
		for _, a := range sriAlgorithms {
			if want := digests[a.name]; len(want) > 0 {
				return &integrity{algo: a.name, want: want, h: a.new()}, nil
			}
		}
		return nil, fmt.Errorf("integrity %q names no algorithm Ramune supports", sri)
	}
	if shasum != "" {
		d, err := hex.DecodeString(shasum)
		if err != nil {
			return nil, fmt.Errorf("invalid shasum %q", shasum)
		}
		return &integrity{algo: "sha1", want: [][]byte{d}, h: sha1.New()}, nil
	}
	return nil, nil
}

func (i *integrity) Write(p []byte) (int, error) { return i.h.Write(p) }

func (i *integrity) verify() error {
	sum := i.h.Sum(nil)
	for _, w := range i.want {
		if bytes.Equal(sum, w) {
			return nil
		}
	}
	return fmt.Errorf("integrity check failed (%s-%s does not match)", i.algo, base64.StdEncoding.EncodeToString(sum))
}

// extractPackage downloads n's tarball into dst, as pacote unpacks one:
// the first path component is stripped, links and special files are
// skipped, entries that would leave dst are refused, files get the
// tarball's mode made owner read-writable (and executable for the
// package's bins) under the usual 022 umask, and a .gitignore becomes the
// .npmignore it was before packing. The tarball must match its integrity
// before the caller moves dst into place.
func extractPackage(ctx context.Context, c *client, n *node, dst string) error {
	check, err := newIntegrity(n.integrity, n.m.Shasum)
	if err != nil {
		return fmt.Errorf("%s@%s: %w", n.pkgName(), n.version(), err)
	}
	// arborist extracts name@resolved, name being the directory's: that
	// name's scope picks the registry whose credentials the tarball's host
	// may get.
	body, err := c.openTarball(ctx, n.resolved, n.name)
	if err != nil {
		return fmt.Errorf("%s@%s: %w", n.pkgName(), n.version(), err)
	}
	defer body.Close()
	var src io.Reader = body
	if check != nil {
		src = io.TeeReader(body, check)
	}
	br := bufio.NewReaderSize(src, 64<<10)
	if err := untar(br, dst, n.m.Bin); err != nil {
		return fmt.Errorf("%s@%s: %w", n.pkgName(), n.version(), err)
	}
	// The integrity covers the whole file, padding included.
	if _, err := io.Copy(io.Discard, br); err != nil {
		return fmt.Errorf("%s@%s: %w", n.pkgName(), n.version(), err)
	}
	if check != nil {
		if err := check.verify(); err != nil {
			return fmt.Errorf("%s@%s from %s: %w", n.pkgName(), n.version(), n.resolved, err)
		}
	}
	return nil
}

func untar(br *bufio.Reader, dst string, bin map[string]string) error {
	var r io.Reader = br
	if magic, err := br.Peek(2); err == nil && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		r = gz
	}
	binTargets := map[string]bool{}
	for _, t := range bin {
		binTargets[t] = true
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	sawNpmignore := map[string]bool{}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the tarball: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeCont {
			continue
		}
		name := strings.TrimLeft(strings.ReplaceAll(hdr.Name, `\`, "/"), "/")
		_, rel, ok := strings.Cut(name, "/")
		if !ok || rel == "" {
			continue
		}
		parts := strings.Split(rel, "/")
		bad := false
		for _, p := range parts {
			if p == ".." {
				bad = true
			}
		}
		if bad {
			continue
		}
		rel = path.Clean(rel)
		if rel == "." || strings.HasPrefix(rel, "../") {
			continue
		}
		switch path.Base(rel) {
		case ".npmignore":
			sawNpmignore[rel] = true
		case ".gitignore":
			ni := strings.TrimSuffix(rel, ".gitignore") + ".npmignore"
			if sawNpmignore[ni] {
				continue
			}
			rel = ni
		}
		mode := (os.FileMode(hdr.Mode).Perm()|0o666)&^0o022 | 0o600
		if binTargets[rel] {
			mode |= 0o111
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, tr); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
}
