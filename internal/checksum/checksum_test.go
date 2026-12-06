// SPDX-License-Identifier: GPL-3.0-or-later

package checksum

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Digests of "hello world" as Cloud Storage reports them.
const (
	helloMD5    = "XrY7u+Ae7tCTyyK7j1rNww=="
	helloCRC32C = "yZRlqg=="
)

func TestFromHeader(t *testing.T) {
	h := http.Header{}
	h.Add("X-Goog-Hash", "crc32c="+helloCRC32C)
	h.Add("X-Goog-Hash", "md5="+helloMD5)
	if got := FromHeader(h); got != (Sums{MD5: helloMD5, CRC32C: helloCRC32C}) {
		t.Errorf("repeated headers: %+v", got)
	}

	h = http.Header{"X-Goog-Hash": {"crc32c=" + helloCRC32C + ", md5=" + helloMD5}}
	if got := FromHeader(h); got != (Sums{MD5: helloMD5, CRC32C: helloCRC32C}) {
		t.Errorf("comma-separated: %+v", got)
	}

	h = http.Header{"X-Goog-Hash": {"md5=not-base64!, crc32c=AAAA, sha1=" + helloMD5}}
	if got := FromHeader(h); !got.IsZero() {
		t.Errorf("malformed values accepted: %+v", got)
	}

	// Digests of the stored bytes say nothing about a body that Cloud Storage
	// decompresses on the way.
	for enc, want := range map[string]Sums{"gzip": {}, "identity": {CRC32C: helloCRC32C}} {
		h = http.Header{"X-Goog-Hash": {"crc32c=" + helloCRC32C}, "X-Goog-Stored-Content-Encoding": {enc}}
		if got := FromHeader(h); got != want {
			t.Errorf("stored %s: %+v, want %+v", enc, got, want)
		}
	}
}

func TestHasher(t *testing.T) {
	for _, want := range []Sums{{MD5: helloMD5}, {CRC32C: helloCRC32C}, {MD5: helloMD5, CRC32C: helloCRC32C}} {
		h := NewHasher(want)
		h.Write([]byte("hello "))
		h.Write([]byte("world"))
		if err := h.Verify(); err != nil {
			t.Errorf("%+v: %v", want, err)
		}
	}

	h := NewHasher(Sums{MD5: helloMD5, CRC32C: helloCRC32C})
	h.Write([]byte("hello World"))
	if err := h.Verify(); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Errorf("altered content verified: %v", err)
	}
}

func TestVerifyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.iso")
	if err := os.WriteFile(path, []byte("hello world"), 0644); err != nil {
		t.Fatal(err)
	}
	want := Sums{MD5: helloMD5, CRC32C: helloCRC32C}
	if err := VerifyFile(context.Background(), path, want); err != nil {
		t.Error(err)
	}
	if err := os.WriteFile(path, []byte("hello worl"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(context.Background(), path, want); err == nil {
		t.Error("truncated file verified")
	}
}
