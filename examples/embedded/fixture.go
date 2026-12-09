package main

import (
	"encoding/json"
	"net"
	"net/http"
	"time"
)

func startFixture() (modelConfig, func(), error) {
	key, err := randomSuffix()
	if err != nil {
		return modelConfig{}, nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return modelConfig{}, nil, err
	}
	model := modelConfig{
		Endpoint: "http://" + listener.Addr().String() + "/v1",
		Model:    "local-notes", Credential: key,
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			_ = json.NewEncoder(w).Encode(map[string][]map[string]string{"data": {{"id": model.Model}}})
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var request struct {
			Model    string `json:"model"`
			Stream   bool   `json:"stream"`
			Messages []struct {
				Role       string `json:"role"`
				Content    string `json:"content"`
				ToolCallID string `json:"tool_call_id"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != model.Model || request.Stream ||
			len(request.Messages) == 0 || len(request.Tools) != 1 || request.Tools[0].Function.Name != noteName {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		last := request.Messages[len(request.Messages)-1]
		message := map[string]any{"role": "assistant"}
		reason := "tool_calls"
		if last.Role == "tool" && last.ToolCallID == "fixture-read" {
			var note struct {
				Text              string            `json:"text"`
				StructuredContent map[string]string `json:"structuredContent"`
			}
			if json.Unmarshal([]byte(last.Content), &note) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if note.Text == "" {
				note.Text = note.StructuredContent["text"]
			}
			if note.Text == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			message["content"] = "Welcome note: " + note.Text
			reason = "stop"
		} else {
			message["tool_calls"] = []map[string]any{{
				"id": "fixture-read", "type": "function",
				"function": map[string]string{"name": noteName, "arguments": `{"note_id":"welcome"}`},
			}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": message, "finish_reason": reason}}})
	})}
	go server.Serve(listener)
	return model, func() { _ = server.Close() }, nil
}
