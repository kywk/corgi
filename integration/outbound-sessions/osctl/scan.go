package main

import (
	"bufio"
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// scan（SA13）：掃描隔離 schema 的所有資料表欄位與指定檔案，確認沒有 token 與合成推論正文。
// 比對規則：token 樣式（gw_node_／gw_project_／gw_session_／gw_provider_ 前綴）與 -literals 檔案內的已知字串。
// -literals 檔每行 `標籤<TAB>字串`，權限須為 0600；輸出只含標籤、位置與命中數，不輸出字串本身。
const tokenPattern = `gw_(node|project|session|provider)_[A-Za-z0-9_-]{8,}`

type needle struct {
	label string
	value string
}

func readLiterals(path string) ([]needle, error) {
	if path == "" {
		return nil, nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("literals 檔權限須為 0600")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []needle
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		label, value, ok := strings.Cut(sc.Text(), "\t")
		if ok && label != "" && value != "" {
			out = append(out, needle{label, value})
		}
	}
	return out, sc.Err()
}

func cmdScan(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	dsn := fs.String("dsn", "", "資料庫位址（僅限本機，含 search_path）")
	schema := fs.String("schema", os.Getenv("OS_SCHEMA"), "schema 名稱")
	litPath := fs.String("literals", "", "已知字串檔（標籤<TAB>字串，0600）")
	var files, allow multiFlag
	fs.Var(&allow, "allow-literal", "表.欄:標籤，允許該欄出現該標籤的字串（例如使用者自己的任務輸入）")
	fs.Var(&files, "file", "要掃描的檔案（可重複）")
	_ = fs.Parse(args)
	lits, err := readLiterals(*litPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	tokenRe := regexp.MustCompile(tokenPattern)
	failed := false
	report := func(where string, counts map[string]int, rows int) {
		hit := false
		for _, n := range counts {
			hit = hit || n > 0
		}
		failed = failed || hit
		st := "pass"
		if hit {
			st = "fail"
		}
		emit(object{"scenario": "sa13_scan", "where": where, "rows_or_bytes": rows, "hits": counts, "status": st})
	}
	if *dsn != "" {
		if err := guardDSN(*dsn); err != nil || *schema == "" || strings.ContainsAny(*schema, "\"'; ") {
			fmt.Fprintln(os.Stderr, "dsn 或 schema 無效", err)
			return 2
		}
		db, err := sql.Open("postgres", *dsn)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		defer db.Close()
		rows, err := db.QueryContext(ctx, `select table_name, column_name, data_type from information_schema.columns
			where table_schema = $1 and data_type in ('text','character varying','character','json','jsonb','bytea','ARRAY')
			order by table_name, ordinal_position`, *schema)
		if err != nil {
			emit(object{"scenario": "sa13_scan", "status": "fail", "reason": err.Error()})
			return 1
		}
		type col struct{ table, name, typ string }
		var cols []col
		for rows.Next() {
			var c col
			_ = rows.Scan(&c.table, &c.name, &c.typ)
			cols = append(cols, c)
		}
		rows.Close()
		tables := map[string]bool{}
		for _, c := range cols {
			tables[c.table] = true
			expr := `"` + c.name + `"::text`
			if c.typ == "bytea" {
				expr = `encode("` + c.name + `", 'escape')`
			}
			from := `"` + *schema + `"."` + c.table + `"`
			var total int
			_ = db.QueryRowContext(ctx, `select count(*) from `+from).Scan(&total)
			counts := map[string]int{}
			var n int
			if err := db.QueryRowContext(ctx, `select count(*) from `+from+` where `+expr+` ~ $1`, tokenPattern).Scan(&n); err != nil {
				emit(object{"scenario": "sa13_scan", "where": c.table + "." + c.name, "status": "fail", "reason": "查詢失敗：" + err.Error()})
				failed = true
				continue
			}
			counts["token_pattern"] = n
			for _, l := range lits {
				if slices.Contains(allow, c.table+"."+c.name+":"+l.label) {
					continue
				}
				var m int
				if err := db.QueryRowContext(ctx, `select count(*) from `+from+` where position($1 in `+expr+`) > 0`, l.value).Scan(&m); err == nil {
					counts[l.label] = m
				}
			}
			for k, v := range counts {
				if v > 0 {
					report(c.table+"."+c.name, counts, total)
					_ = k
					break
				}
			}
		}
		emit(object{"scenario": "sa13_scan_db_coverage", "tables": len(tables), "columns": len(cols), "status": "pass"})
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			emit(object{"scenario": "sa13_scan", "where": path, "status": "fail", "reason": "無法讀取"})
			failed = true
			continue
		}
		counts := map[string]int{"token_pattern": len(tokenRe.FindAll(raw, -1))}
		for _, l := range lits {
			counts[l.label] = strings.Count(string(raw), l.value)
		}
		report(path, counts, len(raw))
	}
	if failed {
		return 1
	}
	return 0
}
