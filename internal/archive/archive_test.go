package archive

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnpacksWhatItPacked(t *testing.T) {
	t.Parallel()
	contents := []byte(strings.Repeat("insert into books values (1);\n", 100_000))
	for _, format := range []Format{Gzip, Zstandard} {
		t.Run(string(format), func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(zstdProgram); format == Zstandard && err != nil {
				t.Skip("zstd isn't installed")
			}
			directory := t.TempDir()
			source := filepath.Join(directory, "dump.sql")
			if err := os.WriteFile(source, contents, 0o600); err != nil {
				t.Fatal(err)
			}

			packed, err := createAs(t.Context(), source, format)
			if err != nil {
				t.Fatal(err)
			}
			unpacked, err := ExtractDump(t.Context(), packed, directory)
			if err != nil {
				t.Fatal(err)
			}

			if got, err := os.ReadFile(unpacked); err != nil || !bytes.Equal(got, contents) {
				t.Fatalf("got %d bytes, %v", len(got), err)
			}
			if info, err := os.Stat(packed); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("others can read the archive: %v, %v", info.Mode(), err)
			}

			cut, _ := os.ReadFile(packed)
			if err := os.WriteFile(packed, cut[:len(cut)/2], 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := ExtractDump(t.Context(), packed, directory); err == nil {
				t.Fatal("a cut off archive was accepted")
			}
		})
	}
}
