// Package explain attaches text for the caller to an error. The kind of error
// still decides the response status.
package explain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Params fills the placeholders of a message. Values are strings, integers or
// lists of strings. They reach the response next to the text, so they must not
// say more than the text does.
type Params map[string]any

// Explanation is what the caller sees. Clients pick a translation by Code and
// fall back to Detail.
type Explanation struct {
	Code   Code
	Params Params
	Detail string
}

type explained struct {
	kind error
	Explanation
}

func (e explained) Error() string { return e.kind.Error() + ": " + e.Detail }
func (e explained) Unwrap() error { return e.kind }

// New returns kind with a sentence that tells the caller what to do. The text
// reaches the response, so it must not name internals or credentials.
func New(kind error, code Code, params Params) error {
	return explained{kind, Explanation{code, params, fill(messages[code], params)}}
}

// Of returns the outermost explanation, or the zero value.
func Of(err error) Explanation {
	var e explained
	errors.As(err, &e)
	return e.Explanation
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func fill(template string, params Params) string {
	return placeholder.ReplaceAllStringFunc(template, func(name string) string {
		value := params[strings.Trim(name, "{}")]
		if list, ok := value.([]string); ok {
			return strings.Join(list, "、")
		}
		return fmt.Sprint(value)
	})
}
