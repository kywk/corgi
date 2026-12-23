// Package explain attaches text for the caller to an error. The kind of error
// still decides the response status.
package explain

import "errors"

type explained struct {
	kind   error
	detail string
}

func (e explained) Error() string { return e.kind.Error() + ": " + e.detail }
func (e explained) Unwrap() error { return e.kind }

// New returns kind with a sentence that tells the caller what to do. The text
// reaches the response, so it must not name internals or credentials.
func New(kind error, detail string) error { return explained{kind, detail} }

// Detail returns the outermost explanation, or an empty string.
func Detail(err error) string {
	var e explained
	if errors.As(err, &e) {
		return e.detail
	}
	return ""
}
