package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const videoSize = 3*pieceLength + 12345

func testVideo() []byte {
	video := make([]byte, videoSize)
	for i := range video {
		video[i] = byte(i * i >> 7)
	}
	return video
}

func testTorrents(t *testing.T, video []byte) map[infoHash]*torrent {
	t.Helper()
	list := releases(bytes.NewReader(video), int64(len(video)))
	torrents, err := buildTorrents(list, "http://tracker/announce")
	if err != nil {
		t.Fatal(err)
	}
	return torrents
}

func TestBencodeSortsKeys(t *testing.T) {
	value := map[string]any{"b": int64(-3), "a": []any{"spam", int64(0)}}
	if got, want := string(bencode(nil, value)), "d1:al4:spami0ee1:bi-3ee"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestSearch(t *testing.T) {
	seederAddress := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 6881}
	handler := newHandler("http://indexer", seederAddress, testTorrents(t, testVideo()), nil)
	for query, want := range map[string][]string{
		"t=search":            {filmTitle, episodeTitle},
		"t=search&offset=100": nil,
		"t=search&q=Night+of+the+Living+Dead+1968":         {filmTitle},
		"t=search&q=another+film":                          nil,
		"t=search&cat=5000":                                {episodeTitle},
		"t=search&cat=2030,3000":                           nil,
		"t=movie&imdbid=tt0063350":                         {filmTitle},
		"t=movie&imdbid=0063350&tmdbid=10331&cat=2000":     {filmTitle},
		"t=movie&tmdbid=1930":                              nil,
		"t=tvsearch&tvdbid=71471&season=1&ep=1&cat=5040":   {episodeTitle},
		"t=tvsearch&q=the+beverly+hillbillies&season=01":   {episodeTitle},
		"t=tvsearch&tvdbid=71471&season=1&ep=2&extended=1": nil,
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api?"+query, nil))
		var feed rss
		if err := xml.Unmarshal(response.Body.Bytes(), &feed); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if !sameTitles(feed.Items, want) {
			t.Errorf("%s: got %d items, want %v", query, len(feed.Items), want)
		}
	}
}

func sameTitles(items []item, want []string) bool {
	titles := make([]string, len(items))
	for i, item := range items {
		titles[i] = item.Title
	}
	return len(items) == len(want) && containsAll(titles, want)
}

func TestTorznabErrors(t *testing.T) {
	handler := newHandler("", nil, nil, nil)
	for query, code := range map[string]string{
		"t=music": "202", "t=movie&imdbid=x": "201", "t=search&cat=-1": "201",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api?"+query, nil))
		if !strings.Contains(response.Body.String(), `<error code="`+code+`"`) {
			t.Errorf("%s: got %s", query, response.Body)
		}
	}
}

func TestSeederUploadsEveryByte(t *testing.T) {
	video := testVideo()
	torrents := testTorrents(t, video)
	address := startSeeder(t, &seeder{torrents: torrents, throttle: &throttle{}})
	for _, torrent := range torrents {
		want := make([]byte, torrent.size)
		if err := torrent.readAt(want, 0); err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(want, video) {
			t.Fatalf("%s does not start with the video", torrent.title)
		}
		got, err := leech(t.Context(), address, torrent)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: the download differs", torrent.title)
		}
	}
}

func TestThrottleSpacesUploads(t *testing.T) {
	limit := &throttle{}
	limit.set(1000)
	start := time.Now()
	limit.reserve(500)
	if wait := limit.reserve(500).Sub(start); wait < time.Second || wait > 2*time.Second {
		t.Errorf("1000 bytes at 1000 B/s end after %s", wait)
	}
	limit.set(0)
	if !limit.reserve(500).IsZero() {
		t.Error("removing the limit still delays uploads")
	}
}

func startSeeder(t *testing.T, s *seeder) string {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go s.serve(listener)
	return listener.Addr().String()
}

// leech downloads a torrent block by block, as the smallest possible peer.
func leech(ctx context.Context, address string, t *torrent) ([]byte, error) {
	var dialer net.Dialer
	peer, err := dialer.DialContext(ctx, "tcp4", address)
	if err != nil {
		return nil, err
	}
	defer peer.Close()
	expected := greeting(t)
	if _, err := peer.Write(expected[:handshakeLength]); err != nil {
		return nil, err
	}
	received := make([]byte, len(expected))
	if _, err := io.ReadFull(peer, received); err != nil {
		return nil, err
	}
	if !bytes.Equal(received, expected) {
		return nil, fmt.Errorf("unexpected greeting %x", received)
	}
	if _, err := peer.Write(message(messageInterested, nil)); err != nil {
		return nil, err
	}
	if kind, _, err := readMessage(peer); err != nil || kind != messageUnchoke {
		return nil, fmt.Errorf("got message %d instead of unchoke: %w", kind, err)
	}
	var content []byte
	for offset := int64(0); offset < t.size; offset += maxBlock {
		block, err := fetch(peer, offset, min(maxBlock, t.size-offset))
		if err != nil {
			return nil, err
		}
		content = append(content, block...)
	}
	return content, nil
}

func fetch(peer io.ReadWriter, offset, length int64) ([]byte, error) {
	request := binary.BigEndian.AppendUint32(nil, uint32(offset/pieceLength))
	request = binary.BigEndian.AppendUint32(request, uint32(offset%pieceLength))
	request = binary.BigEndian.AppendUint32(request, uint32(length))
	if _, err := peer.Write(message(messageRequest, request)); err != nil {
		return nil, err
	}
	kind, payload, err := readMessage(peer)
	if err != nil {
		return nil, err
	}
	if kind != messagePiece || !bytes.HasPrefix(payload, request[:8]) {
		return nil, fmt.Errorf("unexpected answer of type %d at %d", kind, offset)
	}
	return payload[8:], nil
}
