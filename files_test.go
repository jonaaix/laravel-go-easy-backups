package easybackups_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"

	easybackups "github.com/jonaaix/laravel-go-easy-backups"
)

func TestBacksUpFiles(t *testing.T) {
	t.Parallel()
	app := newAppWith(t, "")
	base := config.From(app.Context()).App.BasePath
	uploads := t.TempDir()
	for name, contents := range map[string]string{"photo.jpg": "photo", "deep/document.pdf": "document"} {
		file := filepath.Join(uploads, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	result, err := easybackups.Files().IncludeDirectories(uploads).SetName("Uploads").Run(app.Context())
	if err != nil {
		t.Fatal(err)
	}

	if len(result.Paths) != 1 || !strings.HasPrefix(result.Paths[0], "production/file-backups/files/files_") || !strings.Contains(result.Paths[0], "_uploads.tar.") {
		t.Fatalf("unexpected paths: %v (base %s)", result.Paths, base)
	}
	if strings.HasSuffix(result.Paths[0], ".gz") {
		names := namesInArchive(t, app.contents(t, "backup", result.Paths[0]))
		if len(names) != 2 || !strings.HasSuffix(names[0], "deep/document.pdf") {
			t.Fatalf("unexpected contents: %v", names)
		}
	}
}

func TestRefusesAnEmptyFileBackup(t *testing.T) {
	t.Parallel()
	failures := 0
	app := newAppWith(t, "", laravel.Listen(func(context.Context, easybackups.BackupFailed) error {
		failures++

		return nil
	}))

	if _, err := easybackups.Files().Run(app.Context()); err == nil || failures != 1 {
		t.Fatalf("%v, %d events", err, failures)
	}
}

func TestEncryptsBackups(t *testing.T) {
	t.Parallel()
	app := newApp(t)
	app.seed(t)
	before := app.snapshot(t)

	app.Command("easy-backups:db:create --password=correct-horse").AssertSuccessful()

	files := app.files(t, "backup", remoteDirectory)
	if len(files) != 1 || !strings.HasSuffix(files[0], ".sql.zip") {
		t.Fatalf("unexpected files: %v", files)
	}
	for _, options := range []string{"", " --password=wrong"} {
		app.Command("easy-backups:db:restore --force" + options).AssertFailed().AssertErrorOutputContains("password")
	}
	if after := app.snapshot(t); !slices.Equal(before, after) {
		t.Fatal("a wrong password changed the database")
	}

	app.exec(t, "delete from books")
	app.Command("easy-backups:db:restore --force --password=correct-horse").AssertSuccessful()

	if after := app.snapshot(t); !slices.Equal(before, after) {
		t.Fatalf("before %v\nafter  %v", before, after)
	}
}

func namesInArchive(t *testing.T, contents string) []string {
	t.Helper()
	decompressed, err := gzip.NewReader(bytes.NewReader([]byte(contents)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	archive := tar.NewReader(decompressed)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			slices.Sort(names)

			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
	}
}
