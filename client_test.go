package restorehub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTest(t *testing.T, h http.HandlerFunc) (*Client, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := NewClient("rh_test", WithBaseURL(srv.URL))
	var mu sync.Mutex
	slept := &[]time.Duration{}
	c.sleep = func(_ context.Context, d time.Duration) error {
		mu.Lock()
		defer mu.Unlock()
		*slept = append(*slept, d)
		return nil
	}
	return c, slept
}

func TestAuthPathQueryBody(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer rh_test" {
			t.Errorf("auth header = %q", r.Header.Get("Authorization"))
		}
		switch r.URL.EscapedPath() {
		case "/api/v1/servers/s%2F1/backups":
			b, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || string(b) != `{"name":"n"}` {
				t.Errorf("got %s %s", r.Method, b)
			}
			w.Write([]byte(`{"id":"b1"}`))
		case "/api/v1/servers/s1/discord-roles":
			if r.URL.Query().Get("refresh") != "true" {
				t.Errorf("query = %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected path %s", r.URL.EscapedPath())
		}
	})
	raw, err := c.Backups.CreateBackups(context.Background(), "s/1", map[string]string{"name": "n"})
	if err != nil || string(raw) != `{"id":"b1"}` {
		t.Fatalf("raw=%s err=%v", raw, err)
	}
	if _, err := c.DiscordGlue.GetDiscordRoles(context.Background(), "s1", &GetDiscordRolesParams{Refresh: true}); err != nil {
		t.Fatal(err)
	}
}

func TestPlanError(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		w.Write([]byte(`{"error":"Upgrade","code":"FEATURE_NOT_AVAILABLE","plan":"free","planSource":"account","requiredPlan":"premium","upgradeUrl":"https://restorehub.net/pricing","limit":{"name":"pulls","value":0}}`))
	})
	_, err := c.Members.CreatePull(context.Background(), "s1", map[string]any{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, ErrPlan) || !errors.Is(err, ErrForbidden) {
		t.Fatalf("err = %v", err)
	}
	if apiErr.RequiredPlan != "premium" || apiErr.Plan != "free" || apiErr.Limit == nil || apiErr.Limit.Name != "pulls" {
		t.Fatalf("bad fields %+v", apiErr)
	}
}

