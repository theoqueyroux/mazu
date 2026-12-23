package main

import (
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
)

const announceInterval = 60

type webServer struct {
	baseURL  string
	peer     net.Addr
	torrents map[infoHash]*torrent
	throttle *throttle
}

func newHandler(
	baseURL string, peer net.Addr, torrents map[infoHash]*torrent, throttle *throttle,
) http.Handler {
	s := &webServer{baseURL: baseURL, peer: peer, torrents: torrents, throttle: throttle}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api", s.torznab)
	mux.HandleFunc("GET /torrents/{hash}", s.download)
	mux.HandleFunc("GET /announce", s.announce)
	mux.HandleFunc("PUT /limit/{rate}", s.limit)
	handleSubtitles(mux)
	return mux
}

func (s *webServer) download(w http.ResponseWriter, r *http.Request) {
	hash, err := hex.DecodeString(r.PathValue("hash"))
	if err != nil || len(hash) != len(infoHash{}) || s.torrents[infoHash(hash)] == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", torrentType)
	w.Write(s.torrents[infoHash(hash)].metainfo)
}

// announce answers with the seeder alone, in the compact form of BEP 23.
func (s *webServer) announce(w http.ResponseWriter, r *http.Request) {
	hash := r.URL.Query().Get("info_hash")
	if len(hash) != len(infoHash{}) || s.torrents[infoHash([]byte(hash))] == nil {
		w.Write(bencode(nil, map[string]any{"failure reason": "unknown torrent"}))
		return
	}
	address := s.peer.(*net.TCPAddr)
	peer := binary.BigEndian.AppendUint16([]byte(address.IP.To4()), uint16(address.Port))
	w.Write(bencode(nil, map[string]any{
		"interval":   int64(announceInterval),
		"complete":   int64(1),
		"incomplete": int64(0),
		"peers":      string(peer),
	}))
}

func (s *webServer) limit(w http.ResponseWriter, r *http.Request) {
	rate, err := strconv.ParseInt(r.PathValue("rate"), 10, 64)
	if err != nil || rate < 0 {
		http.Error(w, "the limit is a number of bytes per second", http.StatusBadRequest)
		return
	}
	s.throttle.set(rate)
	w.WriteHeader(http.StatusNoContent)
}
