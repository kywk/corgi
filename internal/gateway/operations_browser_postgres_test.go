package gateway

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"
)

// Run only against the production bundle and an isolated LDAP/Postgres fixture.
func TestPostgresOperationsBrowser(t *testing.T) {
	dir, python := os.Getenv("GATEWAY_TEST_OPERATIONS_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if dir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_OPERATIONS_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	f := newRudyFixture(t, http.FileServer(http.Dir(dir)))
	rudyChatFixtureAdmin(f)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-B", "testdata/operations_browser.py", f.base+"/", fixturePrRecords)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("operations browser: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}
