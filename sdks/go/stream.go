package corgi

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
)

// EventStream reads one A2A response per SSE event.
type EventStream struct {
	body   io.ReadCloser
	reader *bufio.Reader
	skipLF bool
	first  bool
}

func (c *Client) StreamMessage(ctx context.Context, a Agent, body Object) (*EventStream, error) {
	return c.stream(ctx, a, "message:stream", body)
}

func (c *Client) stream(ctx context.Context, a Agent, operation string, body Object) (*EventStream, error) {
	path, err := c.a2aPath(a, operation)
	if err != nil {
		return nil, err
	}
	h := a2aHeaders()
	h["Accept"] = "text/event-stream"
	res, err := c.open(ctx, "POST", path, body, h)
	if err != nil {
		return nil, err
	}
	return &EventStream{body: res.Body, reader: bufio.NewReader(res.Body), first: true}, nil
}

func (s *EventStream) Close() error { return s.body.Close() }

// Read LF, CRLF or CR without waiting for another byte after a bare CR.
func (s *EventStream) line() (string, error) {
	var line strings.Builder
	for {
		b, err := s.reader.ReadByte()
		if err != nil {
			return "", err
		}
		if s.skipLF {
			s.skipLF = false
			if b == '\n' {
				continue
			}
		}
		if b == '\r' || b == '\n' {
			s.skipLF = b == '\r'
			return line.String(), nil
		}
		line.WriteByte(b)
	}
}

// Next returns io.EOF when the stream ends. Call Close even on early exit.
func (s *EventStream) Next() (Object, error) {
	data, err := s.data()
	if err != nil {
		return nil, err
	}
	var event Object
	err = json.Unmarshal(data, &event)
	return event, err
}

// NextRaw is Next returning the exact JSON of the event. Lines of a multi-line
// event are joined with "\n".
func (s *EventStream) NextRaw() (json.RawMessage, error) {
	data, err := s.data()
	if err != nil {
		return nil, err
	}
	return validJSON(data)
}

func (s *EventStream) data() ([]byte, error) {
	var data []string
	for {
		line, err := s.line()
		if err != nil {
			return nil, err
		}
		if s.first {
			line = strings.TrimPrefix(line, "\uFEFF")
			s.first = false
		}
		if line == "" && len(data) > 0 {
			return []byte(strings.Join(data, "\n")), nil
		}
		field, value, _ := strings.Cut(line, ":")
		if field == "data" {
			data = append(data, strings.TrimPrefix(value, " "))
		}
	}
}
