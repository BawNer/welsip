package welsiprt

import (
	"context"
	"net/http"
	"testing"
)

func TestRequestStateSingleContext(t *testing.T) {
	rs := NewRequestState()
	ctx := WithRequestState(context.Background(), rs)

	// ResponseMeta resolves via RequestState without standalone WithResponseMeta call
	SetStatus(ctx, http.StatusAccepted)
	SetHeader(ctx, "X-Test", "1")
	m, ok := ResponseMetaFromCtx(ctx)
	if !ok || m != rs.Meta || m.Status != http.StatusAccepted {
		t.Fatalf("expected ResponseMeta from RequestState, got ok=%v meta=%+v", ok, m)
	}

	// Claims are initially unset, then stored on RequestState without a second WithContext allocation
	if _, ok := ClaimsFromCtx(ctx); ok {
		t.Fatal("expected no claims initially")
	}
	rs.SetClaims(&Claims{Subject: "u-9", Roles: []string{"admin"}})
	if got := ClaimField(ctx, "sub"); got != "u-9" {
		t.Fatalf("expected ClaimField(sub)='u-9', got %q", got)
	}

	// Explicit WithClaims / WithResponseMeta take precedence when layered on top
	overrideCtx := WithClaims(ctx, &Claims{Subject: "u-override"})
	if got := ClaimField(overrideCtx, "sub"); got != "u-override" {
		t.Fatalf("expected explicit WithClaims override, got %q", got)
	}
}
