package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// faultProxy 是無相依的本機 TCP proxy，可模擬：中斷、拒絕 WebSocket 升級、下游讀取逾時。
// 多個上游以輪詢分配新連線，上游無法連線時改試下一個（供 Gateway 滾動重啟使用）。
// 在 toxiproxy 不可用時使用；只接受本機迴路的監聽與上游位址。
type faultProxy struct {
	ln        net.Listener
	upstreams []string
	down      atomic.Bool
	rejectUp  atomic.Int32 // 0 = 不拒絕，其他值為回應的 HTTP 狀態
	readTO    atomic.Int64 // 奈秒；0 = 不限
	next      atomic.Uint64
	mu        sync.Mutex
	conns     map[net.Conn]struct{}
	closed    atomic.Bool
}

func newFaultProxy(listen string, upstreams []string) (*faultProxy, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return nil, err
	}
	if err := guardHost(host, port); err != nil {
		return nil, err
	}
	for _, u := range upstreams {
		h, p, err := net.SplitHostPort(u)
		if err != nil {
			return nil, err
		}
		if err := guardHost(h, p); err != nil {
			return nil, err
		}
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, err
	}
	p := &faultProxy{ln: ln, upstreams: upstreams, conns: map[net.Conn]struct{}{}}
	go p.serve()
	return p, nil
}

func (p *faultProxy) Addr() string { return p.ln.Addr().String() }

func (p *faultProxy) Close() {
	p.closed.Store(true)
	_ = p.ln.Close()
	p.dropAll()
}

func (p *faultProxy) track(c net.Conn) {
	p.mu.Lock()
	p.conns[c] = struct{}{}
	p.mu.Unlock()
}

func (p *faultProxy) untrack(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
}

func (p *faultProxy) dropAll() {
	p.mu.Lock()
	for c := range p.conns {
		_ = c.Close()
	}
	p.mu.Unlock()
}

// Down 模擬網路中斷：關閉既有連線，新連線立即被重設。
func (p *faultProxy) Down() { p.down.Store(true); p.dropAll() }
func (p *faultProxy) Up()   { p.down.Store(false) }

func (p *faultProxy) RejectUpgrade(status int) { p.rejectUp.Store(int32(status)) }
func (p *faultProxy) ReadTimeout(d time.Duration) {
	p.readTO.Store(int64(d))
}

func (p *faultProxy) serve() {
	for {
		c, err := p.ln.Accept()
		if err != nil {
			if p.closed.Load() {
				return
			}
			continue
		}
		go p.handle(c)
	}
}

func (p *faultProxy) dialUpstream() (net.Conn, error) {
	start := int(p.next.Add(1))
	var last error
	for i := 0; i < len(p.upstreams); i++ {
		u := p.upstreams[(start+i)%len(p.upstreams)]
		conn, err := net.DialTimeout("tcp", u, 2*time.Second)
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}

func (p *faultProxy) handle(client net.Conn) {
	if p.down.Load() {
		_ = client.Close()
		return
	}
	p.track(client)
	defer p.untrack(client)
	defer client.Close()

	br := bufio.NewReader(client)
	// 讀第一個請求的標頭，判斷是否為 WebSocket 升級；其後的位元組原樣轉送。
	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	var head bytes.Buffer
	for {
		line, err := br.ReadBytes('\n')
		head.Write(line)
		if err != nil {
			return
		}
		if len(bytes.TrimSpace(line)) == 0 || head.Len() > 16<<10 {
			break
		}
	}
	_ = client.SetReadDeadline(time.Time{})
	if status := int(p.rejectUp.Load()); status != 0 && isUpgrade(head.Bytes()) {
		_, _ = io.WriteString(client, "HTTP/1.1 "+itoa(status)+" "+http.StatusText(status)+"\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
		return
	}
	up, err := p.dialUpstream()
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
		return
	}
	p.track(up)
	defer p.untrack(up)
	defer up.Close()
	if _, err := up.Write(head.Bytes()); err != nil {
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // 客戶端 → 上游
		defer wg.Done()
		_, _ = io.Copy(up, br)
		_ = up.Close()
	}()
	go func() { // 上游 → 客戶端；下游閒置超過 readTO 即中斷（比照 proxy_read_timeout）
		defer wg.Done()
		buf := make([]byte, 32<<10)
		for {
			if d := time.Duration(p.readTO.Load()); d > 0 {
				_ = up.SetReadDeadline(time.Now().Add(d))
			} else {
				_ = up.SetReadDeadline(time.Time{})
			}
			n, err := up.Read(buf)
			if n > 0 {
				if _, werr := client.Write(buf[:n]); werr != nil {
					break
				}
			}
			if err != nil {
				var ne net.Error
				if errors.As(err, &ne) && ne.Timeout() && time.Duration(p.readTO.Load()) > 0 {
					_, _ = io.WriteString(client, "HTTP/1.1 504 Gateway Timeout\r\nConnection: close\r\nContent-Length: 0\r\n\r\n")
				}
				break
			}
		}
		_ = client.Close()
	}()
	wg.Wait()
}

func isUpgrade(head []byte) bool {
	h := strings.ToLower(string(head))
	return strings.Contains(h, "upgrade: websocket")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
