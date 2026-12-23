package main

import (
	"crypto/sha1"
	"fmt"
	"io"
)

const pieceLength = 1 << 20

type infoHash [sha1.Size]byte

type torrent struct {
	release
	hash     infoHash
	metainfo []byte
	size     int64
}

func buildTorrents(releases []release, announce string) (map[infoHash]*torrent, error) {
	torrents := make(map[infoHash]*torrent, len(releases))
	for _, r := range releases {
		t, err := newTorrent(r, announce)
		if err != nil {
			return nil, fmt.Errorf("hash %s: %w", r.title, err)
		}
		torrents[t.hash] = t
	}
	return torrents, nil
}

func newTorrent(r release, announce string) (*torrent, error) {
	t := &torrent{release: r}
	for _, f := range r.files {
		t.size += f.size
	}
	pieces, err := t.hashPieces()
	if err != nil {
		return nil, err
	}
	info := map[string]any{
		"name":         r.title,
		"piece length": int64(pieceLength),
		"pieces":       string(pieces),
		"private":      int64(1), // BEP 27: no DHT and no peer exchange.
	}
	if len(r.files) == 1 {
		info["name"] = r.files[0].name
		info["length"] = r.files[0].size
	} else {
		info["files"] = fileList(r.files)
	}
	t.hash = sha1.Sum(bencode(nil, info))
	t.metainfo = bencode(nil, map[string]any{"announce": announce, "info": info})
	return t, nil
}

func fileList(files []file) []any {
	list := make([]any, len(files))
	for i, f := range files {
		list[i] = map[string]any{"length": f.size, "path": []any{f.name}}
	}
	return list
}

func (t *torrent) hashPieces() ([]byte, error) {
	var pieces []byte
	buffer := make([]byte, pieceLength)
	for offset := int64(0); offset < t.size; offset += pieceLength {
		piece := buffer[:min(pieceLength, t.size-offset)]
		if err := t.readAt(piece, offset); err != nil {
			return nil, err
		}
		sum := sha1.Sum(piece)
		pieces = append(pieces, sum[:]...)
	}
	return pieces, nil
}

func (t *torrent) pieceCount() int {
	return int((t.size + pieceLength - 1) / pieceLength)
}

// readAt fills block from the files laid end to end, as BEP 3 numbers their bytes.
func (t *torrent) readAt(block []byte, offset int64) error {
	for _, f := range t.files {
		if offset >= f.size {
			offset -= f.size
			continue
		}
		count := min(int64(len(block)), f.size-offset)
		if n, err := f.content.ReadAt(block[:count], offset); int64(n) < count {
			return fmt.Errorf("read %s: %w", f.name, err)
		}
		block, offset = block[count:], 0
		if len(block) == 0 {
			return nil
		}
	}
	return io.ErrUnexpectedEOF
}
