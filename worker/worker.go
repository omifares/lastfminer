package worker

import (
	"context"
	"fmt"
)

type Job struct {
	Artist     string `json:"artist"`
	Track      string `json:"track"`
	Album      string `json:"album,omitempty"`
	ImportID   string `json:"import_id,omitempty"`
	TrackIndex int    `json:"track_index,omitempty"`
}

type DownloadStatus string

const (
	DownloadCompleted       DownloadStatus = "completed"
	DownloadSkippedExisting DownloadStatus = "skipped_existing"
)

type Downloader func(context.Context, Job) (DownloadStatus, error)

type Result struct {
	Job    Job
	Status DownloadStatus
	Err    error
}

func Run(
	ctx context.Context,
	jobs <-chan Job,
	download Downloader,
	onResult func(Result),
) {
	for {
		select {
		case <-ctx.Done():
			return

		case job, ok := <-jobs:
			if !ok {
				return
			}

			result := Result{Job: job}

			if download == nil {
				result.Err = fmt.Errorf("downloader não configurado")
			} else {
				result.Status, result.Err = download(ctx, job)
			}

			if onResult != nil {
				onResult(result)
			}
		}
	}
}
