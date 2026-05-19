package server

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"time"

	"github.com/chaos/port-probe/internal/config"
	"github.com/chaos/port-probe/internal/protocol"
)

var errSessionFatal = errors.New("session fatal: protocol desync")

const acceptGracePeriod = 3 * time.Second

type Result struct {
	Port    int
	Success bool
	Err     string
}

type Server struct {
	cfg     *config.Config
	results []Result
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

	timeout := time.Duration(s.cfg.Timeout) * time.Second
	reader := bufio.NewReaderSize(conn, protocol.MaxMessageSize+64)

	conn.SetReadDeadline(time.Now().Add(timeout))
	msg, err := protocol.Recv(reader)
	conn.SetReadDeadline(time.Time{})
	if err != nil {
		return fmt.Errorf("recv ready: %w", err)
	}
	if msg.Type != protocol.MsgReady {
		return fmt.Errorf("expected ready, got %s", msg.Type)
	}

	log.Printf("client ready, starting probe...")

	ports := s.cfg.AllPorts()

	for _, port := range ports {
		result, err := s.probePort(conn, reader, port, timeout)
		s.results = append(s.results, result)

		status := "OK"
		if !result.Success {
			status = fmt.Sprintf("FAIL (%s)", result.Err)
		}
		log.Printf("  port %d: %s", port, status)

		if err != nil {
			log.Printf("session aborted: %v", err)
			break
		}
	}

	_ = protocol.Send(conn, protocol.Message{Type: protocol.MsgDone})

	s.printReport()
	return nil
}

type acceptResult struct {
	conn net.Conn
	err  error
}

func (s *Server) probePort(ctrlConn net.Conn, reader *bufio.Reader, port int, timeout time.Duration) (Result, error) {
	probeAddr := net.JoinHostPort(s.cfg.BindAddress, fmt.Sprintf("%d", port))
	probeLn, err := net.Listen("tcp", probeAddr)
	if err != nil {
		return Result{Port: port, Success: false, Err: fmt.Sprintf("server listen: %v", err)}, nil
	}

	if err := protocol.Send(ctrlConn, protocol.Message{Type: protocol.MsgProbe, Port: port}); err != nil {
		probeLn.Close()
		return Result{Port: port, Success: false, Err: fmt.Sprintf("send probe: %v", err)},
			fmt.Errorf("%w: control channel write failed", errSessionFatal)
	}

	acceptCh := make(chan acceptResult, 1)
	go func() {
		if err := probeLn.(*net.TCPListener).SetDeadline(time.Now().Add(timeout)); err != nil {
			acceptCh <- acceptResult{err: err}
			return
		}
		c, err := probeLn.Accept()
		acceptCh <- acceptResult{conn: c, err: err}
	}()

	ctrlConn.SetReadDeadline(time.Now().Add(timeout))
	msg, err := protocol.Recv(reader)
	ctrlConn.SetReadDeadline(time.Time{})

	if err != nil {
		probeLn.Close()
		drainAccept(acceptCh)
		return Result{Port: port, Success: false, Err: fmt.Sprintf("control recv: %v", err)},
			fmt.Errorf("%w: control channel read failed: %v", errSessionFatal, err)
	}

	if msg.Port != port {
		probeLn.Close()
		drainAccept(acceptCh)
		return Result{Port: port, Success: false, Err: fmt.Sprintf("port mismatch: expected %d, got %d", port, msg.Port)},
			fmt.Errorf("%w: port mismatch", errSessionFatal)
	}

	switch msg.Type {
	case protocol.MsgProbeFail:
		probeLn.Close()
		drainAccept(acceptCh)
		return Result{Port: port, Success: false, Err: msg.Err}, nil

	case protocol.MsgProbeOK:
		select {
		case ar := <-acceptCh:
			probeLn.Close()
			if ar.conn != nil {
				ar.conn.Close()
				return Result{Port: port, Success: true}, nil
			}
			return Result{Port: port, Success: false, Err: fmt.Sprintf("client ok but accept failed: %v", ar.err)}, nil
		case <-time.After(acceptGracePeriod):
			probeLn.Close()
			drainAccept(acceptCh)
			return Result{Port: port, Success: false, Err: "client ok but accept timed out"}, nil
		}

	default:
		probeLn.Close()
		drainAccept(acceptCh)
		return Result{Port: port, Success: false, Err: fmt.Sprintf("unexpected message type: %s", msg.Type)},
			fmt.Errorf("%w: unexpected message type %s", errSessionFatal, msg.Type)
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
	fmt.Printf("Total ports: %d\n", len(s.results))

	var passed, failed int
	for _, r := range s.results {
		if r.Success {
			passed++
		} else {
			failed++
		}
	}
	fmt.Printf("Passed: %d, Failed: %d\n", passed, failed)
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
