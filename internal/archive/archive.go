package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

type Format string

const (
	Zstandard Format = "tar.zst"
	Gzip      Format = "tar.gz"
	Zip       Format = "zip"
)

func preferredFormat(password string) Format {
	if password != "" {
		return Zip
	}
	if _, err := exec.LookPath(zstdProgram); err == nil {
		return Zstandard
	}

	return Gzip
}

func Create(ctx context.Context, target string, entries []Entry, password string) (string, error) {
	return createAs(ctx, target, entries, password, preferredFormat(password))
}

func createAs(ctx context.Context, target string, entries []Entry, password string, format Format) (string, error) {
	target += "." + string(format)
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}

	if format == Zip {
		err = writeZip(ctx, file, entries, password)
	} else {
		err = writeTar(ctx, file, entries, format)
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return "", errors.Join(fmt.Errorf("the backup couldn't be compressed: %w", err), os.Remove(target))
	}

	return target, nil
}

func ExtractDump(ctx context.Context, source, directory, password string) (string, error) {
	switch {
	case strings.HasSuffix(source, ".sql"):
		return source, nil
	case strings.HasSuffix(source, ".tar"), strings.HasSuffix(source, ".gz"), strings.HasSuffix(source, ".zst"):
		return extractDumpFromTar(ctx, source, directory)
	case strings.HasSuffix(source, ".zip"):
		return extractDumpFromZip(ctx, source, directory, password)
	default:
		return "", fmt.Errorf("%s isn't a backup format this package can restore", filepath.Base(source))
	}
}

type dumpCollector struct {
	target string
	found  int
}

func newDumpCollector(directory string) *dumpCollector {
	return &dumpCollector{target: filepath.Join(directory, "restore.sql")}
}

func (d *dumpCollector) add(name string, contents io.Reader) error {
	if path.Ext(name) != ".sql" {
		return nil
	}
	if d.found++; d.found > 1 {
		return nil
	}

	file, err := os.OpenFile(d.target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, contents)

	return errors.Join(err, file.Close())
}

func (d *dumpCollector) result() (string, error) {
	switch d.found {
	case 0:
		return "", errors.New("the backup holds no SQL file")
	case 1:
		return d.target, nil
	default:
		return "", fmt.Errorf("the backup holds %d SQL files, but a restore needs exactly one", d.found)
	}
}
