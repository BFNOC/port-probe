package server

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/chaos/port-probe/internal/config"
	"github.com/chaos/port-probe/internal/protocol"
)

var errSessionFatal = errors.New("session fatal: protocol desync")

const acceptGracePeriod = 3 * time.Second

// controlGrace 是等 client 回报结果时在拨号超时之外多给的余量。
// 原先控制通道等待时长与 client 拨号超时相同，被过滤的端口上 client 刚好
// 拨号超时、回报还在路上，server 已判定读超时并中止整个 session。
const controlGrace = 5 * time.Second

type Result struct {
	Port    int
	Success bool
	Err     string
}

type Server struct {
	cfg     *config.Config
	results []Result
	// notProbed 是 session 中止时还没来得及探测的端口数。
	notProbed int
	abortErr  error
}

func New(cfg *config.Config) *Server {
	return &Server{cfg: cfg}
}

func (s *Server) Run() error {
	addr := net.JoinHostPort(s.cfg.BindAddress, fmt.Sprintf("%d", s.cfg.ControlPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen control port %d: %w", s.cfg.ControlPort, err)
	}
	defer ln.Close()

	log.Printf("control channel listening on %s, waiting for client...", addr)

	conn, err := ln.Accept()
	if err != nil {
		return fmt.Errorf("accept: %w", err)
	}
	defer conn.Close()

	log.Printf("client connected: %s", conn.RemoteAddr())

	timeout := time.Duration(s.cfg.Timeout)
	reader := bufio.NewReaderSize(conn, protocol.MaxMessageSize+64)

	conn.SetReadDeadline(time.Now().Add(timeout + controlGrace))
	msg, err := protocol.Recv(reader)
	conn.SetReadDeadline(time.Time{})
	if err != nil {
		return fmt.Errorf("recv ready: %w", err)
	}
	if msg.Type != protocol.MsgReady {
		return fmt.Errorf("expected ready, got %s", msg.Type)
	}

	concurrency := s.cfg.Concurrency
	if msg.Proto < protocol.ProtoVersion {
		// 旧 client 串行处理 probe、不认 timeout_ms，并发发过去后面的端口会等不到回报而误判失步。
		log.Printf("WARNING: client speaks protocol %d (< %d, likely v0.1.x), falling back to concurrency 1; "+
			"its own -timeout (default 5s) must be <= %s or the session will abort. Upgrade the client.",
			msg.Proto, protocol.ProtoVersion, timeout+controlGrace)
		concurrency = 1
	}

	log.Printf("client ready, starting probe (timeout %s, concurrency %d)...", timeout, concurrency)

	ports := s.cfg.AllPorts()
	ss := newSession(conn, timeout)
	go ss.readLoop(reader)
	s.results = ss.run(ports, s.cfg.BindAddress, concurrency)
	s.notProbed = len(ports) - len(s.results)

	done := protocol.Message{Type: protocol.MsgDone}
	if s.abortErr = ss.err(); s.abortErr != nil {
		log.Printf("session aborted: %v", s.abortErr)
		done.Err = s.abortErr.Error()
	}
	if err := ss.send(done); err != nil {
		log.Printf("send done failed: %v", err)
	}

	s.printReport()
	return s.abortErr
}

type acceptResult struct {
	conn net.Conn
	err  error
}

// session 在一条控制通道上并发跑多个探测：每个探测按端口登记一个等待通道，
// readLoop 按回报里的端口把消息分发过去。任何协议异常都中止整个 session。
type session struct {
	conn    net.Conn
	timeout time.Duration
	// grace 默认 controlGrace，测试里调小以覆盖等不到回报的路径。
	grace time.Duration

	writeMu sync.Mutex

	mu       sync.Mutex
	pending  map[int]chan protocol.Message
	abortErr error
	aborted  chan struct{}
}

func newSession(conn net.Conn, timeout time.Duration) *session {
	return &session{
		conn:    conn,
		timeout: timeout,
		grace:   controlGrace,
		pending: make(map[int]chan protocol.Message),
		aborted: make(chan struct{}),
	}
}

// send 带写超时：client 卡住不读时发送缓冲会写满，没有超时 worker 会永远阻塞在这里。
func (ss *session) send(msg protocol.Message) error {
	ss.writeMu.Lock()
	defer ss.writeMu.Unlock()
	ss.conn.SetWriteDeadline(time.Now().Add(ss.timeout + ss.grace))
	return protocol.Send(ss.conn, msg)
}

// abort 只记录第一个致命错误。
func (ss *session) abort(err error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.abortErr == nil {
		ss.abortErr = err
		close(ss.aborted)
	}
}

func (ss *session) err() error {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.abortErr
}

func (ss *session) register(port int) chan protocol.Message {
	ch := make(chan protocol.Message, 1)
	ss.mu.Lock()
	ss.pending[port] = ch
	ss.mu.Unlock()
	return ch
}

func (ss *session) unregister(port int) {
	ss.mu.Lock()
	delete(ss.pending, port)
	ss.mu.Unlock()
}

func (ss *session) readLoop(reader *bufio.Reader) {
	for {
		msg, err := protocol.Recv(reader)
		if err != nil {
			ss.abort(fmt.Errorf("%w: control channel read failed: %v", errSessionFatal, err))
			return
		}
		if msg.Type != protocol.MsgProbeOK && msg.Type != protocol.MsgProbeFail {
			ss.abort(fmt.Errorf("%w: unexpected message type %s (port %d)", errSessionFatal, msg.Type, msg.Port))
			return
		}
		ss.mu.Lock()
		ch, ok := ss.pending[msg.Port]
		delete(ss.pending, msg.Port)
		ss.mu.Unlock()
		if !ok {
			ss.abort(fmt.Errorf("%w: %s for port %d which has no probe in flight", errSessionFatal, msg.Type, msg.Port))
			return
		}
		ch <- msg
	}
}

// run 用 concurrency 个 worker 探测 ports，返回已探测端口的结果（按端口排序）。
// session 中止后不再派发新端口。
func (ss *session) run(ports []int, bindAddr string, concurrency int) []Result {
	jobs := make(chan int)
	go func() {
		defer close(jobs)
		for _, p := range ports {
			select {
			case jobs <- p:
			case <-ss.aborted:
				return
			}
		}
	}()

	var (
		mu      sync.Mutex
		results []Result
		wg      sync.WaitGroup
	)
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for port := range jobs {
				// 派发端口和 abort 同时就绪时 select 随机选，这里兜底，中止后的端口记为未探测。
				select {
				case <-ss.aborted:
					continue
				default:
				}
				r, ok := ss.probePort(bindAddr, port)
				if !ok {
					continue
				}
				status := "OK"
				if !r.Success {
					status = fmt.Sprintf("FAIL (%s)", r.Err)
				}
				log.Printf("  port %d: %s", port, status)
				mu.Lock()
				results = append(results, r)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool { return results[i].Port < results[j].Port })
	return results
}

// probePort 的 ok=false 表示 session 已中止、该端口结果未定，计入未探测而不是失败。
func (ss *session) probePort(bindAddr string, port int) (Result, bool) {
	probeAddr := net.JoinHostPort(bindAddr, fmt.Sprintf("%d", port))
	probeLn, err := net.Listen("tcp", probeAddr)
	if err != nil {
		// fd 耗尽时后面每个端口都会 listen 失败，继续跑只会得到一串假 FAIL。
		if errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) {
			ss.abort(fmt.Errorf("server out of file descriptors on port %d, lower concurrency or raise ulimit -n: %w", port, err))
			return Result{}, false
		}
		return Result{Port: port, Err: fmt.Sprintf("server listen: %v", err)}, true
	}
	// Accept 没有 deadline，靠 Close 唤醒；每条路径都先 Close 再 drain。
	acceptCh := make(chan acceptResult, 1)
	go func() {
		c, err := probeLn.Accept()
		acceptCh <- acceptResult{conn: c, err: err}
	}()
	closeListener := func() {
		probeLn.Close()
		drainAccept(acceptCh)
	}

	// 先登记再发 probe，避免回报比登记先到。
	replyCh := ss.register(port)
	probeMsg := protocol.Message{Type: protocol.MsgProbe, Port: port, TimeoutMs: int(ss.timeout / time.Millisecond)}
	if err := ss.send(probeMsg); err != nil {
		ss.unregister(port)
		closeListener()
		ss.abort(fmt.Errorf("%w: control channel write failed on port %d: %v", errSessionFatal, port, err))
		return Result{}, false
	}

	ctrlWait := ss.timeout + ss.grace
	timer := time.NewTimer(ctrlWait)
	defer timer.Stop()

	var msg protocol.Message
	select {
	case msg = <-replyCh:
	case <-ss.aborted:
		ss.unregister(port)
		closeListener()
		return Result{}, false
	case <-timer.C:
		ss.unregister(port)
		closeListener()
		ss.abort(fmt.Errorf("%w: no reply for port %d within %s", errSessionFatal, port, ctrlWait))
		return Result{}, false
	}

	if msg.Type == protocol.MsgProbeFail {
		closeListener()
		return Result{Port: port, Err: msg.Err}, true
	}

	// probe_ok：client 握手成功，确认连接确实到了本机监听（而不是被中间设备代答）。
	select {
	case ar := <-acceptCh:
		probeLn.Close()
		if ar.conn != nil {
			ar.conn.Close()
			return Result{Port: port, Success: true}, true
		}
		if errors.Is(ar.err, syscall.EMFILE) || errors.Is(ar.err, syscall.ENFILE) {
			ss.abort(fmt.Errorf("server out of file descriptors accepting port %d, lower concurrency or raise ulimit -n: %w", port, ar.err))
			return Result{}, false
		}
		return Result{Port: port, Err: fmt.Sprintf("client ok but accept failed: %v", ar.err)}, true
	case <-time.After(acceptGracePeriod):
		closeListener()
		return Result{Port: port, Err: "client ok but accept timed out"}, true
	}
}

func drainAccept(ch <-chan acceptResult) {
	ar := <-ch
	if ar.conn != nil {
		ar.conn.Close()
	}
}

func (s *Server) printReport() {
	fmt.Println("\n========== Port Probe Report ==========")
	fmt.Printf("Total ports: %d\n", len(s.results)+s.notProbed)

	var passed, failed int
	for _, r := range s.results {
		if r.Success {
			passed++
		} else {
			failed++
		}
	}
	fmt.Printf("Passed: %d, Failed: %d\n", passed, failed)
	if s.notProbed > 0 {
		fmt.Printf("Not probed: %d (session aborted: %v)\n", s.notProbed, s.abortErr)
	}
	fmt.Println("----------------------------------------")

	for _, r := range s.results {
		if r.Success {
			fmt.Printf("  [OK]   port %d\n", r.Port)
		} else {
			fmt.Printf("  [FAIL] port %d - %s\n", r.Port, r.Err)
		}
	}
	fmt.Println("========================================")
}
