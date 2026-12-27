package database

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"go.laravel.com/process"
)

const maxErrorOutput = 4 << 10

type program struct {
	login  login
	name   string
	args   []string
	env    map[string]string
	errors io.Writer
}

func (p program) writeTo(ctx context.Context, w io.Writer) error {
	return p.run(ctx, process.Stdout(w), p.name, p.args...)
}

func (p program) execute(ctx context.Context) error {
	return p.run(ctx, process.Timeout(0), p.name, p.args...)
}

func (p program) readFrom(ctx context.Context, path string) error {
	script := append([]string{"-c", `exec "$@" < "$0"`, path, p.name}, p.args...)

	return p.run(ctx, process.Timeout(0), "sh", script...)
}

func (p program) run(ctx context.Context, runner *process.Runner, name string, args ...string) error {
	for key, value := range p.env {
		runner = runner.Env(key, value)
	}

	var output tail
	stderr := io.Writer(&output)
	if p.errors != nil {
		stderr = io.MultiWriter(stderr, p.errors)
	}
	result, err := runner.Timeout(0).Quietly().Stderr(stderr).Run(ctx, name, args...)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return fmt.Errorf("the program %s isn't installed", name)
	case err != nil:
		return p.login.redact(fmt.Errorf("%s couldn't finish: %w", p.name, err))
	case result.ExitCode == exitNotFound:
		return fmt.Errorf("the program %s isn't installed", p.name)
	case result.ExitCode != 0:
		return p.login.redact(fmt.Errorf("%s failed with exit code %d: %s", p.name, result.ExitCode, output.text()))
	}

	return nil
}

const exitNotFound = 127

type tail struct {
	kept []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.kept = append(t.kept, p...)
	if excess := len(t.kept) - maxErrorOutput; excess > 0 {
		t.kept = t.kept[excess:]
	}

	return len(p), nil
}

func (t *tail) text() string {
	return strings.TrimSpace(string(t.kept))
}
