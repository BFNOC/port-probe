package client

import (
	"bufio"
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"github.com/chaos/port-probe/internal/protocol"
)

type Client struct {
	serverAddr string
	timeout    time.Duration
}

func New(serverAddr string, timeout time.Duration) *Client {
	return &Client{serverAddr: serverAddr, timeout: timeout}
}

func (c *Client) Run() error {
	conn, err := net.Dial("tcp", c.serverAddr)
	if err != nil {
		return fmt.Errorf("connect to control channel %s: %w", c.serverAddr, err)
	}
	defer conn.Close()

	log.Printf("connected to server control channel: %s", c.serverAddr)

	if err := protocol.Send(conn, protocol.Message{Type: protocol.MsgReady, Proto: protocol.ProtoVersion}); err != nil {
		return fmt.Errorf("send ready: %w", err)
	}

	reader := bufio.NewReader(conn)
	serverHost, _, err := net.SplitHostPort(c.serverAddr)
	if err != nil {
		return fmt.Errorf("parse server address: %w", err)
	}

	// 并发度由 server 控制：server 同时在途的 probe 不超过它配置的 concurrency。
	var (
		writeMu     sync.Mutex
		stopped     bool
		wg          sync.WaitGroup
		lastTimeout time.Duration
	)
	// stop 之后在途探测的回报直接丢弃，避免会话已结束时刷一串 broken pipe 盖住真正的错误。
	stop := func() {
		writeMu.Lock()
		stopped = true
		writeMu.Unlock()
	}
	send := func(msg protocol.Message) {
		writeMu.Lock()
		defer writeMu.Unlock()
		if stopped {
			return
		}
		if err := protocol.Send(conn, msg); err != nil {
			// 控制通道写失败，关掉连接让主循环的 Recv 报错退出。
			log.Printf("send %s for port %d failed: %v", msg.Type, msg.Port, err)
			stopped = true
			conn.Close()
		}
	}

	for {
		msg, err := protocol.Recv(reader)
		if err != nil {
			stop()
			return fmt.Errorf("recv: %w", err)
		}

		switch msg.Type {
		case protocol.MsgProbe:
			timeout := c.timeout
			if msg.TimeoutMs > 0 {
				timeout = time.Duration(msg.TimeoutMs) * time.Millisecond
			}
			if timeout != lastTimeout {
				log.Printf("probe timeout: %s", timeout)
				lastTimeout = timeout
			}
			wg.Add(1)
			go func(port int) {
				defer wg.Done()
				send(probe(serverHost, port, timeout))
			}(msg.Port)
		case protocol.MsgDone:
			if msg.Err != "" {
				stop()
				return fmt.Errorf("server aborted session: %s", msg.Err)
			}
			wg.Wait()
			log.Printf("probe complete")
			return nil
		default:
			stop()
			return fmt.Errorf("protocol error: unexpected message type %s from server", msg.Type)
		}
	}
}

func probe(serverHost string, port int, timeout time.Duration) protocol.Message {
	addr := net.JoinHostPort(serverHost, fmt.Sprintf("%d", port))
	probeConn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		log.Printf("  port %d: FAIL (%v)", port, err)
		return protocol.Message{Type: protocol.MsgProbeFail, Port: port, Err: err.Error()}
	}
	probeConn.Close()
	log.Printf("  port %d: OK", port)
	return protocol.Message{Type: protocol.MsgProbeOK, Port: port}
}
