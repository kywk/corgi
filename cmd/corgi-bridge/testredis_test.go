package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/scheduler/outbound"
	"github.com/whippet/corgi/internal/testredis"
)

func (m *memRedisSrv) getAlive(key string) (memEntry, bool) {
	e, ok := m.kv[key]
	if !ok {
		return memEntry{}, false
	}
	if !e.exp.IsZero() && time.Now().After(e.exp) {
		delete(m.kv, key)
		return memEntry{}, false
	}
	return e, true
}

func (m *memRedisSrv) execSub(conn net.Conn, channels []string, subCh *chan string, subNames *[]string) {
	if *subCh == nil {
		*subCh = make(chan string, 64)
		go func(ch chan string) {
			for msg := range ch {
				_, _ = conn.Write([]byte(msg))
			}
		}(*subCh)
	}
	m.mu.Lock()
	for i, ch := range channels {
		m.subs[ch] = append(m.subs[ch], *subCh)
		*subNames = append(*subNames, ch)
		*subCh <- fmt.Sprintf("*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:%d\r\n", len(ch), ch, i+1)
	}
	m.mu.Unlock()
}

// awaitSubscriber waits for the hub to subscribe. Redis drops commands published before that.
func (m *memRedisSrv) awaitSubscriber(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		m.mu.Lock()
		n := len(m.subs)
		m.mu.Unlock()
		if n > 0 {
			return
		}
	}
	t.Fatal("hub did not subscribe to its command channel")
}

func (m *memRedisSrv) execPub(conn net.Conn, ch, payload string) {
	frame := fmt.Sprintf("*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(ch), ch, len(payload), payload)
	m.mu.Lock()
	targets := append([]chan string(nil), m.subs[ch]...)
	for _, target := range targets {
		select {
		case target <- frame:
		default:
		}
	}
	m.mu.Unlock()
	_, _ = fmt.Fprintf(conn, ":%d\r\n", len(targets))
}

func (m *memRedisSrv) execGet(conn net.Conn, key string) {
	m.mu.Lock()
	e, ok := m.getAlive(key)
	m.mu.Unlock()
	if !ok {
		_, _ = conn.Write([]byte("$-1\r\n"))
		return
	}
	_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(e.val), e.val)
}

func (m *memRedisSrv) execSet(conn net.Conn, args []string) {
	var exp time.Time
	for i := 2; i+1 < len(args); i += 2 {
		if strings.EqualFold(args[i], "EX") {
			sec, _ := strconv.Atoi(args[i+1])
			exp = time.Now().Add(time.Duration(sec) * time.Second)
		} else if strings.EqualFold(args[i], "PX") {
			ms, _ := strconv.Atoi(args[i+1])
			exp = time.Now().Add(time.Duration(ms) * time.Millisecond)
		}
	}
	m.mu.Lock()
	m.kv[args[0]] = memEntry{val: args[1], exp: exp}
	m.mu.Unlock()
	_, _ = conn.Write([]byte("+OK\r\n"))
}

func (m *memRedisSrv) execDel(conn net.Conn, keys []string) {
	m.mu.Lock()
	n := 0
	for _, k := range keys {
		if _, ok := m.kv[k]; ok {
			delete(m.kv, k)
			n++
		}
		if _, ok := m.lists[k]; ok {
			delete(m.lists, k)
			n++
		}
	}
	m.mu.Unlock()
	_, _ = fmt.Fprintf(conn, ":%d\r\n", n)
}

func (m *memRedisSrv) execExpire(conn net.Conn, key, secStr string) {
	sec, _ := strconv.Atoi(secStr)
	m.mu.Lock()
	res := 0
	if e, ok := m.getAlive(key); ok {
		e.exp = time.Now().Add(time.Duration(sec) * time.Second)
		m.kv[key] = e
		res = 1
	} else if _, ok := m.lists[key]; ok {
		res = 1
	}
	m.mu.Unlock()
	_, _ = fmt.Fprintf(conn, ":%d\r\n", res)
}

func (m *memRedisSrv) execRPush(conn net.Conn, key string, vals []string) {
	m.mu.Lock()
	m.lists[key] = append(m.lists[key], vals...)
	n := len(m.lists[key])
	m.mu.Unlock()
	_, _ = fmt.Fprintf(conn, ":%d\r\n", n)
}

func (m *memRedisSrv) execLPop(conn net.Conn, key string) {
	m.mu.Lock()
	list := m.lists[key]
	if len(list) == 0 {
		m.mu.Unlock()
		_, _ = conn.Write([]byte("$-1\r\n"))
		return
	}
	val := list[0]
	m.lists[key] = list[1:]
	m.mu.Unlock()
	_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(val), val)
}

func (m *memRedisSrv) execLRange(conn net.Conn, key, startStr, stopStr string) {
	m.mu.Lock()
	list := append([]string(nil), m.lists[key]...)
	m.mu.Unlock()
	start, _ := strconv.Atoi(startStr)
	stop, _ := strconv.Atoi(stopStr)
	if stop < 0 {
		stop = len(list) + stop
	}
	if start < 0 || start >= len(list) || stop < start {
		_, _ = conn.Write([]byte("*0\r\n"))
		return
	}
	stop = min(stop, len(list)-1)
	sub := list[start : stop+1]
	_, _ = fmt.Fprintf(conn, "*%d\r\n", len(sub))
	for _, v := range sub {
		_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(v), v)
	}
}

