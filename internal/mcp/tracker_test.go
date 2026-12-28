package mcp

import (
	"encoding/binary"
	"net"
	"strings"
	"testing"
)

// One tracker that is gone and one that exaggerates do not change what the list shows.
func TestCountSeeders(t *testing.T) {
	hash := strings.Repeat("ab", 20)
	magnet := "magnet:?xt=urn:btih:" + hash + "&tr=udp%3A%2F%2F127.0.0.1%3A1%2Fannounce"
	for _, count := range []uint32{7, 40, 449} {
		tracker, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer tracker.Close()
		magnet += "&tr=udp%3A%2F%2F" + tracker.LocalAddr().String() + "%2Fannounce"
		go func() {
			request := make([]byte, 100)
			for {
				n, from, err := tracker.ReadFrom(request)
				if err != nil {
					return
				}
				answer := append([]byte{}, request[8:16]...) // The action and the transaction.
				if n == 16 {
					answer = append(answer, "session."...)
				} else if string(request[:8]) == "session." && n == 36 {
					answer = binary.BigEndian.AppendUint32(answer, count)
					answer = append(answer, make([]byte, 8)...)
				}
				tracker.WriteTo(answer, from)
			}
		}()
	}
	if got, known := countSeeders(t.Context(), magnet, net.Dialer{}); got != 40 || !known {
		t.Errorf("got %d, known: %t", got, known)
	}
	if _, known := countSeeders(t.Context(), magnet, net.Dialer{Control: publicOnly}); known {
		t.Error("a link of a stranger reached this machine")
	}
}
