package worker

import (
	"context"
	"fmt"
)

type Job struct {
	Artist string
	Track  string
}

type Downloader func(context.Context, Job) error

type Result struct {
	Job Job
	Err error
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
				result.Err = download(ctx, job)
			}

			if onResult != nil {
				onResult(result)
			}
		}
	}
}
