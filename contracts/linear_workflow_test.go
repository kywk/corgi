package contracts

import (
	"encoding/json"
	"os"
	"testing"
)

func TestLinearWorkflowContract(t *testing.T) {
	data, err := os.ReadFile("fixtures/linear-workflow/save.json")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Graph struct {
			Nodes []struct{ ID, Kind, Input, Output string }
			Edges []struct{ From, To string }
		}
	}
	if err = json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	nodes := body.Graph.Nodes
	if len(nodes) != 5 || len(body.Graph.Edges) != 4 {
		t.Fatal("incomplete handoff")
	}
	for i, e := range body.Graph.Edges {
		if nodes[i].ID != e.From || nodes[i+1].ID != e.To || nodes[i].Output != nodes[i+1].Input {
			t.Fatal(e)
		}
	}
}
