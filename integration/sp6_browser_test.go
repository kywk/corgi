package integration

import (
	"fmt"
	"os"
	"testing"
)

func TestSubprojectBrowserBudgets(t *testing.T) {
	python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if python == "" {
		t.Skip("build ui/admin and set GATEWAY_TEST_BROWSER_PYTHON with Playwright")
	}
	for _, width := range []int{1440, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			f := newSPExecutionFixture(t)
			p := f.create(t, "budget-screen")
			f.enable(t, p, "writer")
			pin := sp6Pin(t, f, p)
			f.send(t, p, pin, "pending")
			for _, role := range []string{"workspace admin", "business manager"} {
				login, closeDirectory := reviewDirectoryRole(t, f.h.cfg, workspace, role, f.hosts...)
				defer closeDirectory()
				session := registrationBrowserSession(t, login("reviewer"), "/v1/admin/session")
				runSubprojectScript(t, python, "sp6.py", session, object{"width": width, "parent": f.parent.id, "fee": priceMinor})(role)
			}
			sp6Source(f, "parent", f.parent.id).totals(t, 0, priceMinor, "hard_limit_reached")
			sp6Reject(t, f, p, pin, "after-ui", 409, "task_budget_exhausted")
		})
	}
}
