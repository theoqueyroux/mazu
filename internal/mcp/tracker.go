package mcp

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

const (
	// scrapeTimeout is for all trackers of a torrent, of which many are gone. The others answer in
	// less than a second.
	scrapeTimeout = 2 * time.Second
	maxTrackers   = 30
)

// countSeeders asks the trackers in a magnet link how many seeders the torrent has now, without
// joining it. They know different ones, so the highest count is the closest. It is not known if
// none answers.
func countSeeders(ctx context.Context, magnet string, dialer net.Dialer) (seeders int, known bool) {
	link, err := url.Parse(magnet)
	if err != nil {
		return 0, false
	}
	hash, err := hex.DecodeString(strings.TrimPrefix(link.Query().Get("xt"), "urn:btih:"))
	if err != nil || len(hash) != 20 {
		return 0, false
	}
	trackers := link.Query()["tr"]
	trackers = trackers[:min(len(trackers), maxTrackers)]
	ctx, cancel := context.WithTimeout(ctx, scrapeTimeout)
	defer cancel()
	counts := make(chan int, len(trackers))
	for _, tracker := range trackers {
		go func() {
			count, err := scrape(ctx, tracker, hash, dialer)
			if err != nil {
				count = -1
			}
			counts <- count
		}()
	}
	most := -1
	for range trackers {
		most = max(most, <-counts)
	}
	return max(most, 0), most >= 0
}

// publicOnly refuses the addresses of this machine and its network: a stranger wrote the link.
func publicOnly(_, address string, _ syscall.RawConn) error {
	to, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	if ip := to.Addr().Unmap(); !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return errors.New("not a public address")
	}
	return nil
}

// scrape speaks BEP 15, which has no other request that tells the seeders without joining.
func scrape(ctx context.Context, tracker string, hash []byte, dialer net.Dialer) (int, error) {
	const protocol, connect, ask = 0x41727101980, 0, 2
	address, err := url.Parse(tracker)
	if err != nil {
		return 0, err
	}
	if address.Scheme != "udp" {
		return 0, errors.New("not a UDP tracker")
	}
	connection, err := dialer.DialContext(ctx, "udp", address.Host)
	if err != nil {
		return 0, err
	}
	defer connection.Close()
	if deadline, ok := ctx.Deadline(); ok {
		connection.SetDeadline(deadline)
	}
	exchange := func(id uint64, action uint32, body []byte) ([]byte, error) {
		request := binary.BigEndian.AppendUint64(nil, id)
		request = binary.BigEndian.AppendUint32(request, action)
		request = append(request, make([]byte, 4)...)
		rand.Read(request[12:16])
		if _, err := connection.Write(append(request, body...)); err != nil {
			return nil, err
		}
		answer := make([]byte, 64)
		n, err := connection.Read(answer)
		if err != nil {
			return nil, err
		}
		if n < 16 || binary.BigEndian.Uint32(answer) != action ||
			string(answer[4:8]) != string(request[12:16]) {
			return nil, errors.New("not an answer to the request")
		}
		return answer[8:n], nil
	}
	answer, err := exchange(protocol, connect, nil)
	if err != nil {
		return 0, err
	}
	answer, err = exchange(binary.BigEndian.Uint64(answer), ask, hash)
	if err != nil {
		return 0, err
	}
	// Nobody has so many: it is a lie or a mistake.
	seeders := binary.BigEndian.Uint32(answer)
	if seeders > 1e6 {
		return 0, errors.New("not a count")
	}
	return int(seeders), nil
}
