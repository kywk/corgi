package config

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func from(vars map[string]string) (Config, error) {
	e := &reader{lookup: func(name string) (string, bool) { v, ok := vars[name]; return v, ok }}
	return load(e), e.err()
}

// The example file is the only description of the settings, so it must list
// every variable the program reads and show the real defaults.
func TestExampleMatchesTheProgram(t *testing.T) {
	raw, err := os.ReadFile("../../../deploy/gateway.env.example")
	if err != nil {
		t.Fatal(err)
	}
	listed, defaults := []string{}, map[string]string{}
	for _, m := range regexp.MustCompile(`(?m)^(# )?(GATEWAY_[A-Z0-9_]+)=(.*)$`).FindAllStringSubmatch(string(raw), -1) {
		listed = append(listed, m[2])
		if m[1] != "" {
			defaults[m[2]] = m[3]
		}
	}
	slices.Sort(listed)
	read := slices.DeleteFunc(Variables(), func(name string) bool {
		return strings.HasSuffix(name, "_FILE") && !strings.HasSuffix(name, "_CA_FILE")
	})
	if !slices.Equal(listed, read) {
		t.Errorf("example lists %v\nprogram reads %v", listed, read)
	}
	shown, err := from(defaults)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := from(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(shown, actual) {
		t.Errorf("example defaults %+v\nprogram defaults %+v", shown, actual)
	}
}

// Deployments set these names, so a release only adds to them.
func TestReleasedVariablesStay(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/baseline/environment.txt")
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(raw))
	if len(names) == 0 {
		t.Fatal("the baseline lists no variable")
	}
	for _, name := range names {
		if !slices.Contains(Variables(), name) {
			t.Errorf("%s was released and must stay", name)
		}
	}
}

func TestDatabaseSettings(t *testing.T) {
	const base = "postgres://app:s%40cret@db:6432/corgi?sslmode=require"
	for name, tc := range map[string]struct {
		vars map[string]string
		want string
	}{
		"url only":      {map[string]string{"URL": base}, base},
		"other name":    {map[string]string{"URL": base, "NAME": "staging"}, "postgres://app:s%40cret@db:6432/staging?sslmode=require"},
		"other host":    {map[string]string{"URL": base, "HOST": "db2", "PORT": "5433"}, "postgres://app:s%40cret@db2:5433/corgi?sslmode=require"},
		"fields only":   {map[string]string{"HOST": "::1", "NAME": "corgi", "USER": "app", "PASSWORD": "p/w@d"}, "postgres://app:p%2Fw%40d@[::1]:5432/corgi"},
		"unix socket":   {map[string]string{"HOST": "/run/pg", "NAME": "corgi", "USER": "app"}, "postgres://app@localhost:5432/corgi?host=%2Frun%2Fpg"},
		"nothing given": {nil, ""},
	} {
		vars := map[string]string{}
		for k, v := range tc.vars {
			vars["GATEWAY_DATABASE_"+k] = v
		}
		c, err := from(vars)
		if err != nil || c.Database.URL != tc.want {
			t.Errorf("%s: %q %v", name, c.Database.URL, err)
		}
	}
}

func TestProblemsAreReportedTogetherWithoutValues(t *testing.T) {
	_, err := from(map[string]string{
		"GATEWAY_DATABASE_URL": "host=db password=hunter2", "GATEWAY_DATABASE_NAME": "corgi",
		"GATEWAY_REDIS_ADDRS": "a:1,b:1", "GATEWAY_REDIS_DB": "3", "GATEWAY_REDIS_KEY_PREFIX": "a{b}",
		"GATEWAY_REDIS_TLS": "hunter2", "GATEWAY_TASK_TIMEOUT": "hunter2", "GATEWAY_SIGNING_SEED": "hunter2",
		"GATEWAY_EVENT_WORKERS": "0", "GATEWAY_LOG_LEVEL": "hunter2", "GATEWAY_OUTBOUND_HEARTBEAT": "20s",
		"GATEWAY_CARD_CHECK_INTERVAL": "10s",
	})
	if err == nil {
		t.Fatal("accepted invalid settings")
	}
	for _, name := range []string{
		"DATABASE_URL", "REDIS_DB", "REDIS_KEY_PREFIX", "REDIS_TLS", "TASK_TIMEOUT", "SIGNING_SEED",
		"EVENT_WORKERS", "LOG_LEVEL", "OUTBOUND_SESSION_TTL", "CARD_CHECK_INTERVAL",
	} {
		if !strings.Contains(err.Error(), "GATEWAY_"+name) {
			t.Errorf("%s is not reported", name)
		}
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("a value leaked: %v", err)
	}
}

func TestOverrides(t *testing.T) {
	c, err := from(map[string]string{
		"GATEWAY_MODE": "worker", "GATEWAY_REDIS_ADDRS": "a:1, b:2", "GATEWAY_REDIS_TLS": "true",
		"GATEWAY_CARD_CHECK_INTERVAL": "0", "GATEWAY_SUBPROJECT_CREATORS": "one two,three", "GATEWAY_TASK_TIMEOUT": "1h",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != Worker || !slices.Equal(c.Redis.Addrs, []string{"a:1", "b:2"}) || c.Redis.TLSConfig == nil ||
		c.Tasks.CardCheck != 0 || len(c.SubprojectCreators) != 3 || c.Tasks.Timeout != time.Hour {
		t.Fatalf("%+v", c)
	}
	t.Setenv("GATEWAY_MODE", "worker")
	if c, err = Load([]string{"--mode=data-plane"}); err != nil || c.Mode != DataPlane {
		t.Fatal("the argument must win", c.Mode, err)
	}
}

func TestUnknownVariables(t *testing.T) {
	got := Unknown([]string{"GATEWAY_LISTEN=:1", "GATEWAY_LISTNE=:1", "GATEWAY_ADMIN_TOKEN_FILE=/x", "GATEWAY_TEST_DATABASE_URL=x", "PATH=/bin"})
	if !slices.Equal(got, []string{"GATEWAY_LISTNE"}) {
		t.Fatal(got)
	}
}

func TestWorkspaceTimezones(t *testing.T) {
	const name = "GATEWAY_WORKSPACE_TIMEZONES"
	c, err := from(map[string]string{name: "w=America/New_York,w2=UTC"})
	if err != nil || c.WorkspaceTimezone("w") != "America/New_York" || c.WorkspaceTimezone("w2") != "UTC" || c.WorkspaceTimezone("other") != "Asia/Taipei" {
		t.Fatal(c.WorkspaceTimezones, err)
	}
	for _, value := range []string{"w=Local", "w=Invalid/Zone", "w=", "=UTC", "w=UTC,w=Asia/Taipei"} {
		if _, err := from(map[string]string{name: value}); err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), value) {
			t.Errorf("invalid mapping %q: %v", value, err)
		}
	}
}
