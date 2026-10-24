package server

import (
	"bufio"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/chaos/port-probe/internal/client"
	"github.com/chaos/port-probe/internal/config"
	"github.com/chaos/port-probe/internal/protocol"
)

func freePorts(t *testing.T, n int) []int {
	t.Helper()
	var lns []net.Listener
	var ports []int
	for i := 0; i < n; i++ {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		lns = append(lns, ln)
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
	}
	for _, ln := range lns {
		ln.Close()
	}
	return ports
}

// 被过滤端口上 client 拨号要整整 timeout 才失败，回报晚于 timeout 到达且乱序，
// server 不能因此判定控制通道失步。
func TestSlowOutOfOrderFailIsNotFatal(t *testing.T) {
	ports := freePorts(t, 2)
	srvConn, cliConn := net.Pipe()
	defer srvConn.Close()
	defer cliConn.Close()

	timeout := 500 * time.Millisecond
	go func() {
		r := bufio.NewReader(cliConn)
		var got []protocol.Message
		for len(got) < 2 {
			msg, err := protocol.Recv(r)
			if err != nil {
				t.Errorf("fake client recv: %v", err)
				return
			}
			if msg.TimeoutMs != 500 {
				t.Errorf("timeout_ms = %d, want 500", msg.TimeoutMs)
			}
			got = append(got, msg)
		}
		time.Sleep(timeout + 200*time.Millisecond)
		for i := len(got) - 1; i >= 0; i-- {
			protocol.Send(cliConn, protocol.Message{Type: protocol.MsgProbeFail, Port: got[i].Port, Err: "dial timeout"})
		}
	}()

	ss := newSession(srvConn, timeout)
	go ss.readLoop(bufio.NewReader(srvConn))
	results := ss.run(ports, "127.0.0.1", 2)

	if err := ss.err(); err != nil {
		t.Fatalf("session aborted: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2: %+v", len(results), results)
	}
	for _, r := range results {
		if r.Success || r.Err != "dial timeout" {
			t.Fatalf("unexpected result: %+v", r)
		}
	}
}

// 真实 client 对本机并发探测，端口数多于并发数，全部应为 OK。
func TestConcurrentEndToEnd(t *testing.T) {
	ports := freePorts(t, 21)
	ctrlPort, probePorts := ports[0], ports[1:]

	cfg := &config.Config{
		ControlPort: ctrlPort,
		BindAddress: "127.0.0.1",
		Timeout:     config.Duration(time.Second),
		Concurrency: 4,
	}
	for _, p := range probePorts {
		cfg.Ports = append(cfg.Ports, config.PortRange{Start: p, End: p})
	}
	s := New(cfg)
	srvErr := make(chan error, 1)
	go func() { srvErr <- s.Run() }()

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(ctrlPort))
	var cliErr error
	for i := 0; i < 50; i++ {
		// 只在 server 还没开始监听时重试，其他错误直接报出来。
		if cliErr = client.New(addr, time.Second).Run(); !errors.Is(cliErr, syscall.ECONNREFUSED) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cliErr != nil {
		t.Fatalf("client: %v", cliErr)
	}
	if err := <-srvErr; err != nil {
		t.Fatalf("server: %v", err)
	}
	if s.notProbed != 0 || len(s.results) != len(probePorts) {
		t.Fatalf("results %d, not probed %d, want %d probed", len(s.results), s.notProbed, len(probePorts))
	}
	for _, r := range s.results {
		if !r.Success {
			t.Errorf("port %d failed: %s", r.Port, r.Err)
		}
	}
}

// drainProbes 模拟 client 持续读控制通道（net.Pipe 不读写端会阻塞），每条 probe 交给 onProbe。
func drainProbes(t *testing.T, conn net.Conn, onProbe func(protocol.Message)) {
	go func() {
		r := bufio.NewReader(conn)
		for {
			msg, err := protocol.Recv(r)
			if err != nil {
				return
			}
			if msg.Type == protocol.MsgProbe {
				onProbe(msg)
			}
		}
	}()
}

// 收到没有在途探测的端口的回报要中止 session；在途端口结果未定，不能算成失败。
func TestAbortOnUnknownPortReply(t *testing.T) {
	ports := freePorts(t, 10)
	srvConn, cliConn := net.Pipe()
	defer srvConn.Close()
	defer cliConn.Close()

	var once sync.Once
	drainProbes(t, cliConn, func(protocol.Message) {
		once.Do(func() {
			go protocol.Send(cliConn, protocol.Message{Type: protocol.MsgProbeOK, Port: 1})
		})
	})

	ss := newSession(srvConn, time.Second)
	go ss.readLoop(bufio.NewReader(srvConn))
	results := ss.run(ports, "127.0.0.1", 2)

	if err := ss.err(); !errors.Is(err, errSessionFatal) || !strings.Contains(err.Error(), "port 1 ") {
		t.Fatalf("abort err = %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("in-flight ports counted as results: %+v", results)
	}
}

// client 一直不回报，等满 timeout+grace 要中止 session。
func TestNoReplyAborts(t *testing.T) {
	ports := freePorts(t, 3)
	srvConn, cliConn := net.Pipe()
	defer srvConn.Close()
	defer cliConn.Close()
	drainProbes(t, cliConn, func(protocol.Message) {})

	ss := newSession(srvConn, 50*time.Millisecond)
	ss.grace = 50 * time.Millisecond
	go ss.readLoop(bufio.NewReader(srvConn))
	results := ss.run(ports, "127.0.0.1", 2)

	if err := ss.err(); err == nil || !strings.Contains(err.Error(), "no reply for port") {
		t.Fatalf("abort err = %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("unexpected results: %+v", results)
	}
}

// v0.1.x client 的 ready 不带 proto，server 要退回串行：回报前不能收到下一条 probe。
func TestOldClientFallsBackToSerial(t *testing.T) {
	ports := freePorts(t, 4)
	ctrlPort, probePorts := ports[0], ports[1:]
	cfg := &config.Config{
		ControlPort: ctrlPort,
		BindAddress: "127.0.0.1",
		Timeout:     config.Duration(time.Second),
		Concurrency: 4,
	}
	for _, p := range probePorts {
		cfg.Ports = append(cfg.Ports, config.PortRange{Start: p, End: p})
	}
	s := New(cfg)
	srvErr := make(chan error, 1)
	go func() { srvErr <- s.Run() }()

	var conn net.Conn
	var err error
	for i := 0; i < 50; i++ {
		if conn, err = net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(ctrlPort))); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	protocol.Send(conn, protocol.Message{Type: protocol.MsgReady})
	r := bufio.NewReader(conn)
	for {
		msg, err := protocol.Recv(r)
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		if msg.Type == protocol.MsgDone {
			break
		}
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if extra, err := protocol.Recv(r); err == nil {
			t.Fatalf("got %s for port %d while port %d still in flight", extra.Type, extra.Port, msg.Port)
		}
		conn.SetReadDeadline(time.Time{})
		protocol.Send(conn, protocol.Message{Type: protocol.MsgProbeFail, Port: msg.Port, Err: "filtered"})
	}

	if err := <-srvErr; err != nil {
		t.Fatalf("server: %v", err)
	}
	if len(s.results) != len(probePorts) {
		t.Fatalf("got %d results, want %d", len(s.results), len(probePorts))
	}
}
