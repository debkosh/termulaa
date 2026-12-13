package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

// pkg installs Termux's packages into the Android app's own prefix
// (docs/phone-agent.md). Android forbids executing files an app wrote, so
// each program runs through /system/bin/linker64, from a shell function in
// $PREFIX/etc/termulaa-pkg.sh that the app's ~/.profile sources.
const (
	termuxRepo   = "https://packages.termux.dev/apt/termux-main"
	termuxPrefix = "data/data/com.termux/files/usr/"
	pkgIndexAge  = 24 * time.Hour
	linker       = "/system/bin/linker64"
)

type debPackage struct {
	Name, Version, Depends, Filename, SHA256 string
}

var pkgHTTP = &http.Client{Timeout: 5 * time.Minute}

var errFetch = errors.New("could not download")

func runPkg(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, helpPkg)
		return exitUsage
	}
	prefix := os.Getenv("PREFIX")
	if prefix == "" {
		fmt.Fprintln(stderr, "termulaa pkg: PREFIX is not set; pkg runs on a phone paired through the termulaa app")
		return 1
	}
	p := &pkgStore{prefix: prefix, out: stdout}
	var err error
	switch args[0] {
	case "install":
		if len(args) < 2 {
			fmt.Fprint(stderr, helpPkg)
			return exitUsage
		}
		err = p.install(args[1:])
	case "remove", "uninstall":
		if len(args) < 2 {
			fmt.Fprint(stderr, helpPkg)
			return exitUsage
		}
		err = p.remove(args[1:])
	case "list":
		err = p.list()
	case "update":
		_, err = p.index(true)
	default:
		fmt.Fprint(stderr, helpPkg)
		return exitUsage
	}
	if err != nil {
		fmt.Fprintf(stderr, "termulaa pkg: %v\n", err)
		if errors.Is(err, errFetch) {
			return exitTransport
		}
		return 1
	}
	return 0
}

type pkgStore struct {
	prefix string
	out    io.Writer
}

func (p *pkgStore) stateDir() string { return filepath.Join(p.prefix, "var/lib/termulaa-pkg") }

func (p *pkgStore) recordPath(name string) string {
	return filepath.Join(p.stateDir(), "installed", name)
}