func TestScopeErrorIsNotPlan(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		w.Write([]byte(`{"error":"nope","requiredScope":"bots:read","yourScopes":["servers:read"]}`))
	})
	_, err := c.Bots.ListBots(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || errors.Is(err, ErrPlan) || apiErr.RequiredScope != "bots:read" {
		t.Fatalf("err = %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	n := 0
	c, slept := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(429)
			w.Write([]byte(`{"error":"slow","code":"RATE_LIMITED","retryAfter":7}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	})
	if _, err := c.Members.CreatePull(context.Background(), "s1", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(*slept) != 1 || (*slept)[0] != 7*time.Second {
		t.Fatalf("n=%d slept=%v", n, *slept)
	}
}

func TestRateLimitExhausted(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(429)
	})
	c.maxRetries = 0
	_, err := c.Analytics.GetOverview(context.Background())
	var apiErr *APIError
	if !errors.Is(err, ErrRateLimited) || !errors.As(err, &apiErr) || apiErr.RetryAfter != 2*time.Second {
		t.Fatalf("err = %v", err)
	}
}

func TestNoRetryForWritesOn5xx(t *testing.T) {
	posts, gets := 0, 0
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts++
		} else {
			gets++
		}
		w.WriteHeader(502)
	})
	if _, err := c.Servers.CreateServers(context.Background(), map[string]any{}); !errors.Is(err, ErrServer) {
		t.Fatal(err)
	}
	if _, err := c.Servers.ListServers(context.Background(), nil); !errors.Is(err, ErrServer) {
		t.Fatal(err)
	}
	if posts != 1 || gets != 3 {
		t.Fatalf("posts=%d gets=%d", posts, gets)
	}
}

func TestPagePagination(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if p == 0 {
			p = 1
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data":       []map[string]int{{"n": p}},
			"pagination": map[string]int{"page": p, "limit": 1, "totalPages": 3},
		})
	})
	var got []int
	for item, err := range c.Servers.IterServers(context.Background(), &ListServersParams{Limit: 1}) {
		if err != nil {
			t.Fatal(err)
		}
		var v struct{ N int }
		json.Unmarshal(item, &v)
		got = append(got, v.N)
	}
	if !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Fatalf("got %v", got)
	}
}

func TestCursorPaginationTyped(t *testing.T) {
	item := func(id string) string {
		return `{"id":"` + id + `","discordUserId":"1","source":"widget","targetGuildId":"g","result":"joined","reason":null,"createdAt":"2026-01-01T00:00:00Z"}`
	}
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "" {
			w.Write([]byte(`{"items":[` + item("a") + `],"nextCursor":"c2"}`))
		} else {
			w.Write([]byte(`{"items":[` + item("b") + `],"nextCursor":null}`))
		}
	})
	var ids []string
	for p, err := range c.Members.IterPulls(context.Background(), "s1", nil) {
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	if !reflect.DeepEqual(ids, []string{"a", "b"}) {
		t.Fatalf("ids %v", ids)
	}
}

func TestMultipartUpload(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("file")
		if err != nil || h.Filename != "a.png" || r.FormValue("folder") != "ads" {
			t.Errorf("form err=%v", err)
		} else {
			f.Close()
		}
		w.Write([]byte(`{"url":"u"}`))
	})
	if _, err := c.Upload.CreateUpload(context.Background(), strings.NewReader("PNG"), "a.png", "ads"); err != nil {
		t.Fatal(err)
	}
}

// Every generated operation must issue its spec method and path.
func TestEveryOperation(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	b, _ := os.ReadFile("spec/openapi.json")
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	type route struct {
		method string
		re     *regexp.Regexp
	}
	var routes []route
	for p, item := range spec.Paths {
		for m := range item {
			re := regexp.MustCompile("^" + regexp.MustCompile(`\\\{[^}]+\\\}`).ReplaceAllString(regexp.QuoteMeta(p), "[^/]+") + "$")
			routes = append(routes, route{strings.ToUpper(m), re})
		}
	}
	hit := map[int]bool{}
	var mu sync.Mutex
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		for i, rt := range routes {
			if rt.method == r.Method && rt.re.MatchString(r.URL.Path) {
				hit[i] = true
			}
		}
		w.Write([]byte(`{}`))
	})
	calls := 0
	sv := reflect.ValueOf(c.services)
	ctxT := reflect.TypeOf((*context.Context)(nil)).Elem()
	for i := 0; i < sv.NumField(); i++ {
		svc := sv.Field(i)
		for j := 0; j < svc.NumMethod(); j++ {
			m := svc.Method(j)
			if strings.HasPrefix(svc.Type().Method(j).Name, "Iter") {
				continue
			}
			mt := m.Type()
			args := make([]reflect.Value, mt.NumIn())
			for k := range args {
				in := mt.In(k)
				switch {
				case in == ctxT:
					args[k] = reflect.ValueOf(context.Background())
				case in.Kind() == reflect.String:
					args[k] = reflect.ValueOf("x")
				case in.Kind() == reflect.Interface && in.Name() == "Reader":
					args[k] = reflect.ValueOf(strings.NewReader("x"))
				case in.Kind() == reflect.Interface:
					args[k] = reflect.ValueOf(map[string]any{})
				default:
					args[k] = reflect.Zero(in)
				}
			}
			out := m.Call(args)
			if err, _ := out[1].Interface().(error); err != nil {
				t.Errorf("%s: %v", svc.Type().Method(j).Name, err)
			}
			calls++
		}
	}
	if calls != OperationCount || len(routes) != OperationCount || len(hit) != OperationCount {
		t.Fatalf("calls=%d routes=%d hit=%d want %d", calls, len(routes), len(hit), OperationCount)
	}
}

func TestContextCancel(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Servers.ListServers(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
