// SPDX-License-Identifier: GPL-3.0-or-later

// Package checksum verifies downloads against the digests Google sends with
// them in the X-Goog-Hash response header. Those cover the stored object's
// exact bytes, so a match proves the file on disk is what Google holds —
// archive or not.
package checksum

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"hash"
	"hash/crc32"
	"io"
	"net/http"
	"os"
	"strings"
)

// Sums holds the base64 digests from X-Goog-Hash. Either may be empty:
// composite objects, which Takeout archives are, carry only a CRC32C.
type Sums struct {
	MD5    string `json:"md5,omitempty"`
	CRC32C string `json:"crc32c,omitempty"`
}

func (s Sums) IsZero() bool { return s.MD5 == "" && s.CRC32C == "" }

// FromHeader reads X-Goog-Hash, which may be repeated or comma-separated
// ("crc32c=n03x6A==,md5=Ojk9c3dhfxgoKVVHYwFbHQ=="). Values that don't decode
// to a digest of the right length are ignored rather than trusted, and so are
// the digests of an object stored compressed: they cover the compressed bytes,
// and Cloud Storage may decompress it on the way here.
func FromHeader(h http.Header) Sums {
	var s Sums
	if enc := h.Get("X-Goog-Stored-Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
		return s
	}
	for _, v := range h.Values("X-Goog-Hash") {
		for _, kv := range strings.Split(v, ",") {
			k, val, ok := strings.Cut(strings.TrimSpace(kv), "=")
			if !ok {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(val)
			if err != nil {
				continue
			}
			switch {
			case strings.EqualFold(k, "md5") && len(raw) == md5.Size:
				s.MD5 = val
			case strings.EqualFold(k, "crc32c") && len(raw) == crc32.Size:
				s.CRC32C = val
			}
		}
	}
	return s
}

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// Hasher computes the digests named in want over everything written to it.
type Hasher struct {
	want Sums
	md5  hash.Hash
	crc  hash.Hash32
}

func NewHasher(want Sums) *Hasher {
	h := &Hasher{want: want}
	if want.MD5 != "" {
		h.md5 = md5.New()
	}
	if want.CRC32C != "" {
		h.crc = crc32.New(castagnoli)
	}
	return h
}

func (h *Hasher) Write(p []byte) (int, error) {
	if h.md5 != nil {
		h.md5.Write(p)
	}
	if h.crc != nil {
		h.crc.Write(p)
	}
	return len(p), nil
}

// Verify compares the computed digests against the expected ones.
func (h *Hasher) Verify() error {
	if h.md5 != nil {
		if got := base64.StdEncoding.EncodeToString(h.md5.Sum(nil)); got != h.want.MD5 {
			return fmt.Errorf("MD5 mismatch: file has %s, Google's X-Goog-Hash says %s", got, h.want.MD5)
		}
	}
	if h.crc != nil {
		if got := base64.StdEncoding.EncodeToString(h.crc.Sum(nil)); got != h.want.CRC32C {
			return fmt.Errorf("CRC32C mismatch: file has %s, Google's X-Goog-Hash says %s", got, h.want.CRC32C)
		}
	}
	return nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// VerifyFile hashes the file at path and compares it against want.
func VerifyFile(ctx context.Context, path string, want Sums) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := NewHasher(want)
	if _, err := io.CopyBuffer(h, &ctxReader{ctx, f}, make([]byte, 1<<20)); err != nil {
		return err
	}
	return h.Verify()
}
