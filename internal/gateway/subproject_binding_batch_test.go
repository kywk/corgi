package gateway

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSpBindingBatchDecode(t *testing.T) {
	decodeBody := func(body string, apply, valid bool) {
		t.Helper()
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		in, err := spBindingDecode(r, apply)
		if (err == nil) != valid || valid && len(in.items) == 0 {
			t.Fatalf("apply=%t valid=%t length=%d: %v", apply, valid, len(body), err)
		}
	}
	rows := make([]string, 101)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"projectId":"prj_019b4a2e-7c12-7000-8000-%012d","revision":1,"bindings":[],"activate":false}`, i)
	}
	batch := func(rows ...string) string { return `{"items":[` + strings.Join(rows, ",") + `]}` }
	decodeBody(batch(rows[:100]...), false, true)
	decodeBody(batch(rows...), false, false)
	decodeBody(batch(rows[0], rows[0]), false, false)
	decodeBody(batch(), false, false)
	for _, field := range []string{"", `,"activate":null`, `,"activate":0`, `,"activate":true,"activate":false`, `,"activate":true,"extra":1`} {
		decodeBody(batch(strings.Replace(rows[0], `,"activate":false`, field, 1)), false, false)
	}
	proposal := strings.Replace(rows[0], "[]", `[{"name":"writer","publicationId":"agent:writer","publicationRevision":1,"enabled":true}]`, 1)
	confirmation := strings.TrimSuffix(proposal, "}") + `,"previewHash":"` + crHash("snapshot") + `"}`
	withID := func(row string) string { return `{"batchId":"batch_` + strings.Repeat("a", 43) + `",` + batch(row)[1:] }
	decodeBody(batch(confirmation), true, false)
	decodeBody(withID(proposal), false, false)
	decodeBody(withID(proposal), true, false)
	decodeBody(withID(confirmation), true, true)
}
