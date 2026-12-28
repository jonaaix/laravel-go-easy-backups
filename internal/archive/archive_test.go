package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func createGzipTar(ctx context.Context, target string, entries []Entry) (string, error) {
	var packed bytes.Buffer
	compressor := gzip.NewWriter(&packed)
	if err := errors.Join(writeTar(ctx, compressor, entries), compressor.Close()); err != nil {
		return "", err
	}
	target += ".tar.gz"

	return target, os.WriteFile(target, packed.Bytes(), 0o600)
}

func createWithZstdProgram(ctx context.Context, target string, entries []Entry) (string, error) {
	var plain bytes.Buffer
	if err := writeTar(ctx, &plain, entries); err != nil {
		return "", err
	}
	target += ".tar.zst"
	command := exec.CommandContext(ctx, "zstd", "-q", "-T0", "-o", target)
	command.Stdin = &plain
	if err := command.Run(); err != nil {
		return "", err
	}

	return target, os.Chmod(target, 0o600)
}

func TestUnpacksBackups(t *testing.T) {
	t.Parallel()
	contents := []byte(strings.Repeat("insert into books values (1);\n", 100_000))
	for name, create := range map[string]func(ctx context.Context, target string, entries []Entry) (string, error){
		"tar.gz":           createGzipTar,
		"zstd's own files": createWithZstdProgram,
		"tar.zst": func(ctx context.Context, target string, entries []Entry) (string, error) {
			return Create(ctx, target, entries, "")
		},
		"zip": func(ctx context.Context, target string, entries []Entry) (string, error) {
			return Create(ctx, target, entries, "secret")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if name == "zstd's own files" {
				requireZstdProgram(t)
			}
			directory := t.TempDir()
			source := filepath.Join(directory, "dump.sql")
			if err := os.WriteFile(source, contents, 0o600); err != nil {
				t.Fatal(err)
			}

			packed, err := create(t.Context(), source, []Entry{{Path: source, Name: "dump.sql"}})
			if err != nil {
				t.Fatal(err)
			}
			unpacked, err := ExtractDump(t.Context(), packed, directory, "secret")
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
			if _, err := ExtractDump(t.Context(), packed, directory, "secret"); err == nil {
				t.Fatal("a cut off archive was accepted")
			}
		})
	}
}

func requireZstdProgram(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("zstd isn't installed")
	}
}

func TestWritesFilesTheZstdProgramReads(t *testing.T) {
	t.Parallel()
	requireZstdProgram(t)
	contents := []byte(strings.Repeat("insert into books values (1);\n", 100_000))
	source := filepath.Join(t.TempDir(), "dump.sql")
	if err := os.WriteFile(source, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	packed, err := Create(t.Context(), source, []Entry{{Path: source, Name: "dump.sql"}}, "")
	if err != nil {
		t.Fatal(err)
	}

	plain, err := exec.CommandContext(t.Context(), "zstd", "-q", "-d", "-c", packed).Output()
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewReader(bytes.NewReader(plain))
	if _, err := archive.Next(); err != nil {
		t.Fatal(err)
	}
	if got, err := io.ReadAll(archive); err != nil || !bytes.Equal(got, contents) {
		t.Fatalf("got %d bytes, %v", len(got), err)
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
