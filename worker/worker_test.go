package worker

import (
	"context"
	"errors"
	"testing"
)

func TestRunProcessesJobsAndReportsResults(t *testing.T) {
	jobs := make(chan Job, 2)
	jobs <- Job{Artist: "Artist A", Track: "Song A"}
	jobs <- Job{Artist: "Artist B", Track: "Song B"}
	close(jobs)

	var downloaded []Job
	var results []Result

	Run(
		context.Background(),
		jobs,
		func(_ context.Context, job Job) (DownloadStatus, error) {
			downloaded = append(downloaded, job)

			if job.Track == "Song B" {
				return "", errors.New("falha simulada")
			}
			return DownloadCompleted, nil
		},
		func(result Result) {
			results = append(results, result)
		},
	)

	if len(downloaded) != 2 {
		t.Fatalf("downloads = %d; esperado 2", len(downloaded))
	}

	if len(results) != 2 {
		t.Fatalf("resultados = %d; esperado 2", len(results))
	}

	if results[0].Err != nil {
		t.Errorf("primeira faixa falhou inesperadamente: %v", results[0].Err)
	}

	if results[1].Err == nil {
		t.Error("esperava erro simulado na segunda faixa")
	}
}

func TestRunStopsWhenQueueIsClosed(t *testing.T) {
	jobs := make(chan Job)
	close(jobs)

	called := false

	Run(
		context.Background(),
		jobs,
		func(context.Context, Job) (DownloadStatus, error) {
			called = true
			return DownloadCompleted, nil
		},
		nil,
	)

	if called {
		t.Error("downloader não deveria ser chamado com fila vazia e fechada")
	}
}

func TestRunStopsWhenContextIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	jobs := make(chan Job)

	Run(ctx, jobs, func(context.Context, Job) (DownloadStatus, error) {
		t.Error("downloader não deveria ser chamado")
		return DownloadCompleted, nil
	}, nil)
}

func TestSkippedExisting(t *testing.T) {
	jobs := make(chan Job, 1)
	jobs <- Job{}
	close(jobs)
	Run(context.Background(), jobs, func(context.Context, Job) (DownloadStatus, error) { return DownloadSkippedExisting, nil }, func(r Result) {
		if r.Status != DownloadSkippedExisting || r.Err != nil {
			t.Fatal(r)
		}
	})
}

func TestRunPreservesAlbumHintAndCancellationContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jobs := make(chan Job, 1)
	want := Job{Artist: "†††", Track: "A: 100%", Album: "Goodnight, God Bless, I Love U, Delete."}
	jobs <- want
	close(jobs)
	called := false
	Run(ctx, jobs, func(gotCtx context.Context, got Job) (DownloadStatus, error) {
		called = true
		if gotCtx != ctx {
			t.Fatal("downloader did not receive the caller's cancellation context")
		}
		if got != want {
			t.Fatalf("job changed in queue: got %#v, want %#v", got, want)
		}
		return DownloadCompleted, nil
	}, func(result Result) {
		if result.Job != want || result.Err != nil || result.Status != DownloadCompleted {
			t.Fatalf("result lost metadata or status: %#v", result)
		}
	})
	if !called {
		t.Fatal("downloader was not called")
	}
}
