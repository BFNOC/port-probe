package client

import (
	"bufio"
	"fmt"
	"log"
	"net"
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

	if err := protocol.Send(conn, protocol.Message{Type: protocol.MsgReady}); err != nil {
		return fmt.Errorf("send ready: %w", err)
	}

	reader := bufio.NewReader(conn)
	serverHost, _, err := net.SplitHostPort(c.serverAddr)
	if err != nil {
		return fmt.Errorf("parse server address: %w", err)
	}

	for {
		msg, err := protocol.Recv(reader)
		if err != nil {
			return fmt.Errorf("recv: %w", err)
		}

		switch msg.Type {
		case protocol.MsgProbe:
			if err := c.handleProbe(conn, serverHost, msg.Port); err != nil {
				return fmt.Errorf("handle probe port %d: %w", msg.Port, err)
			}
		case protocol.MsgDone:
			log.Printf("probe complete")
			return nil
		default:
			return fmt.Errorf("protocol error: unexpected message type %s from server", msg.Type)
		}
	}
}

func (c *Client) handleProbe(conn net.Conn, serverHost string, port int) error {
	addr := net.JoinHostPort(serverHost, fmt.Sprintf("%d", port))
	probeConn, err := net.DialTimeout("tcp", addr, c.timeout)
	if err != nil {
		log.Printf("  port %d: FAIL (%v)", port, err)
		return protocol.Send(conn, protocol.Message{
			Type: protocol.MsgProbeFail,
			Port: port,
			Err:  err.Error(),
		})
	}
	probeConn.Close()
	log.Printf("  port %d: OK", port)
	return protocol.Send(conn, protocol.Message{
		Type: protocol.MsgProbeOK,
		Port: port,
	})
}
