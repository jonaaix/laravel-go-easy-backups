package archive

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestUnpacksWhatItPacked(t *testing.T) {
	t.Parallel()
	contents := []byte(strings.Repeat("insert into books values (1);\n", 100_000))
	for _, format := range []Format{Gzip, Zstandard, Zip} {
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

			packed, err := createAs(t.Context(), source, []Entry{{Path: source, Name: "dump.sql"}}, "", format)
			if err != nil {
				t.Fatal(err)
			}
			unpacked, err := ExtractDump(t.Context(), packed, directory, "")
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
			if _, err := ExtractDump(t.Context(), packed, directory, ""); err == nil {
				t.Fatal("a cut off archive was accepted")
			}
		})
	}
}

func TestNeedsTheRightPassword(t *testing.T) {
	t.Parallel()
	contents := []byte(strings.Repeat("insert into books values (1);\n", 10_000))
	directory := t.TempDir()
	source := filepath.Join(directory, "dump.sql")
	if err := os.WriteFile(source, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	packed, err := Create(t.Context(), source, []Entry{{Path: source, Name: "dump.sql"}}, "pässword")
	if err != nil {
		t.Fatal(err)
	}

	unpacked, err := ExtractDump(t.Context(), packed, directory, "pässword")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(unpacked); !bytes.Equal(got, contents) {
		t.Fatalf("got %d bytes", len(got))
	}
	for password, message := range map[string]string{"": "needs a password", "wrong": "password for the backup is wrong"} {
		if _, err := ExtractDump(t.Context(), packed, directory, password); err == nil || !strings.Contains(err.Error(), message) {
			t.Errorf("password %q: %v", password, err)
		}
	}

	raw, err := os.ReadFile(packed)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("insert into")) {
		t.Error("the archive holds plain text")
	}
	raw[len(raw)/2] ^= 1
	if err := os.WriteFile(packed, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyZip(t.Context(), packed, "pässword"); err == nil {
		t.Error("a changed archive was accepted")
	}
}

func TestSelectsFiles(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	outside := t.TempDir()
	for _, file := range []string{
		filepath.Join(base, ".env"),
		filepath.Join(base, "storage/app/a.txt"),
		filepath.Join(base, "storage/app/deep/b.txt"),
		filepath.Join(base, "storage/app/backups/old.zip"),
		filepath.Join(outside, "c.txt"),
	} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(file), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a.txt", filepath.Join(base, "storage/app/link")); err != nil {
		t.Fatal(err)
	}

	entries, err := Selection{
		Base:        base,
		Files:       []string{".e*", "storage/app/a.txt", filepath.Join(outside, "*.txt")},
		Directories: []string{"storage/app"},
		Skip:        []string{filepath.Join(base, "storage/app/backups")},
	}.Entries()
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	slices.Sort(names)
	want := []string{".env", strings.TrimPrefix(filepath.Join(outside, "c.txt"), "/"), "storage/app/a.txt", "storage/app/deep/b.txt", "storage/app/link"}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("got  %v\nwant %v", names, want)
	}

	for _, missing := range []Selection{{Base: base, Files: []string{"missing.txt"}}, {Base: base, Directories: []string{"missing"}}} {
		if _, err := missing.Entries(); err == nil {
			t.Errorf("%+v was accepted", missing)
		}
	}
}
