// SPDX-License-Identifier: MIT
// Copyright (c) 2026 eshu-hq

package collector

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
)

func TestNewAzureSDKResourceGraphClientWrapsExplicitClient(t *testing.T) {
	t.Parallel()

	client := NewAzureSDKResourceGraphClient(nil)
	if client.client != nil {
		t.Error("wrapped client is set, want the explicit nil injection")
	}
}

func TestLiveSDKResourceRowsGuards(t *testing.T) {
	t.Parallel()

	rows, err := liveSDKResourceRows(nil)
	if err != nil || rows != nil {
		t.Errorf("liveSDKResourceRows(nil) = (%v, %v), want (nil, nil)", rows, err)
	}
	if _, err := liveSDKResourceRows("not-an-array"); err == nil {
		t.Error("non-array data decoded, want the objectArray gate")
	}
	if _, err := liveSDKResourceRows([]any{"not-an-object"}); err == nil {
		t.Error("non-object row decoded, want the row gate")
	}
	rows, err = liveSDKResourceRows([]any{map[string]any{"id": "x"}})
	if err != nil || len(rows) != 1 {
		t.Errorf("liveSDKResourceRows(valid) = (%v, %v), want one row", rows, err)
	}
}

func TestLiveSDKOptionalShapes(t *testing.T) {
	t.Parallel()

	if got := liveSDKOptionalString("  "); got != nil {
		t.Errorf("liveSDKOptionalString(blank) = %v, want nil", got)
	}
	if got := liveSDKOptionalString("skip-2"); got == nil || *got != "skip-2" {
		t.Errorf("liveSDKOptionalString(skip-2) = %v", got)
	}
	if got := liveSDKStringPointers([]string{"sub-1", "  ", ""}); len(got) != 1 {
		t.Errorf("liveSDKStringPointers = %v, want blanks dropped", got)
	}
	if got := liveInt64(nil); got != 0 {
		t.Errorf("liveInt64(nil) = %d", got)
	}
	if got := liveString(nil); got != "" {
		t.Errorf("liveString(nil) = %q", got)
	}
	if liveResultTruncated(nil) {
		t.Error("liveResultTruncated(nil) = true")
	}
}

func TestRetryAfterFromResponseHTTPDate(t *testing.T) {
	t.Parallel()

	future := &http.Response{Header: make(http.Header)}
	future.Header.Set("Retry-After", time.Now().Add(time.Minute).UTC().Format(http.TimeFormat))
	if got := retryAfterFromResponse(future); got <= 0 {
		t.Errorf("future HTTP-date Retry-After = %v, want a positive delay", got)
	}
	garbage := &http.Response{Header: make(http.Header)}
	garbage.Header.Set("Retry-After", "not-a-delay")
	if got := retryAfterFromResponse(garbage); got != 0 {
		t.Errorf("garbage Retry-After = %v, want 0", got)
	}
}

func TestAzureSDKErrorCodeNormalization(t *testing.T) {
	t.Parallel()

	if got := azureSDKErrorCode("Expired Authentication_Token "); got != "expiredauthenticationtoken" {
		t.Errorf("azureSDKErrorCode = %q, want separators stripped", got)
	}
	if !isAzureSDKSkipTokenError("Invalid_Skip-Token") {
		t.Error("skip-token error with separators missed")
	}
	if !isAzureSDKSkipTokenError("skip token expired") {
		t.Error("expired skip-token error missed")
	}
	if isAzureSDKSkipTokenError("InvalidQuery") {
		t.Error("non-skip-token error classified as skip-token")
	}
}

func TestClassifyAzureSDKServerErrorStaysUnclassified(t *testing.T) {
	t.Parallel()

	err := &azcore.ResponseError{StatusCode: http.StatusInternalServerError, ErrorCode: "InternalError"}
	if _, ok := classifyLiveProviderError(err); ok {
		t.Error("500 error classified, want no live error kind")
	}
	if _, ok := classifyAzureSDKError(context.DeadlineExceeded); ok {
		t.Error("non-ResponseError classified by the SDK classifier")
	}
}
