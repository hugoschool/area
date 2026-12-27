package workflow

import (
	"errors"
	"fmt"
	"strings"
)

var (
	ErrNotFound         = errors.New("workflow: not found")
	ErrDisabled         = errors.New("workflow: disabled")
	ErrInvalidSignature = errors.New("workflow: invalid webhook signature")
	ErrInvalidPayload   = errors.New("workflow: invalid webhook payload")
	ErrProviderAuth     = errors.New("workflow: provider authorization failed")
	ErrServiceDisabled  = errors.New("workflow: a service used by this workflow is disabled")
	ErrUserDisabled     = errors.New("workflow: the workflow owner is disabled")
)

type ValidationError struct {
	Problems []string
}

func (e *ValidationError) Error() string {
	return "workflow: invalid: " + strings.Join(e.Problems, "; ")
}

func (e *ValidationError) Problem() string {
	return strings.Join(e.Problems, "; ")
}

func (e *ValidationError) add(format string, args ...any) {
	e.Problems = append(e.Problems, fmt.Sprintf(format, args...))
}

func invalid(format string, args ...any) *ValidationError {
	return &ValidationError{Problems: []string{fmt.Sprintf(format, args...)}}
}

func ValidationErrorf(format string, args ...any) error {
	return invalid(format, args...)
}
