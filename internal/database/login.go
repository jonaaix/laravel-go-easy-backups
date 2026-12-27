package database

import (
	"errors"
	"net/url"
	"strings"
)

const redacted = "[redacted]"

type login struct {
	host     string
	port     string
	user     string
	password string
	database string
}

func (l login) redact(err error) error {
	return &redactedError{message: l.redactText(err.Error()), cause: err}
}

func (l login) redactNonNil(err error) error {
	if err == nil {
		return nil
	}

	return l.redact(err)
}

func (l login) redactText(text string) string {
	if l.password != "" {
		text = strings.NewReplacer(l.password, redacted, url.QueryEscape(l.password), redacted, url.PathEscape(l.password), redacted).Replace(text)
	}
	if l.user != "" {
		text = strings.NewReplacer("'"+l.user+"'", "'"+redacted+"'", `"`+l.user+`"`, `"`+redacted+`"`).Replace(text)
	}

	return text
}

type redactedError struct {
	message string
	cause   error
}

func (e *redactedError) Error() string {
	return e.message
}

// The cause stays hidden from Unwrap because its own text still holds the credentials.
func (e *redactedError) Is(target error) bool {
	return errors.Is(e.cause, target)
}
