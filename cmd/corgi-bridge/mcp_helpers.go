package main

import (
	"crypto/rand"
	"encoding/json"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/scheduler/outbound"
)

func decodeRequestInput(req outbound.A2ARequestPayload) any {
	if len(req.Input) > 0 && json.Valid(req.Input) {
		var val any
		if json.Unmarshal(req.Input, &val) == nil {
			return val
		}
	}
	if req.Message != nil {
		for _, p := range req.Message.Parts {
			if p == nil {
				continue
			}
			switch c := p.Content.(type) {
			case a2a.Data:
				return c.Value
			case a2a.Text:
				return string(c)
			}
		}
	}
	return nil
}

func convertMessageParts(msg *a2a.Message) []TaskPart {
	if msg == nil || len(msg.Parts) == 0 {
		return nil
	}
	out := make([]TaskPart, 0, len(msg.Parts))
	for _, p := range msg.Parts {
		if p == nil {
			continue
		}
		tp := TaskPart{MediaType: p.MediaType, Filename: p.Filename}
		switch c := p.Content.(type) {
		case a2a.Text:
			tp.Kind, tp.Text = "text", string(c)
		case a2a.Data:
			tp.Kind, tp.Data = "data", c.Value
		case a2a.URL:
			tp.Kind, tp.URL = "file", string(c)
		case a2a.Raw:
			tp.Kind, tp.Data = "file", string(c)
		default:
			continue
		}
		out = append(out, tp)
	}
	return out
}

func buildArtifact(v any) *a2a.Artifact {
	if v == nil {
		return nil
	}
	var part *a2a.Part
	switch x := v.(type) {
	case string:
		part = a2a.NewTextPart(x)
	default:
		part = a2a.NewDataPart(x)
	}
	return &a2a.Artifact{ID: a2a.ArtifactID(rand.Text()), Parts: a2a.ContentParts{part}}
}

func marshalOutput(v any) (json.RawMessage, error) {
	if v == nil {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(v)
}
