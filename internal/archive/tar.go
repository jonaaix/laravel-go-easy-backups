package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func writeTar(ctx context.Context, w io.Writer, format Format, source string) error {
	compressor, err := compress(ctx, w, format)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(compressor)
	err = addFile(ctx, archive, source, filepath.Base(source))

	return errors.Join(err, archive.Close(), compressor.Close())
}

func addFile(ctx context.Context, archive *tar.Writer, source, name string) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}
	header := &tar.Header{Typeflag: tar.TypeReg, Name: name, Size: info.Size(), Mode: 0o600, ModTime: info.ModTime()}
	if err := archive.WriteHeader(header); err != nil {
		return err
	}
	_, err = io.Copy(archive, contextReader{ctx, file})

	return err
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
