package archive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

const zstdProgram = "zstd"

func newZstdWriter(ctx context.Context, w io.Writer) (io.WriteCloser, error) {
	command := zstdCommand(ctx, "-q", "-c", "-T0")
	command.Stdout = w
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := start(command); err != nil {
		return nil, err
	}

	return zstdWriter{stdin, command}, nil
}

func newZstdReader(ctx context.Context, r io.Reader) (io.ReadCloser, error) {
	command := zstdCommand(ctx, "-q", "-d", "-c")
	command.Stdin = r
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := start(command); err != nil {
		return nil, err
	}

	return &zstdReader{stdout: stdout, command: command}, nil
}

func zstdCommand(ctx context.Context, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, zstdProgram, args...)
	command.Stderr = &bytes.Buffer{}

	return command
}

func start(command *exec.Cmd) error {
	err := command.Start()
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("the program zstd isn't installed, but this backup needs it")
	}

	return err
}

func wait(command *exec.Cmd) error {
	if err := command.Wait(); err != nil {
		return fmt.Errorf("zstd failed: %w: %s", err, strings.TrimSpace(command.Stderr.(*bytes.Buffer).String()))
	}

	return nil
}

type zstdWriter struct {
	io.WriteCloser
	command *exec.Cmd
}

func (w zstdWriter) Close() error {
	return errors.Join(w.WriteCloser.Close(), wait(w.command))
}

type zstdReader struct {
	stdout  io.ReadCloser
	command *exec.Cmd
	ended   bool
}

func (r *zstdReader) Read(p []byte) (int, error) {
	if r.ended {
		return 0, io.EOF
	}

	n, err := r.stdout.Read(p)
	if errors.Is(err, io.EOF) {
		r.ended = true
		if failure := wait(r.command); failure != nil {
			return n, failure
		}
	}

	return n, err
}

func (r *zstdReader) Close() error {
	if r.ended {
		return nil
	}
	r.ended = true

	return errors.Join(r.stdout.Close(), ignoreExit(r.command.Wait()))
}

func ignoreExit(err error) error {
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return nil
	}

	return err
}
