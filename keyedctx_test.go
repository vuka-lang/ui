package ui

import (
	"context"
	"testing"
)

func TestKeyedContextOutsideLive(t *testing.T) {
	ctx := context.WithValue(context.Background(), struct{}{}, 1)
	if got := KeyedContext(ctx, 7); got != ctx {
		t.Fatal("a context with no live host is returned as it is")
	}
}
