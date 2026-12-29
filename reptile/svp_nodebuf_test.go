package reptile

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestNormalizeNodebufCookie(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "should trim whitespace", in: "  Fe26.2**value  ", want: "Fe26.2**value"},
		{name: "should strip cookie name prefix", in: "nodebuf-session=Fe26.2**value", want: "Fe26.2**value"},
		{name: "should return empty for blank input", in: "   ", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeNodebufCookie(tt.in); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNodebufExpectedCost(t *testing.T) {
	tests := []struct {
		name  string
		price int
		want  int
	}{
		{name: "should use positive api price", price: 5, want: 5},
		{name: "should fall back to default for zero price", price: 0, want: nodebufDefaultSelectionCost},
		{name: "should fall back to default for negative price", price: -1, want: nodebufDefaultSelectionCost},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nodebufExpectedCost(tt.price); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestParseNodebufBatchExpiry(t *testing.T) {
	t.Run("should return earliest expiresAt", func(t *testing.T) {
		items := []nodebufNode{
			{ExpiresAt: "2026-12-29T08:00:00.000Z"},
			{ExpiresAt: "2026-12-29T04:00:00.000Z"},
		}
		got, err := parseNodebufBatchExpiry(items)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})
	t.Run("should fail when expiresAt is invalid", func(t *testing.T) {
		if _, err := parseNodebufBatchExpiry([]nodebufNode{{ExpiresAt: "bad"}}); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("should fail when items are empty", func(t *testing.T) {
		if _, err := parseNodebufBatchExpiry(nil); err == nil {
			t.Fatal("expected error")
		}
	})
}

func TestBuildNodebufAccessRequest(t *testing.T) {
	items := []nodebufNode{
		{ID: "a", Revision: "r1"},
		{ID: "b", Revision: "r2"},
	}
	got := buildNodebufAccessRequest(items, 3, "req-1")
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"requestId":"req-1","action":"convert","expectedCost":3,"target":"base64","nodes":[{"id":"a","revision":"r1"},{"id":"b","revision":"r2"}]}`
	if string(body) != want {
		t.Fatalf("got %s, want %s", body, want)
	}
}

func TestParseNodebufAccessResponse(t *testing.T) {
	const plain = "vless://a\nvmess://b"
	encoded := base64.StdEncoding.EncodeToString([]byte(plain))
	t.Run("should decode base64 subscription content", func(t *testing.T) {
		body := fmt.Sprintf(`{"content":%q,"target":"base64"}`, encoded)
		got, err := parseNodebufAccessResponse([]byte(body))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != plain {
			t.Fatalf("got %q, want %q", got, plain)
		}
	})
	t.Run("should fail when response json is invalid", func(t *testing.T) {
		if _, err := parseNodebufAccessResponse([]byte("{")); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("should fail when content is not a subscription", func(t *testing.T) {
		body := fmt.Sprintf(`{"content":%q}`, "not-a-subscription")
		if _, err := parseNodebufAccessResponse([]byte(body)); err == nil {
			t.Fatal("expected error")
		}
	})
}

func nodebufSelectionBody(t *testing.T, items []nodebufNode, enabled bool, price int) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"items":   items,
		"total":   len(items),
		"enabled": enabled,
		"prices":  map[string]int{"nodeAccess": 1, "selection": price},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func nodebufAccessBody(t *testing.T, content string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"content":        base64.StdEncoding.EncodeToString([]byte(content)),
		"target":         "base64",
		"convertedCount": 2,
		"cost":           3,
		"balance":        12,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type nodebufTestRequest struct {
	method string
	path   string
	cookie string
}

// nodebufFakeServer 模拟 nodebuf 签到、节点选择与领取接口。
type nodebufFakeServer struct {
	t   *testing.T
	srv *httptest.Server

	mu               sync.Mutex
	checkedIn        bool
	checkInGetStatus int
	selectionBody    string
	accessStatus     int
	accessBody       string
	failSetCookie    string

	sessionSeq       int
	requests         []nodebufTestRequest
	accessRequests   []nodebufAccessRequest
	checkInGetCalls  int
	checkInPostCalls int
	selectionCalls   int
	accessCalls      int
}

func newNodebufFakeServer(t *testing.T) *nodebufFakeServer {
	f := &nodebufFakeServer{t: t}
	f.selectionBody = nodebufSelectionBody(t, []nodebufNode{
		{ID: "n1", Revision: "r1", ExpiresAt: "2026-12-29T04:00:00.000Z"},
		{ID: "n2", Revision: "r2", ExpiresAt: "2026-12-29T04:00:00.000Z"},
	}, true, 3)
	f.accessBody = nodebufAccessBody(t, "vless://a\nvmess://b")
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *nodebufFakeServer) rotate(w http.ResponseWriter) {
	f.sessionSeq++
	http.SetCookie(w, &http.Cookie{Name: nodebufCookieName, Value: fmt.Sprintf("session-%d", f.sessionSeq)})
}

func (f *nodebufFakeServer) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cookie := ""
	if c, err := r.Cookie(nodebufCookieName); err == nil {
		cookie = c.Value
	}
	f.requests = append(f.requests, nodebufTestRequest{method: r.Method, path: r.URL.Path, cookie: cookie})
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/account/points/check-in":
		f.checkInGetCalls++
		if f.checkInGetStatus != 0 && f.checkInGetStatus != http.StatusOK {
			w.WriteHeader(f.checkInGetStatus)
			fmt.Fprint(w, `{"error":true}`)
			return
		}
		f.rotate(w)
		fmt.Fprintf(w, `{"checkedIn":%t,"balance":5,"today":"2026-12-29"}`, f.checkedIn)
	case r.Method == http.MethodPost && r.URL.Path == "/api/account/points/check-in":
		f.checkInPostCalls++
		f.checkedIn = true
		f.rotate(w)
		fmt.Fprint(w, `{"checkedIn":true,"balance":15,"granted":true,"today":"2026-12-29"}`)
	case r.Method == http.MethodGet && r.URL.Path == "/api/public/free-nodes/selection":
		f.selectionCalls++
		f.rotate(w)
		fmt.Fprint(w, f.selectionBody)
	case r.Method == http.MethodPost && r.URL.Path == "/api/account/free-nodes/access":
		f.accessCalls++
		var req nodebufAccessRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			f.t.Errorf("decode access request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.accessRequests = append(f.accessRequests, req)
		if f.accessStatus != 0 && f.accessStatus != http.StatusOK {
			if f.failSetCookie != "" {
				http.SetCookie(w, &http.Cookie{Name: nodebufCookieName, Value: f.failSetCookie})
			}
			w.WriteHeader(f.accessStatus)
			fmt.Fprint(w, `{"error":true}`)
			return
		}
		f.rotate(w)
		fmt.Fprint(w, f.accessBody)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *nodebufFakeServer) counts() (checkInGet, checkInPost, selection, access int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checkInGetCalls, f.checkInPostCalls, f.selectionCalls, f.accessCalls
}

func (f *nodebufFakeServer) requestSnapshot() []nodebufTestRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]nodebufTestRequest(nil), f.requests...)
}

func (f *nodebufFakeServer) accessSnapshot() []nodebufAccessRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]nodebufAccessRequest(nil), f.accessRequests...)
}

func (f *nodebufFakeServer) setSelection(body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selectionBody = body
}

func (f *nodebufFakeServer) setAccess(status int, body, failSetCookie string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accessStatus = status
	if body != "" {
		f.accessBody = body
	}
	f.failSetCookie = failSetCookie
}

func configureNodebufTestSource(s *nodebufSource) *nodebufSource {
	s.now = func() time.Time { return time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC) }
	ids := []string{"req-1", "req-2", "req-3"}
	idx := 0
	s.newRequestID = func() string {
		id := ids[idx]
		idx++
		return id
	}
	return s
}

func newNodebufTestSource(baseURL, cookie string) *nodebufSource {
	return configureNodebufTestSource(newnodebufSource(baseURL, cookie))
}

func TestNodebufSourceGet(t *testing.T) {
	t.Run("should check in, claim all nodes as base64 and cache until batch expires", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		source := newNodebufTestSource(fake.srv.URL, " nodebuf-session=session-0 ")
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := "vless://a\nvmess://b"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if get, post, selection, access := fake.counts(); get != 1 || post != 1 || selection != 1 || access != 1 {
			t.Fatalf("counts = (%d,%d,%d,%d), want (1,1,1,1)", get, post, selection, access)
		}
		wantCookies := []string{"session-0", "session-1", "session-2", "session-3"}
		requests := fake.requestSnapshot()
		if len(requests) != len(wantCookies) {
			t.Fatalf("requests = %d, want %d", len(requests), len(wantCookies))
		}
		for i, want := range wantCookies {
			if requests[i].cookie != want {
				t.Fatalf("requests[%d].cookie = %q, want %q", i, requests[i].cookie, want)
			}
		}
		accessReqs := fake.accessSnapshot()
		wantReq := buildNodebufAccessRequest([]nodebufNode{
			{ID: "n1", Revision: "r1"},
			{ID: "n2", Revision: "r2"},
		}, 3, "req-1")
		gotJSON, _ := json.Marshal(accessReqs[0])
		wantJSON, _ := json.Marshal(wantReq)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("access request = %s, want %s", gotJSON, wantJSON)
		}

		// 同一批次内再次获取直接命中缓存，不再请求接口
		got, err = source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "vless://a\nvmess://b" {
			t.Fatalf("cached got %q", got)
		}
		if gotRequests := len(fake.requestSnapshot()); gotRequests != 4 {
			t.Fatalf("requests after cache hit = %d, want 4", gotRequests)
		}

		// 批次过期后重新获取新批次并领取
		source.now = func() time.Time { return time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC) }
		fake.setSelection(nodebufSelectionBody(t, []nodebufNode{
			{ID: "n3", Revision: "r3", ExpiresAt: "2026-12-29T08:00:00.000Z"},
		}, true, 3))
		fake.setAccess(http.StatusOK, nodebufAccessBody(t, "ss://new"), "")
		got, err = source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "ss://new" {
			t.Fatalf("got %q, want %q", got, "ss://new")
		}
		if get, post, selection, access := fake.counts(); get != 2 || post != 1 || selection != 2 || access != 2 {
			t.Fatalf("counts = (%d,%d,%d,%d), want (2,1,2,2)", get, post, selection, access)
		}
		accessReqs = fake.accessSnapshot()
		if accessReqs[1].RequestID != "req-2" {
			t.Fatalf("requestId = %q, want req-2", accessReqs[1].RequestID)
		}
		if len(accessReqs[1].Nodes) != 1 || accessReqs[1].Nodes[0].ID != "n3" {
			t.Fatalf("nodes = %+v", accessReqs[1].Nodes)
		}
	})

	t.Run("should skip check in post when already checked in", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		fake.checkedIn = true
		source := newNodebufTestSource(fake.srv.URL, "session-0")
		if _, err := source.get(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if get, post, _, access := fake.counts(); get != 1 || post != 0 || access != 1 {
			t.Fatalf("counts = (%d,%d,access=%d), want (1,0,1)", get, post, access)
		}
	})

	t.Run("should continue claim when check in request fails", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		fake.checkInGetStatus = http.StatusInternalServerError
		source := newNodebufTestSource(fake.srv.URL, "session-0")
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "vless://a\nvmess://b" {
			t.Fatalf("got %q", got)
		}
		if _, post, _, access := fake.counts(); post != 0 || access != 1 {
			t.Fatalf("post=%d access=%d, want 0 and 1", post, access)
		}
	})

	t.Run("should skip claim when batch is already expired", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		source := newNodebufTestSource(fake.srv.URL, "session-0")
		source.now = func() time.Time { return time.Date(2026, 12, 29, 5, 0, 0, 0, time.UTC) }
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if _, _, selection, access := fake.counts(); selection != 1 || access != 0 {
			t.Fatalf("selection=%d access=%d, want 1 and 0", selection, access)
		}
	})

	t.Run("should skip claim when selection is disabled", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		fake.setSelection(nodebufSelectionBody(t, []nodebufNode{
			{ID: "n1", Revision: "r1", ExpiresAt: "2026-12-29T04:00:00.000Z"},
		}, false, 3))
		source := newNodebufTestSource(fake.srv.URL, "session-0")
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if _, _, _, access := fake.counts(); access != 0 {
			t.Fatalf("access = %d, want 0", access)
		}
	})

	t.Run("should skip claim when selection has no nodes", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		fake.setSelection(nodebufSelectionBody(t, nil, true, 3))
		source := newNodebufTestSource(fake.srv.URL, "session-0")
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if _, _, _, access := fake.counts(); access != 0 {
			t.Fatalf("access = %d, want 0", access)
		}
	})

	t.Run("should not request when session cookie is missing", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		source := newNodebufTestSource(fake.srv.URL, "   ")
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if len(fake.requestSnapshot()) != 0 {
			t.Fatalf("requests = %d, want 0", len(fake.requestSnapshot()))
		}
	})

	t.Run("should keep session cookie when claim fails", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		fake.setAccess(http.StatusUnauthorized, "", "anonymous")
		source := newNodebufTestSource(fake.srv.URL, "nodebuf-session=session-0")
		if _, err := source.get(context.Background()); err == nil {
			t.Fatal("expected error")
		}
		// 失败响应下发的 Cookie 不得覆盖会话，重试时仍应发送上次成功响应的 session-3
		fake.setAccess(http.StatusOK, nodebufAccessBody(t, "vless://a\nvmess://b"), "")
		if _, err := source.get(context.Background()); err != nil {
			t.Fatalf("retry unexpected error: %v", err)
		}
		requests := fake.requestSnapshot()
		if len(requests) < 5 {
			t.Fatalf("requests = %d, want at least 5", len(requests))
		}
		if requests[4].cookie != "session-3" {
			t.Fatalf("retry first cookie = %q, want session-3", requests[4].cookie)
		}
	})
}

func TestNodebufSourceCookieFile(t *testing.T) {
	t.Run("should skip when cookie file is missing", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		path := filepath.Join(t.TempDir(), "nodebuf_session")
		source := configureNodebufTestSource(newnodebufFileSource(fake.srv.URL, path))
		got, err := source.get(context.Background())
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "" {
			t.Fatalf("got %q, want empty", got)
		}
		if len(fake.requestSnapshot()) != 0 {
			t.Fatalf("requests = %d, want 0", len(fake.requestSnapshot()))
		}
	})

	t.Run("should load cookie from file and pick up updated cookie", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		path := filepath.Join(t.TempDir(), "nodebuf_session")
		if err := os.WriteFile(path, []byte(" nodebuf-session=session-0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		source := configureNodebufTestSource(newnodebufFileSource(fake.srv.URL, path))
		if _, err := source.get(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		reqs := fake.requestSnapshot()
		if len(reqs) != 4 || reqs[0].cookie != "session-0" {
			t.Fatalf("requests = %+v", reqs)
		}

		if err := os.WriteFile(path, []byte("file-updated-cookie"), 0o600); err != nil {
			t.Fatal(err)
		}
		source.now = func() time.Time { return time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC) }
		fake.setSelection(nodebufSelectionBody(t, []nodebufNode{
			{ID: "n3", Revision: "r3", ExpiresAt: "2026-12-29T08:00:00.000Z"},
		}, true, 3))
		fake.setAccess(http.StatusOK, nodebufAccessBody(t, "ss://new"), "")
		if _, err := source.get(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		reqs = fake.requestSnapshot()
		if len(reqs) < 5 || reqs[4].cookie != "file-updated-cookie" {
			t.Fatalf("second round first request = %+v, want cookie file-updated-cookie", reqs)
		}
	})

	t.Run("should keep rotated cookie when file content is unchanged", func(t *testing.T) {
		fake := newNodebufFakeServer(t)
		path := filepath.Join(t.TempDir(), "nodebuf_session")
		if err := os.WriteFile(path, []byte("session-0"), 0o600); err != nil {
			t.Fatal(err)
		}
		source := configureNodebufTestSource(newnodebufFileSource(fake.srv.URL, path))
		if _, err := source.get(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		source.now = func() time.Time { return time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC) }
		fake.setSelection(nodebufSelectionBody(t, []nodebufNode{
			{ID: "n3", Revision: "r3", ExpiresAt: "2026-12-29T08:00:00.000Z"},
		}, true, 3))
		fake.setAccess(http.StatusOK, nodebufAccessBody(t, "ss://new"), "")
		if _, err := source.get(context.Background()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		reqs := fake.requestSnapshot()
		// 第一轮最后一次成功响应下发 session-4，文件未变化时应继续使用轮换后的 Cookie
		if len(reqs) < 5 || reqs[4].cookie != "session-4" {
			t.Fatalf("second round first request = %+v, want cookie session-4", reqs)
		}
	})
}

func TestNodebufSourceConcurrentGetClaimsOnce(t *testing.T) {
	fake := newNodebufFakeServer(t)
	source := newNodebufTestSource(fake.srv.URL, "session-0")
	const workers = 5
	results := make([]string, workers)
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], errs[i] = source.get(context.Background())
		}(i)
	}
	close(start)
	wg.Wait()
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d error: %v", i, errs[i])
		}
		if results[i] != "vless://a\nvmess://b" {
			t.Fatalf("worker %d got %q", i, results[i])
		}
	}
	if _, _, _, access := fake.counts(); access != 1 {
		t.Fatalf("access = %d, want 1", access)
	}
}
