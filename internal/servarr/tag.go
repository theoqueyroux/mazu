package servarr

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

type tag struct {
	ID    int    `json:"id,omitempty"`
	Label string `json:"label"`
}

// tag returns the ID of the tag, which it creates the first time.
func (a *app) tag(ctx context.Context, label string) (int, error) {
	var tags []tag
	if err := a.api.Get(ctx, "/tag", &tags); err != nil {
		return 0, err
	}
	for _, candidate := range tags {
		if candidate.Label == label {
			return candidate.ID, nil
		}
	}
	var created tag
	err := a.api.Do(ctx, http.MethodPost, "/tag", tag{Label: label}, &created)
	return created.ID, err
}

// SetTag gives a title the tag in place of any other that starts with prefix.
func (l *library) SetTag(ctx context.Context, titleID int, prefix, label string) error {
	id, err := l.tag(ctx, label)
	if err != nil {
		return err
	}
	var known []tag
	if err := l.api.Get(ctx, "/tag", &known); err != nil {
		return err
	}
	path := l.titles + "/" + strconv.Itoa(titleID)
	var title struct{ Tags []int }
	if err := l.api.Get(ctx, path, &title); err != nil {
		return err
	}
	kept := slices.DeleteFunc(title.Tags, func(current int) bool {
		return slices.ContainsFunc(known, func(t tag) bool {
			return t.ID == current && strings.HasPrefix(t.Label, prefix)
		})
	})
	return l.merge(ctx, path, map[string]any{"tags": append(kept, id)})
}
