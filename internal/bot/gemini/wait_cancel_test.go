package gemini

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/monoes/mono-agent/internal/browser"
)

type stubPage struct {
	browser.PageInterface
}

func (stubPage) Eval(js string, args ...interface{}) (*browser.EvalResult, error) {
	return nil, errors.New("not ready")
}

func (stubPage) Element(selector string, timeout time.Duration) (browser.ElementHandle, error) {
	return nil, errors.New("not found")
}

func TestGeminiWaitMethodsHonorContextCancellation(t *testing.T) {
	bot := &GeminiBot{}
	page := stubPage{}

	t.Run("wait_for_response cancels promptly", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := bot.methodWaitForResponse(ctx, page, 600)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
		if time.Since(start) > time.Second {
			t.Fatalf("took too long to cancel: %v", time.Since(start))
		}
	})

	t.Run("wait_for_image_response cancels promptly", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()
		_, err := bot.methodWaitForImageResponse(ctx, page, 600)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded, got %v", err)
		}
		if time.Since(start) > time.Second {
			t.Fatalf("took too long to cancel: %v", time.Since(start))
		}
	})

	t.Run("find_prompt_input cancels promptly", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := bot.methodFindPromptInput(ctx, page)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected Canceled, got %v", err)
		}
	})
}
