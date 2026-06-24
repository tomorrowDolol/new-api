package apimart_official

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

// TestMain initializes the global HTTP client once for the package so that
// ExecuteSync's submit path (channel.DoTaskApiRequest → service.GetHttpClient)
// does not nil-deref in tests. Production initializes this at startup.
func TestMain(m *testing.M) {
	service.InitHttpClient()
	os.Exit(m.Run())
}

// makeFullInfo builds a RelayInfo with embedded ChannelMeta (the promoted fields
// the adaptor reads: ChannelBaseUrl, ApiKey).
func makeFullInfo(baseURL string) *relaycommon.RelayInfo {
	n := uint(1)
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl: baseURL,
			ApiKey:         "test-key",
		},
		Request: &dto.ImageRequest{Prompt: "a cat", N: &n},
	}
}

func newFullContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	return c
}

// officialFlowServer scripts a submit + a sequence of poll responses.
func officialFlowServer(pollResponses [][]byte) *httptest.Server {
	pollIdx := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/images/generations" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":200,"data":[{"status":"submitted","task_id":"task_mock"}]}`)
			return
		}
		if pollIdx >= len(pollResponses) {
			pollIdx = len(pollResponses) - 1
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(pollResponses[pollIdx])
		pollIdx++
	}))
}

// Full ExecuteSync E2E: happy path.
func TestExecuteSync_FullHappyPath(t *testing.T) {
	setTestTimings(0, 1*time.Millisecond, 5*time.Second)
	defer setTestTimings(15*time.Second, 4*time.Second, 600*time.Second)

	completed := []byte(`{"code":200,"data":{"id":"task_mock","status":"completed","result":{"images":[{"url":["https://x/a.png"]}]}}}`)
	srv := officialFlowServer([][]byte{completed})
	defer srv.Close()

	c := newFullContext()
	info := makeFullInfo(srv.URL)
	a := &TaskAdaptor{baseURL: srv.URL, apiKey: "test-key"}
	a.Init(info)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})

	resp, err := ExecuteSync(c, info, a)
	if err != nil {
		t.Fatalf("ExecuteSync err: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].Url != "https://x/a.png" {
		t.Errorf("resp = %+v", resp.Data)
	}
}

// Full ExecuteSync E2E: P0 n=4 flatten — the regression we protect.
func TestExecuteSync_FullP0_N4Flatten(t *testing.T) {
	setTestTimings(0, 1*time.Millisecond, 5*time.Second)
	defer setTestTimings(15*time.Second, 4*time.Second, 600*time.Second)

	completed := []byte(`{"code":200,"data":{"id":"task_mock","status":"completed","result":{"images":[{"url":["u1","u2","u3","u4"]}]}}}`)
	srv := officialFlowServer([][]byte{completed})
	defer srv.Close()

	c := newFullContext()
	info := makeFullInfo(srv.URL)
	a := &TaskAdaptor{baseURL: srv.URL, apiKey: "test-key"}
	a.Init(info)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})

	resp, err := ExecuteSync(c, info, a)
	if err != nil {
		t.Fatalf("ExecuteSync err: %v", err)
	}
	if len(resp.Data) != 4 {
		t.Fatalf("P0 REGRESSION: expected 4 images (n=4), got %d — images 2-4 LOST", len(resp.Data))
	}
	want := []string{"u1", "u2", "u3", "u4"}
	for i, w := range want {
		if resp.Data[i].Url != w {
			t.Errorf("Data[%d] = %q, want %q", i, resp.Data[i].Url, w)
		}
	}
}

// Full ExecuteSync E2E: polls submitted→processing→completed.
func TestExecuteSync_FullPollsUntilCompleted(t *testing.T) {
	setTestTimings(0, 1*time.Millisecond, 5*time.Second)
	defer setTestTimings(15*time.Second, 4*time.Second, 600*time.Second)

	polls := [][]byte{
		[]byte(`{"code":200,"data":{"id":"task_mock","status":"submitted"}}`),
		[]byte(`{"code":200,"data":{"id":"task_mock","status":"processing"}}`),
		[]byte(`{"code":200,"data":{"id":"task_mock","status":"completed","result":{"images":[{"url":["https://x/done.png"]}]}}}`),
	}
	srv := officialFlowServer(polls)
	defer srv.Close()

	c := newFullContext()
	info := makeFullInfo(srv.URL)
	a := &TaskAdaptor{baseURL: srv.URL, apiKey: "test-key"}
	a.Init(info)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})

	resp, err := ExecuteSync(c, info, a)
	if err != nil {
		t.Fatalf("ExecuteSync err: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].Url != "https://x/done.png" {
		t.Errorf("resp = %+v", resp.Data)
	}
}

// Full ExecuteSync E2E: failed task → error + 502 written.
func TestExecuteSync_FullFailed(t *testing.T) {
	setTestTimings(0, 1*time.Millisecond, 5*time.Second)
	defer setTestTimings(15*time.Second, 4*time.Second, 600*time.Second)

	failed := []byte(`{"code":200,"data":{"id":"task_mock","status":"failed","error":{"message":"content filter","code":400}}}`)
	srv := officialFlowServer([][]byte{failed})
	defer srv.Close()

	c := newFullContext()
	info := makeFullInfo(srv.URL)
	a := &TaskAdaptor{baseURL: srv.URL, apiKey: "test-key"}
	a.Init(info)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})

	_, err := ExecuteSync(c, info, a)
	if err == nil {
		t.Fatal("expected error for failed task")
	}
	if !IsResponseWritten(err) {
		t.Errorf("expected responseWritten sentinel, got %v", err)
	}
}

// Full ExecuteSync E2E: timeout → 504 written.
func TestExecuteSync_FullTimeout(t *testing.T) {
	setTestTimings(0, 2*time.Millisecond, 30*time.Millisecond)
	defer setTestTimings(15*time.Second, 4*time.Second, 600*time.Second)

	processing := []byte(`{"code":200,"data":{"id":"task_mock","status":"processing"}}`)
	srv := officialFlowServer([][]byte{processing})
	defer srv.Close()

	c := newFullContext()
	info := makeFullInfo(srv.URL)
	a := &TaskAdaptor{baseURL: srv.URL, apiKey: "test-key"}
	a.Init(info)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})

	_, err := ExecuteSync(c, info, a)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !IsTimeoutError(err) {
		t.Errorf("expected timeout sentinel, got %v", err)
	}
}

// #15: cancelled is now a TERMINAL failure — ExecuteSync must return a failure
// error immediately (NOT burn the 600s timeout polling). This is the #15 fix.
func TestExecuteSync_FullCancelledTerminatesImmediately(t *testing.T) {
	// Generous timeout — if cancelled weren't terminal, this test would hang/timeout.
	setTestTimings(0, 50*time.Millisecond, 30*time.Second)
	defer setTestTimings(15*time.Second, 4*time.Second, 600*time.Second)

	cancelled := []byte(`{"code":200,"data":{"id":"task_mock","status":"cancelled"}}`)
	srv := officialFlowServer([][]byte{cancelled})
	defer srv.Close()

	start := time.Now()
	c := newFullContext()
	info := makeFullInfo(srv.URL)
	a := &TaskAdaptor{baseURL: srv.URL, apiKey: "test-key"}
	a.Init(info)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})

	_, err := ExecuteSync(c, info, a)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected failure error for cancelled task")
	}
	if IsTimeoutError(err) {
		t.Errorf("cancelled must NOT time out — it should terminate immediately (elapsed=%v)", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Errorf("cancelled should terminate fast, took %v", elapsed)
	}
	if !IsResponseWritten(err) {
		t.Errorf("expected responseWritten sentinel, got %v", err)
	}
}