func (m *memRedisSrv) execScript(conn net.Conn, args []string) {
	if len(args) >= 2 && strings.EqualFold(args[0], "LOAD") {
		sum := sha1.Sum([]byte(args[1]))
		sha := hex.EncodeToString(sum[:])
		m.mu.Lock()
		m.scripts[sha] = args[1]
		m.mu.Unlock()
		_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(sha), sha)
		return
	}
	_, _ = conn.Write([]byte("+OK\r\n"))
}

func (m *memRedisSrv) execEval(conn net.Conn, cmd string, args []string) {
	src := args[0]
	if cmd == "EVALSHA" {
		m.mu.Lock()
		found, ok := m.scripts[src]
		m.mu.Unlock()
		if !ok {
			_, _ = conn.Write([]byte("-NOSCRIPT No matching script\r\n"))
			return
		}
		src = found
	}
	nKeys, _ := strconv.Atoi(args[1])
	keys := args[2 : 2+nKeys]
	argv := args[2+nKeys:]

	m.mu.Lock()
	defer m.mu.Unlock()
	scripts := testredis.ExecutionScripts{
		Get: func(k string) string { e, _ := m.getAlive(k); return e.val },
		Put: func(k, v string, expiry time.Time) {
			e := m.kv[k]
			e.val = v
			if !expiry.IsZero() {
				e.exp = expiry
			}
			m.kv[k] = e
		},
		Delete: func(k string) { delete(m.kv, k) }, Lists: m.lists,
	}
	if reply := scripts.Eval(src, keys, argv); reply != "" {
		_, _ = conn.Write([]byte(reply))
		return
	}
	switch {
	case strings.Contains(src, "availableSlots") && strings.Contains(src, "- 1"):
		m.evalClaimSlot(conn, keys)
	case strings.Contains(src, "availableSlots") && strings.Contains(src, "+ 1"):
		if len(keys) == 5 {
			stored, ok := m.getAlive(keys[2])
			if !ok || stored.val != argv[1] {
				_, _ = conn.Write([]byte(":0\r\n"))
				return
			}
			delete(m.kv, keys[2])
			delete(m.lists, keys[3])
			scripts.Remove(keys[4], argv[2])
		}
		if current, ok := m.getAlive(keys[1]); !ok || current.val != argv[0] {
			_, _ = conn.Write([]byte(":0\r\n"))
			return
		}

		m.evalReleaseSlot(conn, keys[0])
	case strings.Contains(src, "redis.call('DEL'"):
		sess, ok := m.getAlive(keys[0])
		if ok && sess.val == argv[0] {
			delete(m.kv, keys[0])
			delete(m.kv, keys[1])
			_, _ = conn.Write([]byte(":2\r\n"))
			return
		}
		_, _ = conn.Write([]byte(":0\r\n"))
	default:
		_, _ = conn.Write([]byte("-ERR unknown script\r\n"))
	}
}

func (m *memRedisSrv) evalClaimSlot(conn net.Conn, keys []string) {
	sess, ok1 := m.getAlive(keys[0])
	rtEntry, ok2 := m.getAlive(keys[1])
	if !ok1 || !ok2 {
		_, _ = conn.Write([]byte("$-1\r\n"))
		return
	}
	var rt outbound.RuntimeState
	if json.Unmarshal([]byte(rtEntry.val), &rt) != nil || rt.AvailableSlots <= 0 {
		_, _ = conn.Write([]byte("$-1\r\n"))
		return
	}
	rt.AvailableSlots--
	b, _ := json.Marshal(rt)
	rtEntry.val = string(b)
	m.kv[keys[1]] = rtEntry
	_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(sess.val), sess.val)
}

func (m *memRedisSrv) evalReleaseSlot(conn net.Conn, key string) {
	rtEntry, ok := m.getAlive(key)
	if !ok {
		_, _ = conn.Write([]byte(":0\r\n"))
		return
	}
	var rt outbound.RuntimeState
	_ = json.Unmarshal([]byte(rtEntry.val), &rt)
	if rt.AvailableSlots < rt.MaxSlots {
		rt.AvailableSlots++
		b, _ := json.Marshal(rt)
		rtEntry.val = string(b)
		m.kv[key] = rtEntry
	}
	_, _ = fmt.Fprintf(conn, ":%d\r\n", rt.AvailableSlots)
}

func (m *memRedisSrv) removeSub(names []string, ch chan string) {
	m.mu.Lock()
	for _, n := range names {
		list := m.subs[n]
		for i, c := range list {
			if c == ch {
				m.subs[n] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	close(ch)
	m.mu.Unlock()
}

func readRESPArgs(rd *bufio.Reader) ([]string, error) {
	line, err := rd.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if !strings.HasPrefix(line, "*") {
		return nil, errors.New("expected array")
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, n)
	for range n {
		hdr, err := rd.ReadString('\n')
		if err != nil || !strings.HasPrefix(hdr, "$") {
			return nil, errors.New("expected bulk")
		}
		sz, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(hdr[1:], "\n"), "\r"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, sz+2)
		if _, err := io.ReadFull(rd, buf); err != nil {
			return nil, err
		}
		out = append(out, string(buf[:sz]))
	}
	return out, nil
}
