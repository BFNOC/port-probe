package protocol

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
)

const MaxMessageSize = 4096

type MsgType string

const (
	MsgReady     MsgType = "ready"
	MsgProbe     MsgType = "probe"
	MsgProbeOK   MsgType = "probe_ok"
	MsgProbeFail MsgType = "probe_fail"
	MsgDone      MsgType = "done"
)

type Message struct {
	Type MsgType `json:"type"`
	Port int     `json:"port,omitempty"`
	Err  string  `json:"err,omitempty"`
}

func Send(conn net.Conn, msg Message) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	if len(data) > MaxMessageSize {
		return fmt.Errorf("outbound message too large: %d bytes", len(data))
	}
	data = append(data, '\n')
	_, err = conn.Write(data)
	return err
}

func Recv(reader *bufio.Reader) (Message, error) {
	line, isPrefix, err := reader.ReadLine()
	if err != nil {
		return Message{}, err
	}
	if isPrefix {
		return Message{}, fmt.Errorf("message exceeds buffer size")
	}
	if len(line) > MaxMessageSize {
		return Message{}, fmt.Errorf("message too large: %d bytes", len(line))
	}
	var msg Message
	if err := json.Unmarshal(line, &msg); err != nil {
		return Message{}, fmt.Errorf("unmarshal: %w", err)
	}
	if msg.Type == "" {
		return Message{}, fmt.Errorf("missing message type")
	}
	switch msg.Type {
	case MsgReady, MsgDone:
	case MsgProbe, MsgProbeOK, MsgProbeFail:
		if msg.Port < 1 || msg.Port > 65535 {
			return Message{}, fmt.Errorf("invalid port %d for message type %s", msg.Port, msg.Type)
		}
	default:
		return Message{}, fmt.Errorf("unknown message type: %s", msg.Type)
	}
	return msg, nil
}
