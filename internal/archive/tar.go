package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

func writeTar(ctx context.Context, w io.Writer, entries []Entry, format Format) error {
	compressor, err := compress(ctx, w, format)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressor)
	for _, entry := range entries {
		if err = addToTar(ctx, archive, entry); err != nil {
			break
		}
	}
	if err != nil {
		return errors.Join(err, compressor.Close())
	}

	return errors.Join(archive.Close(), compressor.Close())
}

func addToTar(ctx context.Context, archive *tar.Writer, entry Entry) error {
	info, err := os.Lstat(entry.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(entry.Path)
		if err != nil {
			return err
		}

		return archive.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: entry.Name, Linkname: target, Mode: 0o777, ModTime: info.ModTime()})
	}

	file, size, err := openEntry(entry)
	if file == nil || err != nil {
		return err
	}
	defer file.Close()

	header := &tar.Header{Typeflag: tar.TypeReg, Name: entry.Name, Size: size, Mode: int64(info.Mode().Perm()), ModTime: info.ModTime()}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.CopyN(archive, contextReader{ctx, file}, size)
	if errors.Is(err, io.EOF) {
		return fmt.Errorf("the file %s got shorter while it was read", entry.Path)
	}

	return err
}

// Files may vanish between listing and reading them, which is normal in a running application.
func openEntry(entry Entry) (*os.File, int64, error) {
	file, err := os.Open(entry.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		return nil, 0, errors.Join(err, file.Close())
	}
	if !info.Mode().IsRegular() {
		return nil, 0, file.Close()
	}

	return file, info.Size(), nil
}

func extractDumpFromTar(ctx context.Context, source, directory string) (string, error) {
	file, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer file.Close()

	contents, err := decompress(ctx, file, source)
	if err != nil {
		return "", err
	}
	defer contents.Close()

	dumps := newDumpCollector(directory)
	archive := tar.NewReader(contextReader{ctx, contents})
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", damaged(err)
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		if err := dumps.add(header.Name, archive); err != nil {
			return "", damaged(err)
		}
	}
	if _, err := io.Copy(io.Discard, contents); err != nil {
		return "", damaged(err)
	}

	return dumps.result()
}

func compress(ctx context.Context, w io.Writer, format Format) (io.WriteCloser, error) {
	if format == Zstandard {
		return newZstdWriter(ctx, w)
	}

	return gzip.NewWriter(w), nil
}

func decompress(ctx context.Context, r io.Reader, name string) (io.ReadCloser, error) {
	switch {
	case strings.HasSuffix(name, ".zst"):
		return newZstdReader(ctx, r)
	case strings.HasSuffix(name, ".gz"):
		contents, err := gzip.NewReader(r)
		if err != nil {
			return nil, damaged(err)
		}

		return contents, nil
	default:
		return io.NopCloser(r), nil
	}
}

func damaged(err error) error {
	return fmt.Errorf("the backup is damaged: %w", err)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	return r.reader.Read(p)
}
