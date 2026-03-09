package runtime_test

import (
	"context"
	"testing"
	"time"

	"github.com/nox/internal/nox/llm"
)

func TestLLMRequestTimeout_Defaults(t *testing.T) {
	timeout, hasTimeout := llmRequestTimeoutForTest(llm.ProviderMock, 0)
	if !hasTimeout {
		t.Fatal("mock provider should keep a default timeout")
	}
	if timeout != 30*time.Second {
		t.Fatalf("default timeout = %s, want %s", timeout, 30*time.Second)
	}

	timeout, hasTimeout = llmRequestTimeoutForTest(llm.ProviderHuman, 0)
	if hasTimeout {
		t.Fatal("human provider should not have a default timeout")
	}
	if timeout != 0 {
		t.Fatalf("human default timeout = %s, want 0", timeout)
	}

	timeout, hasTimeout = llmRequestTimeoutForTest(llm.ProviderHuman, 10_000)
	if !hasTimeout {
		t.Fatal("explicit timeout should be preserved for human provider")
	}
	if timeout != 10*time.Second {
		t.Fatalf("explicit timeout = %s, want %s", timeout, 10*time.Second)
	}
}

func TestLLMRequestContext_NoTimeoutDoesNotExpireEarly(t *testing.T) {
	ctx, cancel := llmRequestContextForTest(context.Background(), 0, false)
	defer cancel()

	select {
	case <-ctx.Done():
		t.Fatal("context should not be done without parent cancellation")
	case <-time.After(20 * time.Millisecond):
	}
}
