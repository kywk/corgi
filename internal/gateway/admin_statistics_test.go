package gateway

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"
)

func statisticsFixtureJSON(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/admin-workbench/statistics.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAdminStatisticsFixture(t *testing.T) {
	data := statisticsFixtureJSON(t)
	var response adminStatistics
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&response); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	want := unpack[map[string]any](t, wireResponse{body: data})
	got := unpack[map[string]any](t, wireResponse{body: encoded})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fixture does not match statistics wire fields: %s", encoded)
	}
}

func TestAdminStatisticsQuery(t *testing.T) {
	now := time.Date(2025, 5, 6, 3, 0, 0, 0, time.UTC)
	q, err := parseStatisticsQuery(nil, now)
	midnight := now.Truncate(24 * time.Hour)
	if err != nil || !q.Current.Before.Equal(midnight) || !q.Current.From.Equal(midnight.AddDate(0, 0, -7)) ||
		!q.Previous.Before.Equal(q.Current.From) || !q.Previous.From.Equal(midnight.AddDate(0, 0, -14)) || q.AgentLimit != 50 {
		t.Fatalf("invalid default statistics query: %+v (%v)", q, err)
	}
	q, err = parseStatisticsQuery(url.Values{
		"from": {"2025-05-03T08:15:00+08:00"}, "before": {"2025-05-04T08:30:00+08:00"},
		"agent_id": {""}, "currency": {"EUR"}, "agent_limit": {"1"}, "agent_offset": {"2"},
	}, now)
	if err != nil || q.Current.From.Format(time.RFC3339) != "2025-05-03T00:15:00Z" ||
		q.Previous.From.Format(time.RFC3339) != "2025-05-02T00:00:00Z" || q.AgentID == nil || *q.AgentID != "" ||
		q.Currency != "EUR" || q.AgentLimit != 1 || q.AgentOffset != 2 {
		t.Fatalf("invalid custom statistics query: %+v (%v)", q, err)
	}
	for _, raw := range []string{
		"from=2025-05-03T00:00:00Z", "before=2025-05-03T00:00:00Z", "from=broken&before=2025-05-03T00:00:00Z",
		"from=2025-05-03T00:00:00Z&before=2025-05-03T00:00:00Z", "from=2025-02-01T00:00:00Z&before=2025-05-03T00:00:00Z",
		"from=2025-05-05T00:00:00Z&before=2025-05-07T00:00:00Z", "from=2025-05-03T00:00:00.0000001Z&before=2025-05-04T00:00:00Z",
		"agent_id=two%20words", "currency=usd", "agent_limit=0", "agent_limit=201", "agent_offset=-1",
	} {
		values, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseStatisticsQuery(values, now); err == nil {
			t.Errorf("accepted invalid statistics query %s", raw)
		}
	}
}
