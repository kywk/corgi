package events

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"

	"github.com/jackc/pgx/v5"
)

func TaskTopic(id string) string { return "a2a:" + base64.RawURLEncoding.EncodeToString([]byte(id)) }

// TaskChanged records metadata only, in the same transaction as the change.
func TaskChanged(ctx context.Context, tx pgx.Tx, w, p, id, state string) error {
	subject, _ := json.Marshal(map[string]string{"taskId": id, "topic": TaskTopic(id)})
	data, _ := json.Marshal(map[string]string{"status": state})
	return EnqueueTx(ctx, tx, Event{WorkspaceID: w, ProjectID: p, ID: rand.Text(), Type: "task.updated", Subject: subject, Data: data})
}
