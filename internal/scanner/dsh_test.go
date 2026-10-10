package scanner

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"vibecockpit/internal/provider"
)

func TestScanCompressedDSHIncludesToolSecrets(t *testing.T) {
	key := "ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdef1234"
	// HTML escaping would grow this valid source row beyond the scanner's
	// record limit, preventing the later secret from ever being inspected.
	raw := `{"type":"session","version":4,"id":"session-test","cwd":"/test","createdAt":1700000000000,"isSeeded":false,"delegationDepth":0}` + "\n" +
		`{"type":"tool/result","seq":0,"time":1700000000001,"data":{"content":"` + strings.Repeat("<", 2*1024*1024) + `"},"surfaceOp":"append"}` + "\n" +
		`{"type":"tool/result","seq":1,"time":1700000000002,"data":{"content":"` + key + `"},"surfaceOp":"append"}` + "\n"
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	packed := enc.EncodeAll([]byte(raw), nil)
	enc.Close()
	path := filepath.Join(t.TempDir(), "session.v4.jsonl.zstd")
	if err := os.WriteFile(path, packed, 0600); err != nil {
		t.Fatal(err)
	}
	s := &Scanner{rules: []rule{{id: "github-pat", pattern: regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`), keywords: []string{"ghp_"}}}}
	s.scanSession(context.Background(), provider.Session{ID: "session-test", Provider: "dsh", DataPath: path})
	if s.status.FilesScanned != 1 || len(s.status.Findings) != 1 {
		t.Fatalf("compressed secrets not scanned: %d files, %d findings", s.status.FilesScanned, len(s.status.Findings))
	}
	if strings.Contains(s.status.Findings[0].Match, key) {
		t.Fatal("finding exposes original key")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(packed) {
		t.Fatal("source modified")
	}
}
