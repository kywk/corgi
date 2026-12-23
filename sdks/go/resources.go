package corgi

import "encoding/json"

const ResourcesURI = "https://corgi.internal/ext/resources/v1"

// TaskResources lists the versions given to the Agent for the latest attempt.
type TaskResources struct {
	Skills    []TaskResource `json:"skills"`
	Harnesses []TaskResource `json:"harnesses"`
}

// TaskResource identifies one version. Confirmed means the Agent reported
// loading exactly the content with this SHA-256.
type TaskResource struct {
	ResourceID string `json:"resourceId"`
	Slug       string `json:"slug"`
	Revision   int64  `json:"revision"`
	SHA256     string `json:"sha256"`
	Confirmed  bool   `json:"confirmed"`
}

// UsedResources reads the resource record of a Task. It returns nil when the
// Task has no readable record.
func UsedResources(task Object) *TaskResources {
	metadata, _ := task["metadata"].(map[string]any)
	record, found := metadata[ResourcesURI].(map[string]any)
	if !found {
		return nil
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return nil
	}
	used := new(TaskResources)
	if json.Unmarshal(raw, used) != nil {
		return nil
	}
	return used
}
