package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBarkClientTimeoutExceedsServerUpstreamTimeout(t *testing.T) {
	// bark-server 给 APNs 转发最多等 20 秒，客户端要留有富余才能拿到它的真实报错
	if httpClient.Timeout < 25*time.Second {
		t.Fatalf("httpClient.Timeout = %s，应大于 bark-server 的 20 秒上游超时", httpClient.Timeout)
	}
}

func fakeBarkServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, post int32)) *httptest.Server {
	t.Helper()
	var posts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.LoadInt32(&posts)
		if r.Method == http.MethodPost {
			n = atomic.AddInt32(&posts, 1)
		}
		handler(w, r, n)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeBarkJSON(w http.ResponseWriter, status int, code int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": code, "message": message})
}

func TestBarkPushRetrySucceedsAfterTransientFailure(t *testing.T) {
	oldDelay := barkRetryDelay
	barkRetryDelay = 0
	t.Cleanup(func() { barkRetryDelay = oldDelay })

	srv := fakeBarkServer(t, func(w http.ResponseWriter, r *http.Request, post int32) {
		if r.Method == http.MethodPost && post == 2 {
			writeBarkJSON(w, http.StatusOK, 200, "success")
			return
		}
		writeBarkJSON(w, http.StatusInternalServerError, 500, "APNs 上游超时")
	})

	ok, msg := barkPushRetry(srv.URL, "key", "标题", "正文", "active", "", "", "", 0)
	if !ok {
		t.Fatalf("期望重试后成功，实际失败：%s", msg)
	}
}

func TestBarkPushRetryReturnsServerMessageAfterSecondFailure(t *testing.T) {
	oldDelay := barkRetryDelay
	barkRetryDelay = 0
	t.Cleanup(func() { barkRetryDelay = oldDelay })

	var posts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			atomic.AddInt32(&posts, 1)
		}
		writeBarkJSON(w, http.StatusInternalServerError, 500, "APNs 上游超时")
	}))
	t.Cleanup(srv.Close)

	ok, msg := barkPushRetry(srv.URL, "key", "标题", "正文", "active", "", "", "", 0)
	if ok {
		t.Fatal("上游持续失败时不应返回成功")
	}
	if !strings.Contains(msg, "APNs 上游超时") {
		t.Fatalf("应返回服务端真实报错，实际：%s", msg)
	}
	if n := atomic.LoadInt32(&posts); n != 2 {
		t.Fatalf("应只重试一次（共 2 次 POST），实际 %d 次", n)
	}
}
