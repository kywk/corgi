package redis

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	r "github.com/redis/go-redis/v9"
)

func TestValidationGuards(t *testing.T) {
	ctx := t.Context()
	if _, err := Allow(ctx, nil, "", 1, time.Second); err == nil {
		t.Fatal("expected invalid rate limit error")
	}
	if err := Publish(ctx, nil, "ch", "x"); err == nil {
		t.Fatal("expected invalid publish error")
	}
	if _, err := Subscribe(ctx, nil, "ch"); err == nil {
		t.Fatal("expected invalid subscribe error")
	}
	if err := EvalScript(ctx, nil, NewScript("return 1"), nil).Err(); err == nil {
		t.Fatal("expected invalid eval error")
	}
}

func TestPublishSubscribeAndEval(t *testing.T) {
	client := openTestClient(t)
	ctx := t.Context()

	sub, err := Subscribe(ctx, client, "test:chan")
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer sub.Close()

	if err := Publish(ctx, client, "test:chan", "hello"); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	msg, err := sub.ReceiveMessage(ctx)
	if err != nil {
		t.Fatalf("ReceiveMessage: %v", err)
	}
	if msg.Channel != "test:chan" || msg.Payload != "hello" {
		t.Fatalf("unexpected message: %+v", msg)
	}

	s := NewScript(`return ARGV[1]`)
	got, err := EvalScript(ctx, client, s, []string{"k"}, "ok").Result()
	if err != nil || got != "ok" {
		t.Fatalf("EvalScript got=%v err=%v", got, err)
	}
}

func openTestClient(t *testing.T) r.UniversalClient {
	t.Helper()
	if addr := os.Getenv("GATEWAY_TEST_REDIS_ADDR"); addr != "" {
		c := New(r.UniversalOptions{Addrs: []string{addr}})
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &stubRedis{subs: map[string][]chan string{}}
	go srv.serve(ln)
	t.Cleanup(func() { _ = ln.Close() })

	c := New(r.UniversalOptions{Addrs: []string{ln.Addr().String()}})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

type stubRedis struct {
	mu   sync.Mutex
	subs map[string][]chan string
}

func (s *stubRedis) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *stubRedis) handle(conn net.Conn) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	var subCh chan string
	var subNames []string
	defer func() {
		if subCh != nil {
			s.removeSub(subNames, subCh)
		}
	}()
	for {
		args, err := readRESP(rd)
		if err != nil || len(args) == 0 {
			return
		}
		cmd := strings.ToUpper(args[0])
		switch cmd {
		case "PING":
			_, _ = conn.Write([]byte("+PONG\r\n"))
		case "HELLO":
			_, _ = conn.Write([]byte("*2\r\n$5\r\nproto\r\n:2\r\n"))
		case "CLIENT", "SELECT":
			_, _ = conn.Write([]byte("+OK\r\n"))
		case "QUIT":
			_, _ = conn.Write([]byte("+OK\r\n"))
			return
		case "SUBSCRIBE":
			if subCh == nil {
				subCh = make(chan string, 16)
				go func() {
					for m := range subCh {
						_, _ = conn.Write([]byte(m))
					}
				}()
			}
			s.mu.Lock()
			for i, ch := range args[1:] {
				s.subs[ch] = append(s.subs[ch], subCh)
				subNames = append(subNames, ch)
				msg := fmt.Sprintf("*3\r\n$9\r\nsubscribe\r\n$%d\r\n%s\r\n:%d\r\n", len(ch), ch, i+1)
				subCh <- msg
			}
			s.mu.Unlock()
		case "PUBLISH":
			ch, payload := args[1], args[2]
			frame := fmt.Sprintf("*3\r\n$7\r\nmessage\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n", len(ch), ch, len(payload), payload)
			s.mu.Lock()
			targets := append([]chan string(nil), s.subs[ch]...)
			s.mu.Unlock()
			for _, target := range targets {
				target <- frame
			}
			_, _ = fmt.Fprintf(conn, ":%d\r\n", len(targets))
		case "EVAL", "EVALSHA":
			// Echo ARGV[1] (idx: cmd, script/sha, numkeys, keys..., args...)
			nKeys, _ := strconv.Atoi(args[2])
			val := ""
			if len(args) > 3+nKeys {
				val = args[3+nKeys]
			}
			_, _ = fmt.Fprintf(conn, "$%d\r\n%s\r\n", len(val), val)
		default:
			_, _ = conn.Write([]byte("-ERR unsupported\r\n"))
		}
	}
}

func (s *stubRedis) removeSub(names []string, ch chan string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range names {
		list := s.subs[n]
		for i, c := range list {
			if c == ch {
				s.subs[n] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
	close(ch)
}

func readRESP(rd *bufio.Reader) ([]string, error) {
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
