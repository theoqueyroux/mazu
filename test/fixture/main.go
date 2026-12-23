// Command fixture is a Torznab indexer, a BitTorrent tracker, a seeder and two subtitle sites
// for tests. Its releases carry the names of a real film and episode and the content of one
// generated video. PUT /limit/<bytes per second> changes the upload limit while it runs;
// 0 removes it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type config struct {
	httpAddress, peerAddress string
	video                    string
	limit                    int64
}

func main() {
	var c config
	flag.StringVar(&c.httpAddress, "http", "127.0.0.1:8000", "indexer and tracker address")
	flag.StringVar(&c.peerAddress, "peer", "127.0.0.1:6881", "seeder address")
	flag.StringVar(&c.video, "video", "", "Matroska file that every release contains")
	flag.Int64Var(&c.limit, "limit", 0, "upload limit in bytes per second, 0 for none")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, c)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fixture:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, c config) error {
	video, err := os.Open(c.video)
	if err != nil {
		return err
	}
	defer video.Close()
	info, err := video.Stat()
	if err != nil {
		return err
	}
	web, err := net.Listen("tcp4", c.httpAddress)
	if err != nil {
		return err
	}
	defer web.Close()
	peers, err := net.Listen("tcp4", c.peerAddress)
	if err != nil {
		return err
	}
	defer peers.Close()

	baseURL := "http://" + web.Addr().String()
	torrents, err := buildTorrents(releases(video, info.Size()), baseURL+"/announce")
	if err != nil {
		return err
	}
	throttle := &throttle{}
	throttle.set(c.limit)
	log.Printf("indexer %s/api, seeder %s", baseURL, peers.Addr())
	return serve(ctx, web, peers, newHandler(baseURL, peers.Addr(), torrents, throttle),
		&seeder{torrents: torrents, throttle: throttle})
}

func serve(
	ctx context.Context, web, peers net.Listener, handler http.Handler, seeder *seeder,
) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	failed := make(chan error, 2)
	go func() { failed <- server.Serve(web) }()
	go func() { failed <- seeder.serve(peers) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return errors.Join(errors.New("stopped serving"), err)
	}
}
