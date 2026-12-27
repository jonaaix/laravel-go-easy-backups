package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

const encryptedFlag = 0x1

func writeZip(ctx context.Context, w io.Writer, entries []Entry, password string) error {
	archive := zip.NewWriter(w)
	if password != "" {
		archive.RegisterCompressor(aesMethod, func(w io.Writer) (io.WriteCloser, error) {
			return newAESWriter(w, password)
		})
	}
	for _, entry := range entries {
		if err := addToZip(ctx, archive, entry, password != ""); err != nil {
			return err
		}
	}

	return archive.Close()
}

func addToZip(ctx context.Context, archive *zip.Writer, entry Entry, encrypted bool) error {
	file, _, err := openEntry(entry)
	if file == nil || err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}
	header := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate, Modified: info.ModTime().UTC().Truncate(time.Second)}
	header.SetMode(info.Mode().Perm())
	if encrypted {
		header.Method, header.Extra, header.Flags = aesMethod, aesExtra(zip.Deflate), encryptedFlag
	}
	target, err := archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(target, contextReader{ctx, file})

	return err
}

func extractDumpFromZip(ctx context.Context, source, directory, password string) (string, error) {
	dumps := newDumpCollector(directory)
	err := readZip(ctx, source, password, dumps.add)
	if err != nil {
		return "", err
	}

	return dumps.result()
}

func VerifyZip(ctx context.Context, source, password string) error {
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return errors.New("the backup is empty")
	}

	return readZip(ctx, source, password, func(string, io.Reader) error { return nil })
}

func readZip(ctx context.Context, source, password string, use func(name string, contents io.Reader) error) error {
	archive, err := zip.OpenReader(source)
	if err != nil {
		return damaged(err)
	}
	defer archive.Close()

	for _, file := range archive.File {
		if !file.Mode().IsRegular() {
			continue
		}
		if err := readZipFile(ctx, file, password, use); err != nil {
			return err
		}
	}

	return nil
}

func readZipFile(ctx context.Context, file *zip.File, password string, use func(name string, contents io.Reader) error) error {
	contents, err := openZipFile(file, password)
	if err != nil {
		return err
	}
	defer contents.Close()

	reader := contextReader{ctx, contents}
	if err := use(file.Name, reader); err != nil {
		return damaged(err)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return damaged(err)
	}

	return nil
}

func openZipFile(file *zip.File, password string) (io.ReadCloser, error) {
	if file.Flags&encryptedFlag == 0 {
		contents, err := file.Open()
		if err != nil {
			return nil, damaged(err)
		}

		return contents, nil
	}
	if file.Method != aesMethod {
		return nil, fmt.Errorf("%s is encrypted with a method that isn't supported", file.Name)
	}
	if password == "" {
		return nil, errors.New("the backup is encrypted, so restoring it needs a password")
	}

	return newAESReader(file, password)
}
