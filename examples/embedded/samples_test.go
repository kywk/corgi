package main

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestWorkspaceKeySamples(t *testing.T) {
	for name, environment := range map[string]string{"key-issue.json": "non_prod", "prod-key-request.json": "prod"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(name)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			var body struct {
				Name, Description, Environment, Owner, OwningTeam string
				ExpiresAt                                         time.Time
				Revision                                          *int64
				Grants                                            []struct {
					ProjectID                 string
					Enabled, CreateSubproject bool
					Actions, Targets          []string
				}
			}
			decoder := json.NewDecoder(f)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Environment != environment || body.Owner == "" || body.OwningTeam == "" || body.ExpiresAt.IsZero() || body.Revision == nil || len(body.Grants) < 2 {
				t.Fatal("incomplete workspace key")
			}
			seen := map[string]bool{}
			for _, grant := range body.Grants {
				if grant.ProjectID == "" || seen[grant.ProjectID] || !grant.Enabled || len(grant.Actions) == 0 || len(grant.Targets) == 0 || grant.CreateSubproject {
					t.Fatal("invalid project grant")
				}
				seen[grant.ProjectID] = true
			}
		})
	}
}
