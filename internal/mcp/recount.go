package mcp

import (
	"context"
	"net"
)

// recount is how many seeders a torrent has now. All copies of an offer share it, but only one
// goroutine at a time uses it: recountShown while a list is open, and otherwise the caller.
type recount struct {
	asked, known bool
	seeders      int
}

// seeders is what the trackers say or, until they do, what the indexer said.
func (o offer) seeders() int {
	if o.recount != nil && o.recount.known {
		return o.recount.seeders
	}
	return o.Seeders
}

// recountShown asks the trackers about the torrents on the screen until ctx ends, the first of
// visible before the others, and calls changed after each answer. What it cannot learn stays as it
// is.
//
// Where the indexer tells the hash, all torrents are asked about at once. Others have it on their
// page, which Prowlarr opens with the pause between requests that the site wants: 3 seconds for
// some. So each site gets one request at a time, and none after a failure, for which Prowlarr could
// stop searching it. Private indexers are left out: they may count a request as a download, and
// public trackers do not know their torrents.
func (s *server) recountShown(
	ctx context.Context, visible <-chan []int, offers func(line int) []offer, changed func(),
) {
	type news struct {
		of     *recount // Nil if only the site is free again.
		count  recount
		site   int
		failed bool
	}
	arrived := make(chan news)
	tell := func(n news) {
		select {
		case arrived <- n:
		case <-ctx.Done():
		}
	}
	opened := make(chan map[int]bool, 1)
	go func() { opened <- s.publicSites(ctx) }()

	var lines []int
	var public map[int]bool
	busy := map[int]bool{} // The sites with a request, or that failed.
	pending := map[*recount]bool{}
	defer func() {
		for unanswered := range pending {
			unanswered.asked = false
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case public = <-opened:
		case lines = <-visible:
		case n := <-arrived:
			if n.of == nil {
				busy[n.site] = n.failed
				break
			}
			delete(pending, n.of)
			if n.count.known {
				*n.of = n.count
				changed()
			}
		}
		for _, line := range lines {
			for _, o := range offers(line) {
				site := o.Site()
				opens := o.InfoHash == "" // The page of the torrent.
				if !public[site] || opens && busy[site] || o.recount == nil || o.recount.asked {
					continue
				}
				o.recount.asked, pending[o.recount] = true, true
				if opens {
					busy[site] = true
				}
				go func() {
					magnet := publicMagnet(o.InfoHash)
					if opens {
						var err error
						magnet, err = s.Prowlarr.Magnet(ctx, o.Release)
						tell(news{site: site, failed: err != nil})
					}
					count := recount{asked: true}
					count.seeders, count.known = countSeeders(ctx, magnet,
						net.Dialer{Control: publicOnly})
					if !opens && count.seeders == 0 {
						count.known = false // It can have other trackers than these.
					}
					tell(news{of: o.recount, count: count})
				}()
			}
		}
	}
}

// publicSites has the indexers without an account or a limit of downloads, by their ID in Prowlarr,
// or none if it does not answer.
func (s *server) publicSites(ctx context.Context) map[int]bool {
	done, err := s.wake(ctx, "prowlarr")
	if err != nil {
		return nil
	}
	defer done()
	indexers, err := s.Prowlarr.AddedIndexers(ctx)
	if err != nil {
		return nil
	}
	sites := map[int]bool{}
	for _, indexer := range indexers {
		sites[indexer.ID] = indexer.Public() && !indexer.LimitsGrabs()
	}
	return sites
}
