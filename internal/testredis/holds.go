// Package testredis models the execution scripts for the in-process RESP fixtures.
package testredis

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type ExecutionScripts struct {
	Get    func(string) string
	Put    func(string, string, time.Time)
	Delete func(string)
	Lists  map[string][]string
}

func (s ExecutionScripts) Eval(src string, k, v []string) string {
	switch {
	case strings.Contains(src, "HEXISTS"):
		return s.guarded(k, v)
	case strings.Contains(src, "-- execution hold"):
		if s.Get(k[0]) != v[0] {
			return ":0\r\n"
		}
		if v[2] == "cancel" {
			s.Delete(k[0])
			delete(s.Lists, k[3])
		} else if s.Get(k[4]) != v[4] {
			return ":0\r\n"
		}
		s.Remove(k[1], v[1])
		s.Lists[k[1]] = append(s.Lists[k[1]], v[1]+"\n"+v[3])
		s.adjust(k[2], k[1], 0)
	case strings.Contains(src, "-- confirmed release"):
		for _, entry := range s.Lists[k[0]] {
			if entry == v[0]+"\n"+v[1] {
				s.Remove(k[0], v[0])
				s.adjust(k[1], k[0], 1)
				return ":1\r\n"
			}
		}
		return ":0\r\n"
	case strings.Contains(src, "HVALS"):
		return s.save(k, v)
	default:
		return ""
	}
	return ":1\r\n"
}

func (s ExecutionScripts) Remove(key, id string) {
	for i, e := range s.Lists[key] {
		if strings.HasPrefix(e, id+"\n") {
			s.Lists[key] = append(s.Lists[key][:i], s.Lists[key][i+1:]...)
			return
		}
	}
}

func (s ExecutionScripts) adjust(key, holds string, delta int) int {
	var rt map[string]any
	if json.Unmarshal([]byte(s.Get(key)), &rt) != nil {
		return 0
	}
	limit := max(0, int(rt["maxSlots"].(float64))-len(s.Lists[holds]))
	avail := min(limit, int(rt["availableSlots"].(float64))+delta)
	rt["availableSlots"] = avail
	b, _ := json.Marshal(rt)
	s.Put(key, string(b), time.Time{})
	return avail
}

func (s ExecutionScripts) guarded(k, v []string) string {
	if len(k) == 3 && len(s.Lists[k[2]]) > 0 {
		if s.Get(k[1]) != v[0] {
			return ":0\r\n"
		}
		return fmt.Sprintf(":%d\r\n", s.adjust(k[0], k[2], 1))
	}
	if len(k) == 5 && v[3] == "0" {
		for _, entry := range s.Lists[k[4]] {
			if strings.HasPrefix(entry, v[2]+"\n") {
				return ":-1\r\n"
			}
		}
	}
	return ""
}
func (s ExecutionScripts) save(k, v []string) string {
	if v[3] == "0" && s.Get(k[0]) != v[0] {
		return "$0\r\n\r\n"
	}
	ms, _ := strconv.Atoi(v[2])
	expiry := time.Now().Add(time.Duration(ms) * time.Millisecond)
	s.Put(k[0], v[0], expiry)
	s.Put(k[1], v[1], expiry)
	reply := strconv.Itoa(s.adjust(k[1], k[2], 0))
	for _, entry := range s.Lists[k[2]] {
		_, ref, _ := strings.Cut(entry, "\n")
		if ref != "" {
			reply += "\n" + ref
		}
	}
	return fmt.Sprintf("$%d\r\n%s\r\n", len(reply), reply)
}
