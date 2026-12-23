package servarr

import (
	"context"
	"net/http"
	"slices"
)

const (
	solverTag = "flaresolverr"
	// needsSolver is a field, only there to inform, of the indexers that Cloudflare protects.
	needsSolver = "info_flaresolverr"
	// solverTimeout is in seconds, and includes the start of FlareSolverr. Sonarr and Radarr wait
	// 100 for an answer.
	solverTimeout = 90
)

// ConfigureSolver connects FlareSolverr, which Prowlarr then only calls for the indexers that
// have its tag, and only when Cloudflare stops a request. An existing entry stays as it is.
func (p *Prowlarr) ConfigureSolver(ctx context.Context, address string) error {
	solver := provider{
		path:           "/indexerProxy",
		implementation: "FlareSolverr",
		addressField:   "host",
		fields:         map[string]any{"host": address, "requestTimeout": solverTimeout},
	}
	exists, err := p.has(ctx, solver)
	if err != nil || exists {
		return err
	}
	tag, err := p.tag(ctx, solverTag)
	if err != nil {
		return err
	}
	solver.defaults = map[string]any{"name": "FlareSolverr", "tags": []int{tag}}
	return p.ensure(ctx, solver)
}

// TagIndexers gives the tag to the indexers that need FlareSolverr and have it not yet.
func (p *Prowlarr) TagIndexers(ctx context.Context) error {
	var indexers []struct {
		ID     int
		Tags   []int
		Fields []struct{ Name string }
	}
	if err := p.api.Get(ctx, "/indexer", &indexers); err != nil {
		return err
	}
	tag := 0
	var untagged []int
	for _, indexer := range indexers {
		if !slices.Contains(indexer.Fields, struct{ Name string }{needsSolver}) {
			continue
		}
		if tag == 0 {
			var err error
			if tag, err = p.tag(ctx, solverTag); err != nil {
				return err
			}
		}
		if !slices.Contains(indexer.Tags, tag) {
			untagged = append(untagged, indexer.ID)
		}
	}
	if len(untagged) == 0 {
		return nil
	}
	return p.api.Do(ctx, http.MethodPut, "/indexer/bulk",
		map[string]any{"ids": untagged, "tags": []int{tag}, "applyTags": "add"}, nil)
}
