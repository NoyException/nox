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
	if timeout != 4*time.Minute {
		t.Fatalf("default timeout = %s, want %s", timeout, 4*time.Minute)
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

func TestLLMContextTimeout_Defaults(t *testing.T) {
	timeout, hasTimeout := llmContextTimeoutForTest(llm.ProviderMock, 0)
	if !hasTimeout {
		t.Fatal("mock provider should keep a default context timeout")
	}
	if timeout != 10*time.Minute {
		t.Fatalf("default context timeout = %s, want %s", timeout, 10*time.Minute)
	}

	timeout, hasTimeout = llmContextTimeoutForTest(llm.ProviderHuman, 0)
	if hasTimeout {
		t.Fatal("human provider should not have a default context timeout")
	}
	if timeout != 0 {
		t.Fatalf("human default context timeout = %s, want 0", timeout)
	}

	timeout, hasTimeout = llmContextTimeoutForTest(llm.ProviderHuman, 10_000)
	if !hasTimeout {
		t.Fatal("explicit context timeout should be preserved for human provider")
	}
	if timeout != 10*time.Second {
		t.Fatalf("explicit context timeout = %s, want %s", timeout, 10*time.Second)
	}
}

func TestLLMFirstDeltaTimeout_Defaults(t *testing.T) {
	timeout, hasTimeout := llmFirstDeltaTimeoutForTest(llm.ProviderMock, 0)
	if !hasTimeout {
		t.Fatal("mock provider should keep a default first-delta timeout")
	}
	if timeout != 45*time.Second {
		t.Fatalf("default first-delta timeout = %s, want %s", timeout, 45*time.Second)
	}

	timeout, hasTimeout = llmFirstDeltaTimeoutForTest(llm.ProviderHuman, 0)
	if hasTimeout {
		t.Fatal("human provider should not have a default first-delta timeout")
	}
	if timeout != 0 {
		t.Fatalf("human default first-delta timeout = %s, want 0", timeout)
	}
}

func TestLLMDeltaIdleTimeout_Defaults(t *testing.T) {
	timeout, hasTimeout := llmDeltaIdleTimeoutForTest(llm.ProviderMock, 0)
	if !hasTimeout {
		t.Fatal("mock provider should keep a default delta-idle timeout")
	}
	if timeout != 20*time.Second {
		t.Fatalf("default delta-idle timeout = %s, want %s", timeout, 20*time.Second)
	}

	timeout, hasTimeout = llmDeltaIdleTimeoutForTest(llm.ProviderHuman, 0)
	if hasTimeout {
		t.Fatal("human provider should not have a default delta-idle timeout")
	}
	if timeout != 0 {
		t.Fatalf("human default delta-idle timeout = %s, want 0", timeout)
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
