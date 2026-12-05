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
		func(_ context.Context, job Job) error {
			downloaded = append(downloaded, job)

			if job.Track == "Song B" {
				return errors.New("falha simulada")
			}
			return nil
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
		func(context.Context, Job) error {
			called = true
			return nil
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

	Run(ctx, jobs, func(context.Context, Job) error {
		t.Error("downloader não deveria ser chamado")
		return nil
	}, nil)
}
