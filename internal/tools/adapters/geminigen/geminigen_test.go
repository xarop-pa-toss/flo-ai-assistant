package geminigen

import (
	"context"
	"sync"
	"testing"
	"time"

	"google.golang.org/genai"
)

// barrierGenerator reports that a call started, then waits until both calls
// are in flight. A generator that serialises calls deadlocks (caught by the
// timeout) instead of returning.
type barrierGenerator struct {
	started chan struct{}
	release chan struct{}
}

func (g *barrierGenerator) GenerateContent(ctx context.Context, _ string, _ []*genai.Content, _ *genai.GenerateContentConfig) (*genai.GenerateContentResponse, error) {
	g.started <- struct{}{}
	select {
	case <-g.release:
		return &genai.GenerateContentResponse{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestGenerateContentRunsConcurrently(t *testing.T) {
	gen := &barrierGenerator{started: make(chan struct{}, 2), release: make(chan struct{})}
	client := &Client{
		apiKey: "test",
		newSDK: func(context.Context, string) (Generator, error) { return gen, nil },
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := client.GenerateContent(ctx, "model", nil, nil)
			errs <- err
		}()
	}

	for i := 0; i < 2; i++ {
		select {
		case <-gen.started:
		case <-ctx.Done():
			t.Fatal("second GenerateContent did not start while the first was blocked; mutex is held across the network call")
		}
	}
	close(gen.release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("GenerateContent: %v", err)
		}
	}
}
