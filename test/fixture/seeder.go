package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"time"
)

const (
	protocol        = "BitTorrent protocol"
	handshakeLength = 1 + len(protocol) + 8 + 20 + 20
	peerID          = "-PF0001-projpirafixt"
	maxBlock        = 1 << 14
	maxMessage      = 1 << 17
	peerTimeout     = 5 * time.Minute
)

// Message types of BEP 3 that a seeder handles.
const (
	messageUnchoke    = 1
	messageInterested = 2
	messageBitfield   = 5
	messageRequest    = 6
	messagePiece      = 7
)

type seeder struct {
	torrents map[infoHash]*torrent
	throttle *throttle
}

func (s *seeder) serve(listener net.Listener) error {
	for {
		connection, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer connection.Close()
			err := s.upload(connection)
			log.Printf("peer %s left: %v", connection.RemoteAddr(), err)
		}()
	}
}

func (s *seeder) upload(connection net.Conn) error {
	if err := connection.SetDeadline(time.Now().Add(peerTimeout)); err != nil {
		return err
	}
	reader := bufio.NewReader(connection)
	t, err := s.readHandshake(reader)
	if err != nil {
		return err
	}
	if _, err := connection.Write(greeting(t)); err != nil {
		return err
	}
	log.Printf("peer %s joined %s", connection.RemoteAddr(), t.title)
	for {
		if err := connection.SetDeadline(time.Now().Add(peerTimeout)); err != nil {
			return err
		}
		if err := s.answer(connection, reader, t); err != nil {
			return err
		}
	}
}

func (s *seeder) readHandshake(reader io.Reader) (*torrent, error) {
	var handshake [handshakeLength]byte
	if _, err := io.ReadFull(reader, handshake[:]); err != nil {
		return nil, fmt.Errorf("read handshake: %w", err)
	}
	if handshake[0] != byte(len(protocol)) || string(handshake[1:20]) != protocol {
		return nil, errors.New("not a plain BitTorrent handshake")
	}
	t := s.torrents[infoHash(handshake[28:48])]
	if t == nil {
		return nil, fmt.Errorf("unknown torrent %x", handshake[28:48])
	}
	return t, nil
}

// greeting is the handshake followed by a bitfield that says the seeder has every piece.
func greeting(t *torrent) []byte {
	out := append([]byte{byte(len(protocol))}, protocol...)
	out = append(out, make([]byte, 8)...)
	out = append(out, t.hash[:]...)
	out = append(out, peerID...)
	count := t.pieceCount()
	bitfield := make([]byte, (count+7)/8)
	for i := range count {
		bitfield[i/8] |= 0x80 >> (i % 8)
	}
	return append(out, message(messageBitfield, bitfield)...)
}

func message(kind byte, payload []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(1+len(payload)))
	return append(append(out, kind), payload...)
}

func (s *seeder) answer(writer io.Writer, reader io.Reader, t *torrent) error {
	kind, payload, err := readMessage(reader)
	if err != nil {
		return err
	}
	switch kind {
	case messageInterested:
		_, err := writer.Write(message(messageUnchoke, nil))
		return err
	case messageRequest:
		block, err := t.block(payload)
		if err != nil {
			return err
		}
		s.throttle.wait(len(block))
		_, err = writer.Write(message(messagePiece, block))
		return err
	default:
		return nil
	}
}

// readMessage returns the type 0, choke, for a keepalive: a seeder ignores both.
func readMessage(reader io.Reader) (kind byte, payload []byte, err error) {
	var header [4]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return 0, nil, err
	}
	length := binary.BigEndian.Uint32(header[:])
	if length == 0 {
		return 0, nil, nil
	}
	if length > maxMessage {
		return 0, nil, fmt.Errorf("message of %d bytes", length)
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(reader, body); err != nil {
		return 0, nil, err
	}
	return body[0], body[1:], nil
}

// block answers a request payload with a piece payload: index, begin and the data.
func (t *torrent) block(request []byte) ([]byte, error) {
	if len(request) != 12 {
		return nil, fmt.Errorf("request of %d bytes", len(request))
	}
	index := int64(binary.BigEndian.Uint32(request))
	begin := int64(binary.BigEndian.Uint32(request[4:]))
	length := int64(binary.BigEndian.Uint32(request[8:]))
	offset := index*pieceLength + begin
	if length == 0 || length > maxBlock || begin+length > pieceLength || offset+length > t.size {
		return nil, fmt.Errorf("request for %d bytes at %d of piece %d", length, begin, index)
	}
	block := make([]byte, 8+length)
	copy(block, request[:8])
	return block, t.readAt(block[8:], offset)
}
