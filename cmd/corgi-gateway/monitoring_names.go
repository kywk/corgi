package main

import (
	"cmp"
	"encoding/csv"
	"io"
	"slices"
	"strings"
	"unicode"

	m "github.com/whippet/corgi/internal/monitoring"
	"github.com/whippet/corgi/internal/monitoring/reader"
	"github.com/whippet/corgi/internal/monitoring/report"
)

// Names are scoped like the facts. Never look up a shared source by ID alone.
func monitoringName(data *reader.Result, by string, g report.Group) string {
	var name string
	switch by {
	case "agent":
		name = data.AgentNames[m.AgentKey{WorkspaceID: g.WorkspaceID, SourceProjectID: g.SourceProjectID, AgentID: g.AgentID}]
	case "group":
		name = data.GroupNames[reader.GroupKey{WorkspaceID: g.WorkspaceID, SourceProjectID: g.SourceProjectID, GroupID: g.GroupID}]
	case "", "project":
		name = data.ProjectNames[reader.Scope{WorkspaceID: g.WorkspaceID, ProjectID: g.ProjectID}]
	}
	return cmp.Or(name, g.Name)
}

func monitoringNames(data *reader.Result, rows []report.Row, by, order string) {
	for i := range rows {
		rows[i].Name = monitoringName(data, by, rows[i].Group)
	}
	if order == "name" || order == "-name" {
		slices.SortFunc(rows, func(a, b report.Row) int {
			n := cmp.Compare(a.Name, b.Name)
			if order == "-name" {
				n = -n
			}
			return cmp.Or(n, a.Current.Window.Start.Compare(b.Current.Window.Start), cmp.Compare(a.Key, b.Key))
		})
	}
}

// The report builder emits CSV directly. Only replace the display column,
// preserving IDs and protecting newly introduced values from spreadsheet formulas.
func monitoringCSVNames(data *reader.Result, raw string) (string, error) {
	r := csv.NewReader(strings.NewReader(raw))
	r.ReuseRecord = true
	header, err := r.Read()
	if err != nil {
		return "", err
	}
	cols := map[string]int{}
	for i, key := range header {
		cols[key] = i
	}
	for _, key := range []string{"workspaceId", "projectId", "sourceProjectId", "agentId", "groupId", "groupBy", "name"} {
		if _, ok := cols[key]; !ok {
			return "", csv.ErrFieldCount
		}
	}
	var out strings.Builder
	w := csv.NewWriter(&out)
	w.UseCRLF = true
	w.Write(header)
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		g := report.Group{WorkspaceID: row[cols["workspaceId"]], ProjectID: row[cols["projectId"]],
			SourceProjectID: row[cols["sourceProjectId"]], AgentID: row[cols["agentId"]], GroupID: row[cols["groupId"]]}
		if name := monitoringName(data, row[cols["groupBy"]], g); name != "" {
			trimmed := strings.TrimLeftFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
			if strings.ContainsAny(name, "\t\r\n") || strings.IndexAny(trimmed, "=+-@＝＋－＠") == 0 {
				name = "'" + name
			}
			row[cols["name"]] = name
		}
		w.Write(row)
	}
	w.Flush()
	return out.String(), w.Error()
}
