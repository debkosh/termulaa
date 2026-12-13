package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
)

const testIndex = `Package: curl
Version: 8.24.0
Depends: libcurl (>= 8.24.0), zlib
Filename: pool/main/c/curl/curl_8.24.0_aarch64.deb
SHA256: aa

Package: libcurl
Version: 8.24.0
Depends: openssl | libressl, zlib
Filename: pool/main/libc/libcurl/libcurl_8.24.0_aarch64.deb
SHA256: bb

Package: openssl
Version: 1:3.6.5
Filename: pool/main/o/openssl/openssl.deb
SHA256: cc

Package: zlib
Version: 1.4
Filename: pool/main/z/zlib/zlib_1.4_aarch64.deb
SHA256: dd
`

func TestResolveOrdersDependenciesFirst(t *testing.T) {
	pkgs, err := parsePackages(strings.NewReader(testIndex))
	if err != nil {
		t.Fatal(err)
	}
	order, err := resolve(pkgs, []string{"curl"})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range order {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, " "); got != "openssl zlib libcurl curl" {
		t.Fatalf("order = %q", got)
	}
	if _, err := resolve(pkgs, []string{"nope"}); err == nil {
		t.Fatal("an unknown package resolved")
	}
}

func TestExtractDebUnpacksTermuxPrefix(t *testing.T) {
	var data bytes.Buffer
	zw, err := xz.NewWriter(&data)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)
	add := func(h *tar.Header, body string) {
		h.Size = int64(len(body))
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	add(&tar.Header{Name: "./data/data/com.termux/files/usr/bin/", Typeflag: tar.TypeDir, Mode: 0o755}, "")
	add(&tar.Header{Name: "./data/data/com.termux/files/usr/bin/curl", Typeflag: tar.TypeReg, Mode: 0o755}, "\x7fELF-curl")
	add(&tar.Header{Name: "./data/data/com.termux/files/usr/bin/wcurl", Typeflag: tar.TypeReg, Mode: 0o755}, "#!/data/data/com.termux/files/usr/bin/sh\necho hi\n")
	add(&tar.Header{Name: "./data/data/com.termux/files/usr/lib/libz.so", Typeflag: tar.TypeSymlink, Linkname: "/data/data/com.termux/files/usr/lib/libz.so.1"}, "")
	add(&tar.Header{Name: "./etc/outside", Typeflag: tar.TypeReg, Mode: 0o644}, "skipped")
	tw.Close()
	zw.Close()

	deb := arArchive(t, map[string][]byte{"debian-binary": []byte("2.0\n"), "data.tar.xz": data.Bytes()})
	prefix := t.TempDir()
	files, err := extractDeb(deb, prefix)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(files, " "); got != "bin/curl bin/wcurl lib/libz.so" {
		t.Fatalf("files = %q", got)
	}
	if target, _ := os.Readlink(filepath.Join(prefix, "lib/libz.so")); target != filepath.Join(prefix, "lib/libz.so.1") {
		t.Fatalf("symlink target = %q, want it inside the prefix", target)
	}

	p := &pkgStore{prefix: prefix, out: &bytes.Buffer{}}
	if err := p.writeWrappers(); err != nil {
		t.Fatal(err)
	}
	sh, _ := os.ReadFile(filepath.Join(prefix, "etc/termulaa-pkg.sh"))
	if !strings.Contains(string(sh), `curl() { LD_LIBRARY_PATH="$PREFIX/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" /system/bin/linker64 "$PREFIX/bin/curl" "$@"; }`) ||
		!strings.Contains(string(sh), `wcurl() { /system/bin/sh "$PREFIX/bin/wcurl" "$@"; }`) {
		t.Fatalf("wrappers:\n%s", sh)
	}
}

func arArchive(t *testing.T, members map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("!<arch>\n")
	for _, name := range []string{"debian-binary", "data.tar.xz"} {
		body := members[name]
		fmt.Fprintf(&b, "%-16s%-12s%-6s%-6s%-8s%-10d`\n", name+"/", "0", "0", "0", "100644", len(body))
		b.Write(body)
		if len(body)%2 == 1 {
			b.WriteByte('\n')
		}
	}
	return b.Bytes()
}
