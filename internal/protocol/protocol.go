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
	// TimeoutMs 由 server 在 probe 消息里下发，client 按它拨号，
	// 保证 client 一定先于 server 的控制通道等待超时给出结果。
	TimeoutMs int `json:"timeout_ms,omitempty"`
	// Proto 由 client 在 ready 里上报；v0.1.x 不带，解析为 0。
	Proto int `json:"proto,omitempty"`
}

// ProtoVersion 2：client 并发处理 probe，并按 timeout_ms 拨号。
const ProtoVersion = 2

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
		if msg.TimeoutMs < 0 {
			return Message{}, fmt.Errorf("invalid timeout_ms %d for port %d", msg.TimeoutMs, msg.Port)
		}
	default:
		return Message{}, fmt.Errorf("unknown message type: %s", msg.Type)
	}
	return msg, nil
}
