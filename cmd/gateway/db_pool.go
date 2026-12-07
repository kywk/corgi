package main

import (
	"fmt"
	"strconv"
)

// dbMaxOpenConns reads GATEWAY_DB_MAX_OPEN_CONNS, the PostgreSQL pool size of
// one instance. Unset returns 0 and the Gateway default (40) applies.
func dbMaxOpenConns(getenv func(string) string) (int, error) {
	raw := getenv("GATEWAY_DB_MAX_OPEN_CONNS")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 4 || n > 500 {
		return 0, fmt.Errorf("GATEWAY_DB_MAX_OPEN_CONNS must be an integer from 4 to 500")
	}
	return n, nil
}