// index returns the repository's package list, fetched again once a day.
func (p *pkgStore) index(refresh bool) (map[string]debPackage, error) {
	path := filepath.Join(p.stateDir(), "Packages")
	if st, err := os.Stat(path); refresh || err != nil || time.Since(st.ModTime()) > pkgIndexAge {
		fmt.Fprintln(p.out, "Fetching the package list…")
		data, err := pkgGet(termuxRepo + "/dists/stable/main/binary-aarch64/Packages")
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(p.stateDir(), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return nil, err
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parsePackages(f)
}

func parsePackages(r io.Reader) (map[string]debPackage, error) {
	pkgs := map[string]debPackage{}
	var cur debPackage
	flush := func() {
		if cur.Name != "" {
			pkgs[cur.Name] = cur
		}
		cur = debPackage{}
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		k, v, ok := strings.Cut(line, ": ")
		if !ok || strings.HasPrefix(line, " ") {
			continue
		}
		switch k {
		case "Package":
			cur.Name = v
		case "Version":
			cur.Version = v
		case "Depends", "Pre-Depends":
			if cur.Depends != "" {
				cur.Depends += ", "
			}
			cur.Depends += v
		case "Filename":
			cur.Filename = v
		case "SHA256":
			cur.SHA256 = v
		}
	}
	flush()
	return pkgs, sc.Err()
}

// resolve lists names and everything they depend on, dependencies first.
func resolve(pkgs map[string]debPackage, names []string) ([]debPackage, error) {
	var order []debPackage
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if seen[name] {
			return nil
		}
		seen[name] = true
		pk, ok := pkgs[name]
		if !ok {
			return fmt.Errorf("no package named %q", name)
		}
		for _, dep := range strings.Split(pk.Depends, ",") {
			alt := ""
			for _, choice := range strings.Split(dep, "|") {
				n := strings.TrimSpace(strings.SplitN(strings.TrimSpace(choice), " ", 2)[0])
				if _, ok := pkgs[n]; ok {
					alt = n
					break
				}
			}
			if alt != "" {
				if err := visit(alt); err != nil {
					return err
				}
			}
		}
		order = append(order, pk)
		return nil
	}
	for _, n := range names {
		if err := visit(n); err != nil {
			return nil, err
		}
	}
	return order, nil
}

func (p *pkgStore) installedVersion(name string) string {
	data, err := os.ReadFile(p.recordPath(name))
	if err != nil {
		return ""
	}
	v, _, _ := strings.Cut(string(data), "\n")
	return v
}

func (p *pkgStore) install(names []string) error {
	pkgs, err := p.index(false)
	if err != nil {
		return err
	}
	order, err := resolve(pkgs, names)
	if err != nil {
		return err
	}
	for _, pk := range order {
		if p.installedVersion(pk.Name) == pk.Version {
			continue
		}
		fmt.Fprintf(p.out, "Installing %s %s\n", pk.Name, pk.Version)
		deb, err := pkgGet(termuxRepo + "/" + pk.Filename)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(deb)
		if hex.EncodeToString(sum[:]) != pk.SHA256 {
			return fmt.Errorf("%s: checksum does not match the package list", pk.Name)
		}
		files, err := extractDeb(deb, p.prefix)
		if err != nil {
			return fmt.Errorf("%s: %w", pk.Name, err)
		}
		if err := os.MkdirAll(filepath.Dir(p.recordPath(pk.Name)), 0o755); err != nil {
			return err
		}
		record := pk.Version + "\n" + strings.Join(files, "\n") + "\n"
		if err := os.WriteFile(p.recordPath(pk.Name), []byte(record), 0o644); err != nil {
			return err
		}
	}
	return p.writeWrappers()
}

func (p *pkgStore) remove(names []string) error {
	for _, name := range names {
		data, err := os.ReadFile(p.recordPath(name))
		if err != nil {
			return fmt.Errorf("%s is not installed", name)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		for _, f := range lines[1:] {
			os.Remove(filepath.Join(p.prefix, f))
		}
		os.Remove(p.recordPath(name))
		fmt.Fprintf(p.out, "Removed %s\n", name)
	}
	return p.writeWrappers()
}

func (p *pkgStore) list() error {
	entries, _ := os.ReadDir(filepath.Join(p.stateDir(), "installed"))
	for _, e := range entries {
		fmt.Fprintf(p.out, "%s %s\n", e.Name(), p.installedVersion(e.Name()))
	}
	return nil
}

var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// writeWrappers gives every program in $PREFIX/bin a shell function of its name.
func (p *pkgStore) writeWrappers() error {
	bin := filepath.Join(p.prefix, "bin")
	entries, _ := os.ReadDir(bin)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# Written by termulaa pkg.\n")
	for _, name := range names {
		if !shellName.MatchString(name) {
			continue
		}
		head := make([]byte, 128)
		f, err := os.Open(filepath.Join(bin, name))
		if err != nil {
			continue
		}
		n, _ := io.ReadFull(f, head)
		f.Close()
		head = head[:n]
		switch {
		case bytes.HasPrefix(head, []byte("\x7fELF")):
			fmt.Fprintf(&b, "%s() { LD_LIBRARY_PATH=\"$PREFIX/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}\" %s \"$PREFIX/bin/%s\" \"$@\"; }\n", name, linker, name)
		case bytes.HasPrefix(head, []byte("#!")) && bytes.Contains(bytes.SplitN(head, []byte("\n"), 2)[0], []byte("/sh")):
			fmt.Fprintf(&b, "%s() { /system/bin/sh \"$PREFIX/bin/%s\" \"$@\"; }\n", name, name)
		}
	}
	path := filepath.Join(p.prefix, "etc", "termulaa-pkg.sh")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

func pkgGet(url string) ([]byte, error) {
	resp, err := pkgHTTP.Get(url)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %v", errFetch, url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w %s: %s", errFetch, url, resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %v", errFetch, url, err)
	}
	return data, nil
}

// extractDeb unpacks a .deb's files under Termux's prefix into prefix and
// returns their paths relative to it.
func extractDeb(deb []byte, prefix string) ([]string, error) {
	data, name, err := arMember(deb, "data.tar")
	if err != nil {
		return nil, err
	}
	var r io.Reader = bytes.NewReader(data)
	switch {
	case strings.HasSuffix(name, ".xz"):
		if r, err = xz.NewReader(r); err != nil {
			return nil, err
		}
	case strings.HasSuffix(name, ".gz"):
		if r, err = gzip.NewReader(r); err != nil {
			return nil, err
		}
	case name != "data.tar":
		return nil, fmt.Errorf("unsupported %s", name)
	}
	var files []string
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		rel, ok := strings.CutPrefix(strings.TrimPrefix(h.Name, "./"), termuxPrefix)
		if !ok || rel == "" || strings.Contains(rel, "..") {
			continue
		}
		dst := filepath.Join(prefix, rel)
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(dst, 0o755)
		case tar.TypeReg:
			err = writeFile(dst, tr, h.FileInfo().Mode().Perm())
		case tar.TypeSymlink:
			target := h.Linkname
			if t, ok := strings.CutPrefix(target, "/"+termuxPrefix); ok {
				target = filepath.Join(prefix, t)
			}
			os.MkdirAll(filepath.Dir(dst), 0o755)
			os.Remove(dst)
			err = os.Symlink(target, dst)
		case tar.TypeLink:
			src, _ := strings.CutPrefix(strings.TrimPrefix(h.Linkname, "./"), termuxPrefix)
			os.MkdirAll(filepath.Dir(dst), 0o755)
			os.Remove(dst)
			err = os.Link(filepath.Join(prefix, src), dst)
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeDir {
			files = append(files, rel)
		}
	}
}

func writeFile(dst string, r io.Reader, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	os.Remove(dst)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o200)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// arMember returns the first member of an ar archive whose name starts with want.
func arMember(ar []byte, want string) ([]byte, string, error) {
	const magic = "!<arch>\n"
	if !bytes.HasPrefix(ar, []byte(magic)) {
		return nil, "", errors.New("not a .deb (ar) archive")
	}
	off := len(magic)
	for off+60 <= len(ar) {
		hdr := ar[off : off+60]
		name := strings.TrimRight(strings.TrimSpace(string(hdr[0:16])), "/")
		var size int
		if _, err := fmt.Sscanf(strings.TrimSpace(string(hdr[48:58])), "%d", &size); err != nil {
			return nil, "", fmt.Errorf("bad ar header: %w", err)
		}
		off += 60
		if off+size > len(ar) {
			return nil, "", errors.New("truncated ar archive")
		}
		if strings.HasPrefix(name, want) {
			return ar[off : off+size], name, nil
		}
		off += size + size%2
	}
	return nil, "", fmt.Errorf("no %s in the archive", want)
}
