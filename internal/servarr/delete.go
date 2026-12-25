package servarr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// ErrFolder means that the folder of a title is not its own, so that deleting it could delete more.
var ErrFolder = errors.New("the title shares its folder or keeps it outside the library")

// Folder returns the folder of a title, inside the container. The app deletes it with everything in
// it, so it has to be one that belongs to this title alone.
func (l *library) Folder(ctx context.Context, titleID int) (string, error) {
	var titles []struct {
		ID   int
		Path string
	}
	if err := l.api.Get(ctx, l.titles, &titles); err != nil {
		return "", err
	}
	var folder string
	for _, title := range titles {
		if title.ID == titleID {
			folder = path.Clean(title.Path)
		}
	}
	if folder == "" {
		return "", ErrNoTitle
	}
	if path.Dir(folder) != l.root {
		return "", ErrFolder
	}
	for _, title := range titles {
		other := path.Clean(title.Path) + "/"
		if title.ID != titleID &&
			(strings.HasPrefix(other, folder+"/") || strings.HasPrefix(folder+"/", other)) {
			return "", ErrFolder
		}
	}
	return folder, nil
}

// Downloads returns the IDs of the titles that each download was for, by DownloadID, as far as the
// history goes. The app forgets it with the title.
func (l *library) Downloads(ctx context.Context) (map[string][]int, error) {
	events, err := all[struct {
		DownloadID        string
		MovieID, SeriesID int // One of them is zero.
	}](ctx, &l.app, "/history", url.Values{"sortKey": {"date"}, "sortDirection": {"descending"}})
	if err != nil {
		return nil, err
	}
	downloads := map[string][]int{}
	for _, event := range events {
		if event.DownloadID != "" {
			id := strings.ToUpper(event.DownloadID)
			downloads[id] = append(downloads[id], event.MovieID+event.SeriesID)
		}
	}
	return downloads, nil
}

// Ignore makes the app look for nothing of the title anymore.
func (l *library) Ignore(ctx context.Context, titleID int) error {
	return l.merge(ctx, l.titles+"/"+strconv.Itoa(titleID), map[string]any{"monitored": false})
}

// DeleteVideos deletes the videos of a title one by one and keeps the title. Unlike Delete, it only
// returns once they are gone, and tells what went wrong.
func (l *library) DeleteVideos(ctx context.Context, titleID int) error {
	var videos []struct{ ID int }
	if err := l.api.Get(ctx, fmt.Sprintf("%s?%s=%d", l.files, l.titleID, titleID),
		&videos); err != nil {
		return err
	}
	for _, video := range videos {
		path := l.files + "/" + strconv.Itoa(video.ID)
		if err := l.api.Do(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

// Delete takes a title out of the library and deletes its folder, which the app does after it
// answered. Folder tells whether that is safe.
func (l *library) Delete(ctx context.Context, titleID int) error {
	path := fmt.Sprintf("%s/%d?deleteFiles=true", l.titles, titleID)
	return l.api.Do(ctx, http.MethodDelete, path, nil, nil)
}
