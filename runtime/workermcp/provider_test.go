package workermcp

import (
	"encoding/json"
	"github.com/whippet/corgi/internal/agentresources"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestModelProviderConfig(t *testing.T) {
	t.Run("plugin example", func(t *testing.T) {
		env := map[string]string{"GATEWAY_NODE_TOKEN": "fixture-node", "CORGI_PROVIDER_TOKEN": "fixture-provider", "NOTES_CALLBACK_TOKEN": "fixture-callback"}
		path := "../../plugins/worker/skills/corgi-worker/assets/node.manager.example.json"
		cfg, ok := loadConfig(path, func(name string) string { return env[name] })
		if !ok || cfg.ModelProvider == nil || cfg.ModelProvider.capacity != cfg.Capacity {
			t.Fatal("Manager example did not load with independent Provider and node credentials")
		}
	})
	for _, test := range []struct {
		name   string
		change func(*config, map[string]string)
	}{
		{name: "external manager"},
		{"worker", func(c *config, _ map[string]string) {
			c.Kind, c.Capacity, c.WorkerPools = "worker", 1, c.WorkerPools[:1]
		}},
		{"managed manager", func(c *config, _ map[string]string) { c.ModelRoute = "gateway" }},
		{"missing credential", func(_ *config, env map[string]string) { delete(env, "PROVIDER_KEY") }},
		{"missing environment name", func(c *config, _ map[string]string) { c.ModelProvider.TokenEnv = "" }},
		{"invalid environment name", func(c *config, _ map[string]string) { c.ModelProvider.TokenEnv = "BAD=NAME" }},
		{"reused node environment", func(c *config, _ map[string]string) { c.ModelProvider.TokenEnv = "GATEWAY_NODE_TOKEN" }},
		{"reused node credential", func(_ *config, env map[string]string) { env["PROVIDER_KEY"] = env["GATEWAY_NODE_TOKEN"] }},
		{"credential allowed in an unbound pool", func(c *config, _ map[string]string) {
			c.WorkerPools[3].Host.EnvAllowlist = []string{"PROVIDER_KEY"}
		}},
		{"foreign pool Provider", func(c *config, _ map[string]string) { c.WorkerPools[0].ProviderID = "other" }},
		{"no matching pool", func(c *config, _ map[string]string) { c.WorkerPools = c.WorkerPools[3:] }},
	} {
		t.Run(test.name, func(t *testing.T) {
			offer, err := json.Marshal(testResourceOffer())
			if err != nil {
				t.Fatal(err)
			}
			host := hostConfig{Command: []string{"host"}, WorkingDir: t.TempDir(), EnvAllowlist: []string{"PATH"}, ResourceOffer: offer}
			cfg := config{GatewayURL: "https://gateway.example.invalid", NodeID: "mgr", Kind: "manager", ModelRoute: "external",
				Capacity: 8, StateDir: t.TempDir(), Projects: []projectConfig{{ResultURL: "https://results.example.invalid"}},
				ModelProvider: &modelProviderConfig{ProviderID: "catalog", TokenEnv: "PROVIDER_KEY"},
				WorkerPools: []poolConfig{
					{PoolID: "z", ProviderID: "catalog", Model: "model-z", Capacity: 1, Host: host},
					{PoolID: "a", ProviderID: "catalog", Model: "model-a", Capacity: 2, Host: host},
					{PoolID: "z2", ProviderID: "catalog", Model: "model-z", Capacity: 3, Host: host},
					{PoolID: "unbound", Capacity: 1, Host: host},
				}}
			cfg.Projects[0].WorkspaceID, cfg.Projects[0].ProjectID = "ws", "project"
			env := map[string]string{"GATEWAY_NODE_TOKEN": "fixture-node", "PROVIDER_KEY": "fixture-provider"}
			if test.change != nil {
				test.change(&cfg, env)
			}
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "node.json")
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			loaded, ok := loadConfig(path, func(name string) string { return env[name] })
			if ok != (test.change == nil) {
				t.Fatalf("valid configuration = %v", ok)
			}
			if ok && (!slices.Equal(loaded.ModelProvider.models, []string{"model-a", "model-z"}) || loaded.ModelProvider.capacity != 6) {
				t.Fatalf("catalog = %v, max_workers = %d", loaded.ModelProvider.models, loaded.ModelProvider.capacity)
			}
		})
	}
}
func testResourceOffer() agentresources.Capabilities {
	return agentresources.Capabilities{
		ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: agentresources.MaxResolveBytes, RuntimeCapabilities: []string{agentresources.LayeredLoad},
	}
}
